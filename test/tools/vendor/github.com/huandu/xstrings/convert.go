// Copyright 2015 Huan Du. All rights reserved.
// Licensed under the MIT license that can be found in the LICENSE file.

package xstrings

import (
	"math/rand"
	"unicode"
	"unicode/utf8"
)

// ToCamelCase is to convert words separated by space, underscore and hyphen to camel case.
//
// Some samples.
//
//	"some_words"      => "someWords"
//	"http_server"     => "httpServer"
//	"no_https"        => "noHttps"
//	"_complex__case_" => "_complex_Case_"
//	"some words"      => "someWords"
//	"GOLANG_IS_GREAT" => "golangIsGreat"
func ToCamelCase(str string) string {
	return toCamelCase(str, false)
}

// ToPascalCase is to convert words separated by space, underscore and hyphen to pascal case.
//
// Some samples.
//
//	"some_words"      => "SomeWords"
//	"http_server"     => "HttpServer"
//	"no_https"        => "NoHttps"
//	"_complex__case_" => "_Complex_Case_"
//	"some words"      => "SomeWords"
//	"GOLANG_IS_GREAT" => "GolangIsGreat"
func ToPascalCase(str string) string {
	return toCamelCase(str, true)
}

func toCamelCase(str string, isBig bool) string {
	if len(str) == 0 {
		return ""
	}

	buf := &stringBuilder{}
	var isFirstRuneCapitalized bool
	var r0, r1 rune
	var r0Unit, r1Unit string
	var size int

	// leading connector will appear in output.
	for len(str) > 0 {
		r0, size = utf8.DecodeRuneInString(str)
		r0Unit = str[:size]
		str = str[size:]

		if !isConnector(r0) {
			isFirstRuneCapitalized = isCapitalizedRune(r0)

			if isBig {
				r0 = unicode.ToTitle(r0)
			} else {
				r0 = unicode.ToLower(r0)
			}

			break
		}

		buf.WriteString(r0Unit)
	}

	if len(str) == 0 {
		// A special case for a string contains only 1 rune.
		// A connector is already written by the loop above.
		if size != 0 && !isConnector(r0) {
			writeUnit(buf, r0, r0Unit)
		}

		return buf.String()
	}

	for len(str) > 0 {
		r1, r1Unit = r0, r0Unit
		r0, size = utf8.DecodeRuneInString(str)
		r0Unit = str[:size]
		str = str[size:]

		if isConnector(r0) && isConnector(r1) {
			buf.WriteString(r1Unit)
			continue
		}

		if isConnector(r1) {
			isFirstRuneCapitalized = isCapitalizedRune(r0)
			r0 = unicode.ToTitle(r0)
		} else {
			if isFirstRuneCapitalized {
				if isCapitalizedRune(r0) {
					r0 = unicode.ToLower(r0)
				} else {
					isFirstRuneCapitalized = false
				}
			}

			writeUnit(buf, r1, r1Unit)
		}
	}

	writeUnit(buf, r0, r0Unit)
	return buf.String()
}

// ToSnakeCase can convert all upper case characters in a string to
// snake case format.
//
// Some samples.
//
//	"FirstName"    => "first_name"
//	"HTTPServer"   => "http_server"
//	"NoHTTPS"      => "no_https"
//	"GO_PATH"      => "go_path"
//	"GO PATH"      => "go_path"  // space is converted to underscore.
//	"GO-PATH"      => "go_path"  // hyphen is converted to underscore.
//	"http2xx"      => "http_2xx" // insert an underscore before a number and after an alphabet.
//	"HTTP20xOK"    => "http_20x_ok"
//	"Duration2m3s" => "duration_2m3s"
//	"Bld4Floor3rd" => "bld4_floor_3rd"
func ToSnakeCase(str string) string {
	return camelCaseToLowerCase(str, '_')
}

// ToKebabCase can convert all upper case characters in a string to
// kebab case format.
//
// Some samples.
//
//	"FirstName"    => "first-name"
//	"HTTPServer"   => "http-server"
//	"NoHTTPS"      => "no-https"
//	"GO_PATH"      => "go-path"
//	"GO PATH"      => "go-path"  // space is converted to '-'.
//	"GO-PATH"      => "go-path"  // hyphen is converted to '-'.
//	"http2xx"      => "http-2xx" // insert an underscore before a number and after an alphabet.
//	"HTTP20xOK"    => "http-20x-ok"
//	"Duration2m3s" => "duration-2m3s"
//	"Bld4Floor3rd" => "bld4-floor-3rd"
func ToKebabCase(str string) string {
	return camelCaseToLowerCase(str, '-')
}

