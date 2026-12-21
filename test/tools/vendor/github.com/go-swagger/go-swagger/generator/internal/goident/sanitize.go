// SPDX-FileCopyrightText: Copyright 2015-2026 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package goident

import (
	"fmt"
	"go/token"
	"strings"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
)

// Failsafe codegen & Security helpers for spec-supplied identifier overrides.
//
// Extensions such as x-go-name and x-go-type let a spec author choose the exact
// Go identifier emitted into generated source.
//
// Those values are written verbatim into identifier or type-reference positions,
// so a value that is not a plain Go identifier (e.g. one carrying newlines, braces or backticks)
// can break out of its syntactic slot and inject arbitrary top-level declarations
// into the generated code.
//
// Whether accidental or from a malicious origin, we want the codegen to detect this situation early on.
//
// We validate-and-reject rather than silently mangle: a legitimate override is a valid Go identifier
// and passes unchanged, while a hostile value fails generation with a clear error instead of being quietly rewritten.

// IsIdentifier reports whether s is a single, valid, non-blank Go identifier.
//
// go/token.IsIdentifier already rejects keywords, the empty string and any
// string containing non-identifier runes (whitespace, punctuation, …). We also
// reject the blank identifier "_", which is never a meaningful override.
func IsIdentifier(s string) bool {
	return s != "_" && token.IsIdentifier(s)
}

// IsQualifiedType reports whether s is a valid Go type-name reference: a
// dotted sequence of identifiers, e.g. "MyType" or "pkg.MyType".
//
// It deliberately rejects anything carrying whitespace, brackets, operators or
// statement separators — exactly what an injection payload needs to escape the
// type-reference position.
func IsQualifiedType(s string) bool {
	if s == "" {
		return false
	}

	for part := range strings.SplitSeq(s, ".") {
		if !IsIdentifier(part) {
			return false
		}
	}

	return true
}

// builtinTypes lists the Go types an x-go-type may name without an import: the predeclared basic types, and []byte.
var builtinTypes = map[string]struct{}{
	"bool": {}, "string": {}, "byte": {}, "rune": {}, "[]byte": {},
	"int": {}, "int8": {}, "int16": {}, "int32": {}, "int64": {},
	"uint": {}, "uint8": {}, "uint16": {}, "uint32": {}, "uint64": {}, "uintptr": {},
	"float32": {}, "float64": {}, "complex64": {}, "complex128": {},
}

// IsBuiltinType reports whether s is a Go builtin type that needs no import: a predeclared basic type such as
// "string" or "int64", or "[]byte".
//
// It is an allowlist: "[]byte" is the only accepted type that is not a plain identifier.
func IsBuiltinType(s string) bool {
	_, ok := builtinTypes[s]

	return ok
}

// validateGoIdentifierExtension validates an x-go-name value that is emitted as a
// Go identifier. It returns a descriptive error when the value is not a plain Go
// identifier.
func validateGoIdentifierExtension(value string) error {
	if IsIdentifier(value) {
		return nil
	}

	return fmt.Errorf("%s value %q is not a valid Go identifier: a spec-supplied Go name is emitted verbatim into generated source and must match the Go identifier syntax", extensions.GoName, value)
}

// SanitizeNameOverride returns an x-go-name override and true when it is a valid Go
// identifier (or empty), and "" and false otherwise.
//
// It is used at the call sites that consume x-go-name raw and cannot return an
// error: returning "" makes the caller fall back to its default, mangled name,
// so a hostile value can neither break out of an identifier position nor leak
// into a comment. The caller reports the skipped value.
func SanitizeNameOverride(value string) (string, bool) {
	if value == "" || IsIdentifier(value) {
		return value, true
	}

	return "", false
}
