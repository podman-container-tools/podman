// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package mangling

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/go-openapi/codegen/mangling/internal/tokens"
)

// wordCasing is how a word token is cased at assembly.
type wordCasing uint8

const (
	casingAsIs  wordCasing = iota // leave as segmented
	casingLower                   // all lower: "http"
	casingTitle                   // first rune title, rest lower: "Http"
	casingUpper                   // all upper: "HTTP"
)

// symbolPolicy decides what assembly does with a symbol token.
//
// The zero value is symbolVerbalize: the neutral presets replace a known symbol with its word (e.g. "@" => "at").
// Value/Go targets may override to drop leading markers, etc.
type symbolPolicy uint8

const (
	symbolVerbalize symbolPolicy = iota // replace with its word (defaultSymbolWords), cased like a word (default)
	symbolDrop                          // elide the symbol
	symbolKeep                          // emit the symbol rune verbatim
)

// assemble renders the token stream into a string per the target recipe: casing × separator × symbol policy.
//
// The "first word" casing (which lets camelCase lowercase word 0) tracks the first *emitted word*, so a dropped leading
// symbol or a leading number doesn't consume it.
//
// Initialism casing, when present, is preserved from the token rather than re-cased.
func (m Mangler) assemble(t *tokens.Tokens, target TargetTransform) string {
	var b strings.Builder
	b.Grow(t.RuneLen()) // one buffer alloc; ~exact for ASCII output

	firstWord := true
	wrote := false
	content := false // a word, initialism or number was written before the current token

	// lastContent is the index of the last word, initialism or number: a symbol before it has content after it.
	lastContent := -1
	if m.innerSymbolsAsSeparators {
		for i := t.Len() - 1; i >= 0; i-- {
			if t.Kind(i) != tokens.KindSymbol {
				lastContent = i

				break
			}
		}
	}

	prevEnd := -1 // where the previous token ends in the input runes

	// writeSep emits the separator before a non-glued, non-first token.
	// A number glues to the token right before it in the input ("v4", "k8s"), and is separated from it otherwise:
	// "simple 1" => "simple_1", "v1.2" => "v1_2" in snake case. In an identifier there is no separator, so both glue.
	writeSep := func(glue bool) {
		if wrote && !glue && target.separator != "" {
			b.WriteString(target.separator)
		}
		wrote = true
	}

	// nextCasing returns the casing for the next word and advances the first-word slot (camelCase lowercases word 0).
	nextCasing := func() wordCasing {
		if firstWord {
			firstWord = false

			return target.firstCasing
		}

		return target.restCasing
	}

	for i := range t.Len() {
		runes, override := t.Span(i)
		start, end := t.Bounds(i)
		adjacent := start == prevEnd
		prevEnd = end

		switch t.Kind(i) {
		case tokens.KindWord:
			if override == "" && isAllCombiningMarks(runes) {
				continue // renders to nothing (marks are stripped) — don't emit a separator or consume the first-word slot
			}
			writeSep(false)
			c := nextCasing()
			if c == casingTitle && m.keepCapsRuns && isUpperWord(runes, override) {
				c = casingAsIs // "ACME" stays "ACME", not "Acme"
			}
			writeCased(&b, runes, override, c)
			content = true
		case tokens.KindInitialism:
			writeSep(false)
			content = true
			if target.initialismsAsWords {
				writeCased(&b, runes, override, nextCasing())

				break
			}
			// An initialism follows the target's casing *intent*, except title-casing preserves its canonical form: lower →
			// lowercase (snake, and leading in unexported → "httpGet"), upper → uppercase, title/as-is → canonical
			// ("getHTTP", not "getHttp").
			c := target.restCasing
			if firstWord {
				c = target.firstCasing
			}
			firstWord = false
			if c == casingTitle || target.keepInitialisms {
				c = casingAsIs
			}
			writeCased(&b, runes, override, c)
		case tokens.KindNumber:
			writeSep(adjacent) // glue to the preceding token only when nothing stood between them
			content = true
			// A number keeps the case of the letters it holds ("k8s" => "K8s"), except for an all-caps target ("K8S").
			// A number that holds letters counts as a word: it takes the first-word slot ("2nd" in camelCase).
			c := casingAsIs
			if hasLetter(runes, override) && nextCasing() == casingUpper {
				c = casingUpper
			}
			writeCased(&b, runes, override, c)
		case tokens.KindSymbol:
			written := false
			switch target.symbolPolicy {
			case symbolDrop:
				// elide
			case symbolKeep:
				writeSep(false)
				writeCased(&b, runes, override, casingAsIs)
				written = true
			default: // symbolVerbalize (the zero-value default)
				if m.innerSymbolsAsSeparators && content && i < lastContent {
					break // an inner symbol separates words, like a space
				}
				if w, ok := m.symbolWords[runes[0]]; ok {
					writeSep(false)
					writeStringCased(&b, w, nextCasing())
					written = true
				}
			}
			if !written {
				prevEnd = -1 // a dropped symbol separates: the next number does not glue across it
			}
		default:
			panic(fmt.Errorf("internal error: invalid tokenKind: %v", t.Kind(i)))
		}
	}

	return b.String()
}

// isUpperWord reports whether a word token's content (its rune span, or its override string) is all in upper case.
//
// A single letter counts: title-casing leaves it unchanged anyway.
func isUpperWord(runes []rune, override string) bool {
	if override != "" {
		for _, r := range override {
			if !unicode.IsUpper(r) {
				return false
			}
		}

		return true
	}

	return isUpperRun(runes)
}

// hasLetter reports whether a token's content (its rune span, or its override string) holds a letter.
func hasLetter(runes []rune, override string) bool {
	if override != "" {
		return strings.IndexFunc(override, unicode.IsLetter) >= 0
	}

	return slices.ContainsFunc(runes, unicode.IsLetter)
}

// writeCased writes a token's content (its rune span, or its override string) to b, applying the casing per rune — no
// per-token string is materialized.
func writeCased(b *strings.Builder, runes []rune, override string, c wordCasing) {
	if override != "" {
		writeStringCased(b, override, c)

		return
	}

	// Combining marks (Mn/Mc/Me) are never valid identifier characters, so strip them here regardless of ASCII folding —
	// the fold stage strips them too, but it only runs when folding is on.
	// `first` tracks the first *surviving* rune so title-casing lands on it after any leading mark is dropped.
	first := true
	for _, r := range runes {
		if tokens.IsCombiningMark(r) {
			continue
		}

		switch c {
		case casingLower:
			r = unicode.ToLower(r)
		case casingUpper:
			r = unicode.ToUpper(r)
		case casingTitle:
			if first {
				r = unicode.ToTitle(r)
			} else {
				r = unicode.ToLower(r)
			}
		default: // casingAsIs
		}

		b.WriteRune(r)
		first = false
	}
}

// writeStringCased is writeCased for a string (override content, or a verbalized symbol word).
func writeStringCased(b *strings.Builder, s string, c wordCasing) {
	switch c {
	case casingLower:
		for _, r := range s {
			b.WriteRune(unicode.ToLower(r))
		}
	case casingUpper:
		for _, r := range s {
			b.WriteRune(unicode.ToUpper(r))
		}
	case casingTitle:
		first := true
		for _, r := range s {
			if first {
				b.WriteRune(unicode.ToTitle(r))
				first = false
			} else {
				b.WriteRune(unicode.ToLower(r))
			}
		}
	default: // casingAsIs
		b.WriteString(s)
	}
}
