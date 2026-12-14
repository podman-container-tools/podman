// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package mangling

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-openapi/codegen/mangling/numbers"
	"github.com/go-openapi/codegen/mangling/runewords"
	"github.com/go-openapi/swag/pools/shared"
)

// TargetTransform is a compiled, immutable recipe describing how to render a segmented token stream: casing ×
// separator × affix × stages × repair.
//
// All fields are unexported; build custom targets with [MakeTargetTransform].
//
// The mangler supplies the data (dictionaries) that stages bind to at run time, so a target degrades gracefully across
// manglers.
//
// Fields are unexported; the assembly recipe is casing × separator × symbol-policy (affix, stages and repair land
// later).
type TargetTransform struct {
	firstCasing  wordCasing   // casing of the first emitted word (camelCase lowercases it)
	restCasing   wordCasing   // casing of subsequent words
	separator    string       // "", "_", "-", " ", "."
	symbolPolicy symbolPolicy // drop | verbalize | keep

	keepInitialisms    bool // initialisms keep their canonical casing whatever the word casing (human-readable targets)
	initialismsAsWords bool // initialisms are cased like any other word: "Http", not "HTTP" (JSON names)
}

// MakeTargetTransform builds a custom [TargetTransform].
func MakeTargetTransform(opts ...TargetOption) TargetTransform {
	var tr TargetTransform
	for _, apply := range opts {
		tr = apply(tr)
	}

	return tr
}

// TargetOption customizes a [TargetTransform].
type TargetOption func(TargetTransform) TargetTransform

// WithSeparator sets the output separator emitted between tokens.
func WithSeparator(sep string) TargetOption {
	return func(tr TargetTransform) TargetTransform {
		tr.separator = sep

		return tr
	}
}

// Preset targets.
//
// These return a fresh immutable value. (they are functions, not variables, so a caller can never corrupt a shared
// preset).
// Named after the form they produce.

// TargetTitle produces space-separated tokens, each capitalized ("Title Case").
//
// Under the [GoMangler], initialisms keep their canonical casing, as in all three human-readable targets.
func TargetTitle() TargetTransform {
	return TargetTransform{firstCasing: casingTitle, restCasing: casingTitle, separator: " ", keepInitialisms: true}
}

// TargetSentence produces space-separated tokens, only the first capitalized ("Sentence case").
func TargetSentence() TargetTransform {
	return TargetTransform{firstCasing: casingTitle, restCasing: casingLower, separator: " ", keepInitialisms: true}
}

// TargetHuman produces space-separated lower-case tokens ("human words").
//
// Under the [GoMangler], initialisms keep their canonical casing: "get HTTP status".
func TargetHuman() TargetTransform {
	return TargetTransform{firstCasing: casingLower, restCasing: casingLower, separator: " ", keepInitialisms: true}
}

// TargetSnake produces underscore-separated lower-case tokens ("snake_case").
func TargetSnake() TargetTransform {
	return TargetTransform{firstCasing: casingLower, restCasing: casingLower, separator: "_"}
}

// TargetKebab produces hyphen-separated lower-case tokens ("kebab-case").
func TargetKebab() TargetTransform {
	return TargetTransform{firstCasing: casingLower, restCasing: casingLower, separator: "-"}
}

// TargetCamel produces joined tokens with a lower-case first token and the rest capitalized ("camelCase").
func TargetCamel() TargetTransform {
	return TargetTransform{firstCasing: casingLower, restCasing: casingTitle}
}

// targetJSONName produces camelCase in which an initialism is cased like any other word: "externalId".
func targetJSONName() TargetTransform {
	return TargetTransform{firstCasing: casingLower, restCasing: casingTitle, initialismsAsWords: true}
}

// TargetPascal produces joined tokens, each capitalized ("PascalCase").
func TargetPascal() TargetTransform {
	return TargetTransform{firstCasing: casingTitle, restCasing: casingTitle}
}

