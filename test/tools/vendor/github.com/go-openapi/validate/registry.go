// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package validate

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"

	"github.com/go-openapi/spec"
	"github.com/go-openapi/strfmt"
)

// knowsStringFormat returns true if the registry can validate a string against this format.
//
// A registry that does not implement [strfmt.SchemaRegistry] only holds string formats.
func knowsStringFormat(registry strfmt.Registry, format string) bool {
	if schemas, ok := registry.(strfmt.SchemaRegistry); ok {
		_, ok = schemas.FormatType(stringType, format)

		return ok
	}

	return registry != nil && registry.ContainsName(format)
}

// knowsNumberFormat returns true if the registry can validate a number against this format.
//
// The format must apply to one of the types of the schema, or to any number if the schema has no type.
func knowsNumberFormat(registry strfmt.Registry, types spec.StringOrArray, format string) bool {
	if format == "" {
		return false
	}

	schemas, ok := registry.(strfmt.SchemaRegistry)
	if !ok {
		return false
	}

	for _, swaggerType := range []string{integerType, numberType} {
		if len(types) > 0 && !slices.Contains(types, swaggerType) {
			continue
		}
		if _, ok = schemas.FormatType(swaggerType, format); ok {
			return true
		}
	}

	return false
}

// schemaInfoFromRegistry returns the JSON type and the format of a Go type.
//
// It falls back to [strfmt.Default] when the registry does not know the Go type.
func schemaInfoFromRegistry(registry strfmt.Registry, goType reflect.Type) (jsonType, format string, ok bool) {
	named := goType
	if named.Kind() == reflect.Pointer {
		named = named.Elem()
	}
	if named.PkgPath() == "" {
		// Skip the lookup for plain JSON data: a builtin or unnamed type has no method, so it is never registered.
		return "", "", false
	}

	for _, known := range []strfmt.Registry{registry, strfmt.Default} {
		schemas, isSchemaRegistry := known.(strfmt.SchemaRegistry)
		if !isSchemaRegistry {
			continue
		}
		if jsonType, format, ok = schemas.SchemaInfo(named); ok {
			return jsonType, format, true
		}
	}

	return "", "", false
}

// numberText returns the JSON text of a number, to check it against a format.
//
// A [json.Number] and a type that implements [json.Marshaler] keep all their digits.
// A float64 decoded from JSON has already lost the digits that it can't hold: 1.10 is written as 1.1.
func numberText(val any) (string, bool) {
	switch v := val.(type) {
	case json.Number:
		return v.String(), true
	case json.Marshaler:
		text, err := v.MarshalJSON()

		return string(text), err == nil
	}

	const decimalBase = 10
	v := reflect.Indirect(reflect.ValueOf(val))
	switch {
	case v.CanInt():
		return strconv.FormatInt(v.Int(), decimalBase), true
	case v.CanUint():
		return strconv.FormatUint(v.Uint(), decimalBase), true
	case v.CanFloat():
		return strconv.FormatFloat(v.Float(), 'f', -1, v.Type().Bits()), true
	default:
		return "", false
	}
}

func isNumberKind(kind reflect.Kind) bool {
	return kind >= reflect.Int && kind <= reflect.Uint64 || kind == reflect.Float32 || kind == reflect.Float64
}
