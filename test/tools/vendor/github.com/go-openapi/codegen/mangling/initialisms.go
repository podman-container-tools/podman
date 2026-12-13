// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package mangling

import (
	"strings"
	"unicode"

	"github.com/go-openapi/codegen/mangling/internal/tokens"
)

// DefaultInitialisms returns the built-in set of initialisms recognized when Go initialisms are enabled.
//
// These are common acronyms (API, HTTP, ID, JSON, ...) that the Go mangler keeps fully upper-cased in
// exported identifiers, plus a few mixed-case exceptions (IPv4, IPv6). Use it as a starting point to
// extend or override the set through the initialism options.
func DefaultInitialisms() []string {
	return []string{
		"ACL",
		"API",
		"ASCII",
		"CIDR",
		"CPU",
		"CSS",
		"DNS",
		"EOF",
		"GUID",
		"HTML",
		"HTTPS",
		"HTTP",
		"ID",
		"IP",
		"IPv4", // prefer the mixed case outcome IPv4 over the capitalized IPV4
		"IPv6", // prefer the mixed case outcome IPv6 over the capitalized IPV6
		"JSON",
		"LHS",
		"OAI",
		"OK",
		"QPS",
		"RAM",
		"RHS",
		"RPC",
		"SLA",
		"SMTP",
		"SQL",
		"SSH",
		"TCP",
		"TLS",
		"TTL",
		"UDP",
		"UI",
		"UID",
		"UUID",
		"URI",
		"URL",
		"UTF8",
		"VM",
		"XML",
		"XMPP",
		"XSRF",
		"XSS",
	}
}

// initialismTrie indexes the known initialisms (and their pluralized forms) for the overlay.
//
// It is keyed on lowercased runes, so matching is case-insensitive; the canonical casing to emit is stored at the
// terminal.
// Built once at [GoMangler] construction, read-only thereafter.
type initialismTrie struct {
	root initialismNode
}

type initialismNode struct {
	children  map[rune]*initialismNode
	canonical string // non-empty at a terminal: the canonical casing to emit
	plural    bool   // terminal is a pluralized form (accepted only when the suffix reads lowercase)
}

func buildInitialismTrie(initialisms []string) *initialismTrie {
	t := &initialismTrie{}
	set := toSet(initialisms)

	for _, ini := range initialisms {
		t.add(ini, ini, false)
		if isPluralizable(ini, set) {
			t.add(ini+"s", ini+"s", true) // canonical plural = base + lowercase "s"
		}
	}

	return t
}

func (t *initialismTrie) add(key, canonical string, plural bool) {
	node := &t.root
	for _, r := range key {
		lr := unicode.ToLower(r)
		if node.children == nil {
			node.children = make(map[rune]*initialismNode)
		}
		child := node.children[lr]
		if child == nil {
			child = &initialismNode{}
			node.children[lr] = child
		}
		node = child
	}
	node.canonical = canonical
	node.plural = plural
}

// isPluralizable reports whether an initialism takes a simple "+s" plural.
//
// It is invariant (no plural entry) when it ends in S/s (DNS, HTTPS) or when key+"s"/"S" is itself an initialism (HTTP
// vs HTTPS — keeps "https" mapping to HTTPS, not a spurious plural of HTTP).
// Mirrors v1's precompute.
func isPluralizable(ini string, set map[string]struct{}) bool {
	if strings.HasSuffix(strings.ToUpper(ini), "S") {
		return false
	}
	if _, ok := set[ini+"s"]; ok {
		return false
	}
	if _, ok := set[ini+"S"]; ok {
		return false
	}

	return true
}

// match walks the trie over the contiguous rune span starting at token r, returning the canonical form and token span
// of the longest initialism whose terminal lands on a **token boundary** (span 0 if none).
//
// It reads token bounds and runes through the [tokens.Tokens] index API (no access to the private token struct).
// Terminals that fall mid-token are ignored (no sub-token prefix matching).
// A pluralized terminal is accepted only when its suffix reads lowercase in the input (so "IDs" pluralizes but "IDS"
// does not).
func (t *initialismTrie) match(tk *tokens.Tokens, runes []rune, r, n int) (string, int) {
	node := &t.root
	bestCanonical := ""
	bestSpan := 0

	pos, _ := tk.Bounds(r)
	for tokIdx := r; tokIdx < n; tokIdx++ {
		start, end := tk.Bounds(tokIdx)
		if start != pos {
			break // not contiguous (an elided separator sits between): initialisms don't cross separators
		}

		for i := start; i < end; i++ {
			child := node.children[unicode.ToLower(runes[i])]
			if child == nil {
				return bestCanonical, bestSpan
			}
			node = child

			if i == end-1 && node.canonical != "" && (!node.plural || unicode.IsLower(runes[i])) {
				// terminal aligned with a token boundary (and, if plural, a lowercase suffix)
				bestCanonical = node.canonical
				bestSpan = tokIdx - r + 1
			}
		}

		pos = end
	}

	return bestCanonical, bestSpan
}