// TargetAllCaps produces underscore-separated upper-case tokens ("ALL_CAPS").
func TargetAllCaps() TargetTransform {
	return TargetTransform{firstCasing: casingUpper, restCasing: casingUpper, separator: "_"}
}

// expandRuneNames is the rune-name tier of asciification.
//
// Every non-ASCII rune that diacritic folding won't handle (non-Latin letters, symbols, single-codepoint emoji) is
// replaced by its space-delimited phonetic name (π → " pi ", 😀 → " grinning face ") so it re-segments into
// words and re-cases per word (GrinningFace, not "Grinning face").
//
// Runes the table elides (CJK ideographs, decorative symbols) are dropped.
// Foldable diacritics and combining marks pass through untouched for the token-level fold stage.
// Allocates only when a substitution or drop is actually needed.
//
// The scratch buffer comes from a pool so its (heavy) working allocation is amortized across calls — unlike a
// strings.Builder, whose buffer is discarded each call; only the final materialized string allocates per call.
//
// Branch order is chosen for the hot case: [runewords.Word] is tried first for a non-ASCII rune, so a named rune
// (Greek, Cyrillic, emoji, symbol — the common non-ASCII input) resolves in one table lookup, skipping the
// combining-mark / diacritic / numeral probes that a non-Latin letter would otherwise all miss.
//
// Numeral runes are verbalized through num (the mangler's configured [numbers.NumberMangler]) so their wording honors
// the same number options as the rest of the pipeline.
//
// With innerOnly, a named rune that is not a letter (a symbol, an emoji) separates words when letters or digits stand
// on both sides of it. At either end of str, it is named.
func expandRuneNames(str string, num numbers.NumberMangler, innerOnly bool) string {
	// Find the first rune this pass must act on: non-ASCII and not foldable (a diacritic/combining mark passes through
	// for the fold stage). Everything before it — ASCII and foldable runes — is unchanged, so it is bulk-copied rather
	// than re-scanned; if there is no such rune, the input is returned untouched, with no buffer and no copy.
	start := -1
	content := false // a letter or digit came before: only tracked with innerOnly
	for i, r := range str {
		if r >= utf8.RuneSelf && !foldable(r) {
			start = i

			break
		}
		if innerOnly && !content {
			content = isContentRune(r)
		}
	}
	if start < 0 {
		return str
	}

	lastContent := -1
	if innerOnly {
		lastContent = lastContentIndex(str)
	}

	b, redeem := shared.BorrowBufferWithRedeem()
	defer redeem()
	b.Grow(2 * len(str))       // rough; the pooled buffer's capacity is recycled, so any regrow amortizes across calls
	b.WriteString(str[:start]) // the unchanged prefix, in one copy

	for i, r := range str[start:] {
		if innerOnly && !content {
			content = isContentRune(r)
		}
		inner := content && start+i < lastContent // letters or digits on both sides

		switch {
		case r < utf8.RuneSelf:
			b.WriteRune(r) // ASCII passes through (one byte)
		default:
			if w, ok := runewords.Word(r); ok { // the common non-ASCII case: name the rune (Greek, Cyrillic, emoji, symbol)
				b.WriteByte(' ')
				if !inner || isContentRune(r) {
					b.WriteString(w)
					b.WriteByte(' ')
				}
			} else if foldable(r) {
				b.WriteRune(r) // foldable diacritic or combining mark: passed through for the token-level fold stage
			} else if d, ok := asciiDigit(r); ok {
				b.WriteByte(d) // non-ASCII decimal digit (Nd) → its ASCII digit ('٧' → '7')
			} else if sep, ok := asciiNumberSeparator(r); ok {
				b.WriteByte(sep) // non-ASCII numeric separator → ASCII ('٫' → '.'), so the decimal point survives
			} else if words := num.NumberRune(r); words != "" { // numeral rune → words ("½" → "one half")
				b.WriteByte(' ')
				b.WriteString(words)
				b.WriteByte(' ')
			} // else: an elided rune (CJK ideograph, decorative symbol) — dropped
		}
	}

	return b.String() // the one per-call allocation (a copy); the pooled buffer's capacity is recycled on redeem
}

