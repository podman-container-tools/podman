// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package goident

import (
	"fmt"
	"unicode"

	"github.com/go-openapi/spec"
	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/naming"
)

// ExportName returns the Go identifier to emit in generated code.
func ExportName(rawName string, explicit bool, mangler naming.Mangler) string {
	if rawName == "" {
		return "Empty"
	}
	if explicit {
		runes := []rune(rawName)
		switch runes[0] {
		case '+', '-', '#', '_', '*', '/', '=':
			return naming.PrefixForName(rawName)
		}
		runes[0] = unicode.ToUpper(runes[0])
		return string(runes)
	}
	return mangler.ExportedName(rawName)
}

// SchemaName returns the exported Go identifier for a schema: its x-go-name when valid, else the mangled fallback.
func SchemaName(sch *spec.Schema, fallback string, mangler naming.Mangler) string {
	return ExtensionName(sch.Extensions, fallback, mangler)
}

// ExtensionName returns the exported Go identifier for an object that may carry x-go-name.
// When x-go-name is present but invalid, the fallback is mangled normally (no error).
func ExtensionName(ext spec.Extensions, fallback string, mangler naming.Mangler) string {
	name, err := ExtensionNameOrError(ext, fallback, mangler)
	if err != nil {
		return ExportName(fallback, false, mangler)
	}
	return name
}

// ExtensionNameOrError returns the exported Go identifier for an object that may carry x-go-name.
//
// It returns an error when x-go-name is not a string or does not yield a valid Go identifier.
func ExtensionNameOrError(ext spec.Extensions, fallback string, mangler naming.Mangler) (string, error) {
	if raw, exists := ext[extensions.GoName]; exists {
		gn, ok := raw.(string)
		if !ok {
			return "", fmt.Errorf(`"x-go-name" field must be a string, not a %T`, raw)
		}
		name := ExportName(gn, true, mangler)
		// Input sanitization (prevents invalid codegen and code injection from an
		// untrusted spec). The explicit x-go-name only has its first rune upper-cased
		// and is otherwise emitted verbatim as a Go identifier. Reject any value that
		// does not yield a plain identifier so it cannot break out of its syntactic
		// slot. Callers using ExtensionName fall back to the mangled name; callers
		// using this function directly (e.g. parameters) surface the error.
		if err := validateGoIdentifierExtension(name); err != nil {
			return "", err
		}

		return name, nil
	}
	return ExportName(fallback, false, mangler), nil
}
