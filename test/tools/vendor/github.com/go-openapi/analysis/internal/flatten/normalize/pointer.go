// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package normalize

import (
	"net/url"
	"strings"

	"github.com/go-openapi/spec"
)

// PointerRef builds a $ref from a JSON pointer such as "#/definitions/Pet".
//
// [spec.MustCreateRef] panics on a "%" that does not start a URL escape, e.g. in a definition named "100%".
// PointerRef escapes it, and leaves valid escapes unchanged: the pointer may come from another $ref.
func PointerRef(pointer string) spec.Ref {
	return spec.MustCreateRef(escapePercent(pointer))
}

// UnescapePointer removes the URL escapes that [spec.Ref] adds to a pointer, e.g. for "{}" in a path.
//
// A "%" that does not start a URL escape remains.
func UnescapePointer(pointer string) string {
	unescaped, err := url.PathUnescape(escapePercent(pointer))
	if err != nil {
		return pointer
	}

	return unescaped
}

func escapePercent(pointer string) string {
	if !strings.Contains(pointer, "%") {
		return pointer
	}

	var b strings.Builder
	for i := range len(pointer) {
		b.WriteByte(pointer[i])
		if pointer[i] == '%' && (i+2 >= len(pointer) || !isHex(pointer[i+1]) || !isHex(pointer[i+2])) {
			b.WriteString("25")
		}
	}

	return b.String()
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}