// operatorWords verbalizes an operator sequence as a multi-word phrase, expanded before segmentation (like
// [expandRuneNames]) so the phrase re-segments and cases per word: "!=" → " not equal " → [not, equal] → "NotEqual".
//
// A single cased symbol word cannot do this: the assembler cases a symbol replacement as one word, so "not equal"
// would come out "Not equal". The Unicode glyphs mirror their ASCII twins (≠ = !=); pinning them here also fixes the
// generic rune-name collapse, which drops the load-bearing word (≠'s name "NOT EQUAL TO" reduces to "equal").
//
// Keys are at most two runes. Values are uninflected base forms — "equal"/"match"/"imply", not the 3rd-person
// "equals"/"matches"/"implies" — so they read as neutral labels and stay consistent with the per-rune symbol table
// (both "=" and "==" verbalize to "equal").
var operatorWords = map[string]string{
	// ASCII digraphs
	"!=": "not equal", "==": "equal",
	"<=": "less or equal", ">=": "greater or equal",
	"&&": "and", "||": "or",
	"<<": "shift left", ">>": "shift right",
	"**": "power", "::": "scope",
	"->": "to", "=>": "imply",
	"++": "increment", "--": "decrement",
	"=~": "match", "!~": "not match",
	// single-char comparisons (multi-word, so owned here rather than the per-rune symbol table)
	"<": "less than", ">": "greater than",
	// Unicode operator glyphs, pinned to their ASCII twins
	"≠": "not equal", "≤": "less or equal", "≥": "greater or equal",
	"→": "to", "⇒": "imply", "≈": "approximately", "≡": "equivalent", "¬": "not",
}

// operatorLeadByte[c] reports whether byte c can start an [operatorWords] key — the first byte of each key (an ASCII
// key contributes its byte; a glyph key its UTF-8 lead byte, 0xE2 for the U+2xxx glyphs or 0xC2 for ¬). It lets the
// scan skip an ordinary character — including any non-glyph non-ASCII rune such as CJK — with a single array lookup
// and no map lookup.
//
// Derived from [operatorWords] in init, so it never drifts.
var operatorLeadByte [256]bool

func init() {
	for k := range operatorWords {
		operatorLeadByte[k[0]] = true
	}
}

// expandOperators replaces operator sequences with their space-padded words, ahead of segmentation, so a multi-word
// operator re-segments and cases per word.
//
// It is not gated on ASCII folding — verbalizing "!=" is a symbol concern, not a folding one. (A target whose symbol
// policy is *drop* is not honored here, since drop is an assembly-time decision and this runs pre-segmentation.)
//
// It works directly on the string (no []rune) and only allocates once an operator is actually substituted: an input
// with a lead byte but no operator (e.g. "a-b") passes through untouched and allocation-free. A map lookup happens only
// at a lead byte (or any non-ASCII byte, which might begin a glyph); ordinary characters cost a single array lookup.
//
// With innerOnly, an operator separates words when letters or digits stand on both sides of it: "a>=b" gives "a b".
// At either end of str, it is verbalized: ">=b" and "a>=" keep "greater or equal".
func expandOperators(str string, innerOnly bool) string {
	const expansionMargin = 16

	var b strings.Builder

	last := 0
	content := false // a letter or digit came before: only tracked with innerOnly
	lastContent := -1
	if innerOnly {
		lastContent = lastContentIndex(str)
	}
	for i := 0; i < len(str); {
		c := str[i]

		if c == '-' {
			if n := dashRun(str, i); n > 1 && !isDecrement(str, i, n) {
				i += n // a run of dashes inside a name separates words: "a--b", "a---b"

				continue
			}
		}

		if operatorLeadByte[c] {
			if w, size := operatorAt(str, i); size > 0 {
				if last == 0 {
					b.Grow(len(str) + expansionMargin)
				}

				b.WriteString(str[last:i])
				b.WriteByte(' ')
				if !content || i > lastContent {
					b.WriteString(w)
					b.WriteByte(' ')
				}
				i += size
				last = i

				continue
			}
		}

		// ordinary byte, or a lead byte with no operator (e.g. a lone '-'): advance one rune, ASCII inline.
		if c < utf8.RuneSelf {
			if innerOnly && !content {
				content = isContentRune(rune(c))
			}
			i++
		} else {
			r, size := utf8.DecodeRuneInString(str[i:])
			if innerOnly && !content {
				content = isContentRune(r)
			}
			i += size
		}
	}

	if last == 0 {
		return str // no operator substituted: original string, no allocation
	}

	b.WriteString(str[last:])

	return b.String()
}