func camelCaseToLowerCase(str string, connector rune) string {
	if len(str) == 0 {
		return ""
	}

	buf := &stringBuilder{}
	wt, word, remaining := nextWord(str)

	for len(remaining) > 0 {
		if wt != connectorWord {
			toLower(buf, wt, word, connector)
		}

		prev := wt
		last := word
		wt, word, remaining = nextWord(remaining)

		switch prev {
		case numberWord:
			for wt == alphabetWord || wt == numberWord {
				toLower(buf, wt, word, connector)
				wt, word, remaining = nextWord(remaining)
			}

			if wt != invalidWord && wt != punctWord && wt != connectorWord {
				buf.WriteRune(connector)
			}

		case connectorWord:
			toLower(buf, prev, last, connector)

		case punctWord:
			// nothing.

		default:
			if wt != numberWord {
				if wt != connectorWord && wt != punctWord {
					buf.WriteRune(connector)
				}

				break
			}

			if len(remaining) == 0 {
				break
			}

			last := word
			wt, word, remaining = nextWord(remaining)

			// consider number as a part of previous word.
			// e.g. "Bld4Floor" => "bld4_floor"
			if wt != alphabetWord {
				toLower(buf, numberWord, last, connector)

				if wt != connectorWord && wt != punctWord {
					buf.WriteRune(connector)
				}

				break
			}

			// if there are some lower case letters following a number,
			// add connector before the number.
			// e.g. "HTTP2xx" => "http_2xx"
			buf.WriteRune(connector)
			toLower(buf, numberWord, last, connector)

			for wt == alphabetWord || wt == numberWord {
				toLower(buf, wt, word, connector)
				wt, word, remaining = nextWord(remaining)
			}

			if wt != invalidWord && wt != connectorWord && wt != punctWord {
				buf.WriteRune(connector)
			}
		}
	}

	toLower(buf, wt, word, connector)
	return buf.String()
}

func isConnector(r rune) bool {
	return r == '-' || r == '_' || unicode.IsSpace(r)
}

type wordType int

const (
	invalidWord wordType = iota
	numberWord
	upperCaseWord
	alphabetWord
	connectorWord
	punctWord
	otherWord
)

// isCapitalizedRune reports whether r starts a capitalized word: uppercase
// letters (Lu) and titlecase letters (Lt) such as ǅ are both treated as
// capitalized. It is only a word-boundary predicate for case conversions.
// It does not mean ToUpper and ToTitle are interchangeable: ToTitle must be
// used whenever a titlecase form is required in the output.
func isCapitalizedRune(r rune) bool {
	return unicode.IsUpper(r) || unicode.IsTitle(r)
}

func nextWord(str string) (wt wordType, word, remaining string) {
	if len(str) == 0 {
		return
	}

	var offset int
	remaining = str
	r, size := nextValidRune(remaining, utf8.RuneError)
	offset += size

	if r == utf8.RuneError {
		wt = invalidWord
		word = str[:offset]
		remaining = str[offset:]
		return
	}

	switch {
	case isConnector(r):
		wt = connectorWord
		remaining = remaining[size:]

		for len(remaining) > 0 {
			r, size = nextValidRune(remaining, r)

			if !isConnector(r) {
				break
			}

			offset += size
			remaining = remaining[size:]
		}

	case unicode.IsPunct(r):
		wt = punctWord
		remaining = remaining[size:]

		for len(remaining) > 0 {
			r, size = nextValidRune(remaining, r)

			// '_' and '-' are both punctuation and connectors. A connector
			// must start its own word so that it can be converted to the
			// target connector, instead of being absorbed here and emitted
			// verbatim (which would leave e.g. ToKebabCase("a._b") as
			// "a._b" rather than "a.-b").
			if !unicode.IsPunct(r) || isConnector(r) {
				break
			}

			offset += size
			remaining = remaining[size:]
		}

	case isCapitalizedRune(r):
		wt = upperCaseWord
		remaining = remaining[size:]

		if len(remaining) == 0 {
			break
		}

		r, size = nextValidRune(remaining, r)

		switch {
		case isCapitalizedRune(r):
			prevSize := size
			offset += size
			remaining = remaining[size:]

			for len(remaining) > 0 {
				r, size = nextValidRune(remaining, r)

				if !isCapitalizedRune(r) {
					break
				}

				prevSize = size
				offset += size
				remaining = remaining[size:]
			}

			// it's a bit complex when dealing with a case like "HTTPStatus".
			// it's expected to be splitted into "HTTP" and "Status".
			// Therefore "S" should be in remaining instead of word.
			if len(remaining) > 0 && isAlphabet(r) {
				offset -= prevSize
				remaining = str[offset:]
			}

		case isAlphabet(r):
			offset += size
			remaining = remaining[size:]

			for len(remaining) > 0 {
				r, size = nextValidRune(remaining, r)

				if !isAlphabet(r) || isCapitalizedRune(r) {
					break
				}

				offset += size
				remaining = remaining[size:]
			}
		}

	case isAlphabet(r):
		wt = alphabetWord
		remaining = remaining[size:]

		for len(remaining) > 0 {
			r, size = nextValidRune(remaining, r)

			if !isAlphabet(r) || isCapitalizedRune(r) {
				break
			}

			offset += size
			remaining = remaining[size:]
		}

	case unicode.IsNumber(r):
		wt = numberWord
		remaining = remaining[size:]

		for len(remaining) > 0 {
			r, size = nextValidRune(remaining, r)

			if !unicode.IsNumber(r) {
				break
			}

			offset += size
			remaining = remaining[size:]
		}

	default:
		wt = otherWord
		remaining = remaining[size:]

		for len(remaining) > 0 {
			r, size = nextValidRune(remaining, r)

			if size == 0 || isConnector(r) || isAlphabet(r) || unicode.IsNumber(r) || unicode.IsPunct(r) {
				break
			}

			offset += size
			remaining = remaining[size:]
		}
	}

	word = str[:offset]
	return
}