// splitInitialismRuns splits an upper-case word made of known initialisms into one token per initialism: "IDOK" gives
// [ID, OK], "XMLHTTP" gives [XML, HTTP]. The overlay then recognizes each of them.
//
// One letter may stand alone at the start or at the end of the word, next to at least 3 runes of initialisms: "XAPI"
// gives [X, API] (a header such as "x-api-key"), "HTTPV" gives [HTTP, V] (as in "http/v1"), "APII" gives [API, I] (then
// "IDs" comes back as a plural). A trailing "S" never stands alone: an upper-case "S" is not a plural.
//
// A word that is an initialism itself is left whole ("HTTPS"), and so is a word that does not split this way ("GONE",
// "CCP", "ZIP", "IDS"). When several splits exist, the one with no stray letter wins, then the one with the fewest
// pieces, then the one with the letter at the start.
//
// This keeps [GoMangler.IdentExported] stable on its own output: "getPetByID OK" gives "GetPetByIDOK", and so does
// "GetPetByIDOK".
func (g GoMangler) splitInitialismRuns(t *tokens.Tokens) {
	if g.trie == nil {
		return
	}

	runes := t.Runes()
	for i := 0; i < t.Len(); i++ {
		if t.Kind(i) != tokens.KindWord {
			continue
		}

		start, end := t.Bounds(i)
		if end-start < minInitialismRun || !isUpperRun(runes[start:end]) {
			continue
		}

		if cuts := g.trie.splitRun(runes, start, end); len(cuts) > 0 {
			i += t.Split(i, cuts...) - 1
		}
	}
}

// minInitialismRun is the shortest word worth a split: two initialisms ("IDOK"), as no initialism is shorter than 2
// runes, or a letter and a 3-rune initialism ("XAPI").
const minInitialismRun = 4

// minSplitPieces is the fewest pieces of a split.
const minSplitPieces = 2

// minBesideLetter is the fewest runes of initialisms a stray letter may stand beside.
const minBesideLetter = 3

func isUpperRun(runes []rune) bool {
	for _, r := range runes {
		if !unicode.IsUpper(r) {
			return false
		}
	}

	return true
}

// splitRun returns the cut positions that split runes[start:end] as [GoMangler.splitInitialismRuns] describes, or nil
// to leave it whole.
func (t *initialismTrie) splitRun(runes []rune, start, end int) []int {
	whole, wholePieces := t.splitWhole(runes, start, end)
	switch wholePieces {
	case 1:
		return nil // an initialism itself
	case 0:
	default:
		return whole
	}

	if end-start-1 < minBesideLetter {
		return nil
	}

	lead, leadPieces := t.splitWhole(runes, start+1, end)
	trail, trailPieces := t.splitWhole(runes, start, end-1)
	if unicode.ToUpper(runes[end-1]) == 'S' {
		trailPieces = 0
	}

	switch {
	case leadPieces > 0 && (trailPieces == 0 || leadPieces <= trailPieces):
		return append([]int{start + 1}, lead...)
	case trailPieces > 0:
		return append(trail, end-1)
	default:
		return nil
	}
}

// splitWhole splits runes[start:end] into the fewest initialisms (plurals excluded). It returns the cut positions and
// the number of pieces: 1 when the span is an initialism itself, 0 when no split exists.
func (t *initialismTrie) splitWhole(runes []rune, start, end int) ([]int, int) {
	n := end - start

	// pieces[j] is the fewest initialisms that make up runes[start:start+j]; 0 means none does (for j > 0).
	// from[j] is where the last of them starts.
	pieces := make([]int, n+1)
	from := make([]int, n+1)

	for j := range n {
		if j > 0 && pieces[j] == 0 {
			continue // runes[start:start+j] does not split into initialisms
		}

		node := &t.root
		for k := start + j; k < end; k++ {
			node = node.children[unicode.ToLower(runes[k])]
			if node == nil {
				break
			}
			if node.canonical == "" || node.plural {
				continue
			}

			at := k + 1 - start
			if pieces[at] == 0 || pieces[j]+1 < pieces[at] {
				pieces[at], from[at] = pieces[j]+1, j
			}
		}
	}

	if pieces[n] < minSplitPieces {
		return nil, pieces[n]
	}

	cuts := make([]int, pieces[n]-1)
	for j, c := from[n], len(cuts)-1; c >= 0; j, c = from[j], c-1 {
		cuts[c] = start + j
	}

	return cuts, pieces[n]
}

// applyInitialisms is the Go initialism overlay: a single forward compaction pass that rewrites runs of tokens forming
// a known initialism — whole-token (HTTP), a contiguous multi-token break-run (ipv4 → [ipv,4]), or a
// lowercase-plural (IDs → [I,Ds]) — into one [kindInitialism] token carrying the canonical casing.
//
// Merges shrink the slice in place; assembly then renders the canonical form (with the leading-unexported lowercasing
// rule).
func (g GoMangler) applyInitialisms(t *tokens.Tokens) {
	if g.trie == nil {
		return
	}

	runes := t.Runes()
	n := t.Len()

	// The overlay owns the in-place forward compaction; this callback supplies only the matching *policy*: at each
	// position, the longest initialism run (if any) and the canonical casing to emit for it.
	t.Overlay(func(from int) (int, tokens.Kind, string) {
		canonical, span := g.trie.match(t, runes, from, n)
		if span == 0 {
			return 0, 0, ""
		}

		return span, tokens.KindInitialism, canonical
	})
}