// rightQuote is the typographic apostrophe (U+2019), as in "field’s".
const rightQuote = '\u2019'

// joinApostrophes drops every apostrophe (' or ’) that sits between two letters: "field's" gives "fields", "don't"
// gives "dont". Any other apostrophe is left in place, and separates words.
func joinApostrophes(str string) string {
	var b strings.Builder
	b.Grow(len(str))

	var prev rune
	for i, r := range str {
		if (r == '\'' || r == rightQuote) && unicode.IsLetter(prev) {
			if next, _ := utf8.DecodeRuneInString(str[i+utf8.RuneLen(r):]); unicode.IsLetter(next) {
				continue // prev stays the letter before the apostrophe
			}
		}
		b.WriteRune(r)
		prev = r
	}

	return b.String()
}

// lastContentIndex returns the byte index of the last letter or digit of str, or -1 if there is none.
func lastContentIndex(str string) int {
	for end := len(str); end > 0; {
		r, size := utf8.DecodeLastRuneInString(str[:end])
		end -= size
		if isContentRune(r) {
			return end
		}
	}

	return -1
}

// isContentRune reports whether r is a letter or a digit of any kind (Nd, Nl, No), as opposed to a symbol or a
// separator. A symbol with such runes on both sides is inside a name, for [WithInnerSymbolsAsSeparators].
func isContentRune(r rune) bool {
	if r < utf8.RuneSelf {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
	}

	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

// dashRun returns the number of '-' bytes starting at byte i.
func dashRun(str string, i int) int {
	n := 0
	for i+n < len(str) && str[i+n] == '-' {
		n++
	}

	return n
}

// isDecrement reports whether the run of n dashes at byte i reads as the "--" operator.
//
// Only a run of exactly two dashes may: "i--", "--i" and "a -- b" verbalize as "decrement". A run with a letter or a
// digit on both sides, as in "Case-1--Fail", separates two words instead, and so does a run of three dashes or more.
func isDecrement(str string, i, n int) bool {
	const decrementLen = 2
	if n != decrementLen {
		return false
	}

	before, _ := utf8.DecodeLastRuneInString(str[:i])
	after, _ := utf8.DecodeRuneInString(str[i+n:])

	return i == 0 || i+n == len(str) || !isWordRune(before) || !isWordRune(after)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// operatorAt returns the operator word beginning at byte i and its byte length, greedy longest-first (two-rune key
// before one-rune), or ("", 0) if none. Byte substrings are used as map keys, so it does not allocate.
func operatorAt(str string, i int) (string, int) {
	_, s1 := utf8.DecodeRuneInString(str[i:])

	if i+s1 < len(str) {
		_, s2 := utf8.DecodeRuneInString(str[i+s1:])
		if w, ok := operatorWords[str[i:i+s1+s2]]; ok {
			return w, s1 + s2
		}
	}

	if w, ok := operatorWords[str[i:i+s1]]; ok {
		return w, s1
	}

	return "", 0
}