func nextValidRune(str string, prev rune) (r rune, size int) {
	var sz int

	for len(str) > 0 {
		r, sz = utf8.DecodeRuneInString(str)
		size += sz

		if r != utf8.RuneError {
			return
		}

		str = str[sz:]
	}

	r = prev
	return
}

func toLower(buf *stringBuilder, wt wordType, str string, connector rune) {
	buf.Grow(buf.Len() + len(str))

	if wt != upperCaseWord && wt != connectorWord {
		buf.WriteString(str)
		return
	}

	for len(str) > 0 {
		r, size := utf8.DecodeRuneInString(str)

		if isConnector(r) {
			buf.WriteRune(connector)
		} else if isCapitalizedRune(r) {
			buf.WriteRune(unicode.ToLower(r))
		} else if size == 1 {
			// Preserve invalid bytes that decode to utf8.RuneError.
			buf.WriteByte(str[0])
		} else {
			buf.WriteRune(r)
		}

		str = str[size:]
	}
}

// SwapCase will swap characters case from upper to lower or lower to upper.
//
// It uses Unicode simple case mappings: uppercase (Lu) and titlecase (Lt)
// letters are mapped with the simple lowercase mapping, and lowercase (Ll)
// letters with the simple uppercase mapping. The lowercase branch must stay
// on the uppercase mapping, not the titlecase mapping: for example, 46
// Georgian lowercase letters have an identity titlecase mapping, so ა would
// stay unchanged instead of becoming Ა.
//
// SwapCase is not an involution for cased digraphs: ǅ → ǆ → Ǆ → ǆ.
func SwapCase(str string) string {
	var r rune
	var size int

	buf := &stringBuilder{}

	for len(str) > 0 {
		r, size = utf8.DecodeRuneInString(str)

		switch {
		case isCapitalizedRune(r):
			buf.WriteRune(unicode.ToLower(r))

		case unicode.IsLower(r):
			buf.WriteRune(unicode.ToUpper(r))

		default:
			buf.WriteString(str[:size])
		}

		str = str[size:]
	}

	return buf.String()
}

// FirstRuneToUpper converts first rune to upper case if necessary.
func FirstRuneToUpper(str string) string {
	if str == "" {
		return str
	}

	r, size := utf8.DecodeRuneInString(str)

	upper := unicode.ToUpper(r)
	if upper == r {
		return str
	}

	buf := &stringBuilder{}
	buf.WriteRune(upper)
	buf.WriteString(str[size:])
	return buf.String()
}

// FirstRuneToLower converts first rune to lower case if necessary.
func FirstRuneToLower(str string) string {
	if str == "" {
		return str
	}

	r, size := utf8.DecodeRuneInString(str)

	lower := unicode.ToLower(r)
	if lower == r {
		return str
	}

	buf := &stringBuilder{}
	buf.WriteRune(lower)
	buf.WriteString(str[size:])
	return buf.String()
}

// Shuffle randomizes runes in a string and returns the result.
// Invalid UTF-8 bytes are shuffled as single-byte units and kept unchanged.
// It uses default random source in `math/rand`.
func Shuffle(str string) string {
	if str == "" {
		return str
	}

	_, units := splitRuneUnits(str)
	index := 0

	for i := len(units) - 1; i > 0; i-- {
		index = rand.Intn(i + 1)

		if i != index {
			units[i], units[index] = units[index], units[i]
		}
	}

	buf := &stringBuilder{}
	buf.Grow(len(str))

	for _, unit := range units {
		buf.WriteString(unit)
	}

	return buf.String()
}

