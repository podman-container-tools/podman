// Copyright 2015 Huan Du. All rights reserved.
// Licensed under the MIT license that can be found in the LICENSE file.

package xstrings

import "unicode/utf8"

const bufferMaxInitGrowSize = 2048

// Lazy initialize a buffer.
func allocBuffer(orig, cur string) *stringBuilder {
	output := &stringBuilder{}
	maxSize := len(orig) * 4

	// Avoid to reserve too much memory at once.
	if maxSize > bufferMaxInitGrowSize {
		maxSize = bufferMaxInitGrowSize
	}

	output.Grow(maxSize)
	output.WriteString(orig[:len(orig)-len(cur)])
	return output
}

// splitRuneUnits splits str into decoded runes and their original byte
// sequences. An invalid UTF-8 byte decodes to utf8.RuneError with size 1 and
// is kept as a one-byte unit, so callers can write it back unchanged instead
// of replacing it with the three-byte U+FFFD encoding.
func splitRuneUnits(str string) (runes []rune, units []string) {
	for len(str) > 0 {
		r, size := utf8.DecodeRuneInString(str)
		runes = append(runes, r)
		units = append(units, str[:size])
		str = str[size:]
	}

	return
}

// isInvalidByteUnit reports whether the unit is a single invalid UTF-8 byte
// rather than a valid U+FFFD rune.
func isInvalidByteUnit(r rune, unit string) bool {
	return r == utf8.RuneError && len(unit) == 1
}

// writeUnit writes a decoded rune to buf. When r is a RuneError decoded from
// a single invalid byte, the original byte is copied verbatim. Valid U+FFFD
// runes keep their normal three-byte encoding.
func writeUnit(buf *stringBuilder, r rune, unit string) {
	if isInvalidByteUnit(r, unit) {
		buf.WriteString(unit)
		return
	}

	buf.WriteRune(r)
}

// writeUnits writes runes from index from, preserving the original bytes of
// any invalid byte units.
func writeUnits(buf *stringBuilder, runes []rune, units []string, from int) {
	for i := from; i < len(runes); i++ {
		writeUnit(buf, runes[i], units[i])
	}
}
