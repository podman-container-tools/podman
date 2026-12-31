// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"strings"

	"github.com/go-openapi/strfmt"
)

const strfmtPkgPath = "github.com/go-openapi/strfmt"

// zeroes maps a builtin Go type to its zero value. The zero value of a format comes from [strfmt.GoFormat].
var zeroes = map[string]string{
	"bool":    "false",
	"float32": "0",
	"float64": "0",
	"int":     "0",
	"int8":    "0",
	"int16":   "0",
	"int32":   "0",
	"int64":   "0",
	"string":  "\"\"",
	"uint":    "0",
	"uint8":   "0",
	"uint16":  "0",
	"uint32":  "0",
	"uint64":  "0",
}

// conversion functions from string representation to a numerical or boolean
// primitive type.
var stringConverters = map[string]string{
	"bool":    "conv.ConvertBool",
	"float32": "conv.ConvertFloat32",
	"float64": "conv.ConvertFloat64",
	"int8":    "conv.ConvertInt8",
	"int16":   "conv.ConvertInt16",
	"int32":   "conv.ConvertInt32",
	"int64":   "conv.ConvertInt64",
	"uint8":   "conv.ConvertUint8",
	"uint16":  "conv.ConvertUint16",
	"uint32":  "conv.ConvertUint32",
	"uint64":  "conv.ConvertUint64",
}

const (
	// generic converters.
	formatFloat = "conv.FormatFloat"
	formatInt   = "conv.FormatInteger"
	formatUint  = "conv.FormatUinteger"
)

// formatting (string representation) functions from a native representation
// of a numerical or boolean primitive type.
var stringFormatters = map[string]string{
	"bool":    "conv.FormatBool",
	"float32": formatFloat,
	"float64": formatFloat,
	"int8":    formatInt,
	"int16":   formatInt,
	"int32":   formatInt,
	"int64":   formatInt,
	"uint8":   formatUint,
	"uint16":  formatUint,
	"uint32":  formatUint,
	"uint64":  formatUint,
}

// typeMapping contains a mapping of type name to go type.
var typeMapping = map[string]string{
	// Standard formats with native, straightforward, mapping
	"string":  "string",
	"boolean": "bool",
	"integer": "int64",
	"number":  "float64",
	// For file producers
	"file": "runtime.File",
}

// swaggerTypeName contains a mapping from go type to swagger type or format.
var swaggerTypeName map[string]string

func init() {
	// build the reverse-lookup index of typeMapping
	swaggerTypeName = make(map[string]string)
	for k, v := range typeMapping {
		swaggerTypeName[v] = k
	}
}

// nativeFormats maps the formats of a swagger type to a builtin Go type, or to runtime.File.
//
// Any other format comes from the registry of [GenOpts]: see [goFormats]. Keys have no dashes.
var nativeFormats = map[string]map[string]string{
	"number": {
		"double": "float64",
		"float":  "float32",
		"int":    "int64",
		"int8":   "int8",
		"int16":  "int16",
		"int32":  "int32",
		"int64":  "int64",
		"uint":   "uint64",
		"uint8":  "uint8",
		"uint16": "uint16",
		"uint32": "uint32",
		"uint64": "uint64",
	},
	"integer": {
		"int":    "int64",
		"int8":   "int8",
		"int16":  "int16",
		"int32":  "int32",
		"int64":  "int64",
		"uint":   "uint64",
		"uint8":  "uint8",
		"uint16": "uint16",
		"uint32": "uint32",
		"uint64": "uint64",
	},
	"string": {
		"char": "rune",
		// For file producers
		"file": "runtime.File",
	},
}

// go primitive types.
var primitives = map[string]struct{}{
	"bool":       {},
	"byte":       {},
	"[]byte":     {},
	"complex64":  {},
	"complex128": {},
	"float32":    {},
	"float64":    {},
	"int":        {},
	"int8":       {},
	"int16":      {},
	"int32":      {},
	"int64":      {},
	"rune":       {},
	"string":     {},
	"uint":       {},
	"uint8":      {},
	"uint16":     {},
	"uint32":     {},
	"uint64":     {},
}

// goFormats resolves a swagger format to a Go type.
//
// The registry describes every format that has its own Go type, such as strfmt.DateTime.
type goFormats struct {
	registry strfmt.CodegenRegistry
}

// resolve returns the Go type of a format, for a swagger type.
//
// The description is nil when the Go type is builtin: no function of the generated code parses it with the registry.
// The registry goes first, so it may replace a native format such as "double".
func (f goFormats) resolve(swaggerType, format string) (goType string, described *strfmt.GoFormat, ok bool) {
	goFormat, ok := f.registry.GoFormat(swaggerType, format)
	if ok {
		if goFormat.PkgPath == "" {
			return goFormat.GoType, nil, true
		}

		return qualifiedGoType(goFormat), &goFormat, true
	}

	goType, ok = nativeFormats[swaggerType][strings.ReplaceAll(format, "-", "")]

	return goType, nil, ok
}

// qualifiedGoType returns the Go type of a format with its package, e.g. "strfmt.DateTime".
func qualifiedGoType(goFormat strfmt.GoFormat) string {
	return goFormat.PkgName + "." + goFormat.GoType
}

// importFormat adds the package of the Go type of a format to imports. The templates already import strfmt.
func importFormat(imports map[string]string, goFormat *strfmt.GoFormat) {
	if goFormat != nil && goFormat.PkgPath != strfmtPkgPath {
		imports[goFormat.PkgName] = goFormat.PkgPath
	}
}

// isScalarGoType tells if a builtin goType satisfies validate.Scalar: a Go string, boolean or number.
func isScalarGoType(goType string) bool {
	switch goType {
	case "[]byte", "complex64", "complex128":
		return false
	}

	_, ok := primitives[goType]

	return ok
}