// ShuffleSource randomizes runes in a string with given random source.
// Invalid UTF-8 bytes are shuffled as single-byte units and kept unchanged.
func ShuffleSource(str string, src rand.Source) string {
	if str == "" {
		return str
	}

	_, units := splitRuneUnits(str)
	index := 0
	r := rand.New(src)

	for i := len(units) - 1; i > 0; i-- {
		index = r.Intn(i + 1)

		if i != index {
			units[i], units[index] = units[index], units[i]
		}
	}

	buf := &stringBuilder{}
	buf.Grow(len(str))

	for _, unit := range units {
		buf.WriteString(unit)
	}

	return buf.String()
}

// Successor returns the successor to string.
//
// If there is one alphanumeric rune is found in string, increase the rune by 1.
// If increment generates a "carry", the rune to the left of it is incremented.
// This process repeats until there is no carry, adding an additional rune if necessary.
//
// Letters and digits are different kinds of rune. A carry is not passed over a
// rune of another kind when at least one non-alphanumeric rune is skipped on the
// way; the carry rune is inserted in front of the rune which generated it
// instead. For example, the carry of "8a_9" is inserted in front of the "9", so
// the result is "8a_10".
//
// If there is no alphanumeric rune, the rightmost rune will be increased by 1
// regardless whether the result is a valid rune or not. An invalid UTF-8 byte
// is not a rune: it is kept unchanged and is never used as the increment
// target.
//
// Only following characters are alphanumeric.
//   - a - z
//   - A - Z
//   - 0 - 9
//
// Samples (borrowed from ruby's String#succ document):
//
//	"abcd"      => "abce"
//	"THX1138"   => "THX1139"
//	"<<koala>>" => "<<koalb>>"
//	"1999zzz"   => "2000aaa"
//	"ZZZ9999"   => "AAAA0000"
//	"***"       => "**+"
//	"8a_9"      => "8a_10"
func Successor(str string) string {
	if str == "" {
		return str
	}

	var r rune
	carry := ' '
	runes, units := splitRuneUnits(str)
	l := len(runes)
	lastAlphanumeric := l
	lastKind := invalidRuneKind
	skippedRune := false

	for i := l - 1; i >= 0; i-- {
		r = runes[i]

		// A carry is not passed over a rune of another kind (letter vs. number)
		// once at least one non-alphanumeric rune is skipped on the way.
		// The carry rune is inserted in front of the rune which generated it.
		if skippedRune && lastKind != invalidRuneKind {
			if kind := runeKindOf(r); kind != invalidRuneKind && kind != lastKind {
				break
			}
		}

		if ('a' <= r && r <= 'y') ||
			('A' <= r && r <= 'Y') ||
			('0' <= r && r <= '8') {
			runes[i]++
			carry = ' '
			lastAlphanumeric = i
			break
		}

		switch r {
		case 'z':
			runes[i] = 'a'
			carry = 'a'
			lastAlphanumeric = i
			lastKind = letterRuneKind
			skippedRune = false

		case 'Z':
			runes[i] = 'A'
			carry = 'A'
			lastAlphanumeric = i
			lastKind = letterRuneKind
			skippedRune = false

		case '9':
			runes[i] = '0'
			carry = '1'
			lastAlphanumeric = i
			lastKind = numberRuneKind
			skippedRune = false

		default:
			skippedRune = true
		}
	}

	// Needs to add one character for carry.
	if carry != ' ' {
		buf := &stringBuilder{}
		buf.Grow(l + 4) // Reserve enough space for write.

		for _, unit := range units[:lastAlphanumeric] {
			buf.WriteString(unit)
		}

		buf.WriteRune(carry)
		writeUnits(buf, runes, units, lastAlphanumeric)
		return buf.String()
	}

	// No alphanumeric character. Simply increase last rune's value. An
	// invalid byte is not a rune, so leave it as is instead of rewriting it
	// as U+FFFD.
	if lastAlphanumeric == l && !isInvalidByteUnit(runes[l-1], units[l-1]) {
		runes[l-1]++
	}

	buf := &stringBuilder{}
	buf.Grow(len(str))
	writeUnits(buf, runes, units, 0)
	return buf.String()
}

// runeKind is the kind of a rune which Successor can increase.
type runeKind int

const (
	invalidRuneKind runeKind = iota
	letterRuneKind
	numberRuneKind
)

// runeKindOf returns the Successor kind of r.
// Only a-z, A-Z and 0-9 are alphanumeric runes for Successor.
func runeKindOf(r rune) runeKind {
	switch {
	case 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z':
		return letterRuneKind

	case '0' <= r && r <= '9':
		return numberRuneKind
	}

	return invalidRuneKind
}
