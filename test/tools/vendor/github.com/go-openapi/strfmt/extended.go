// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package strfmt

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/go-openapi/errors"
)

const (
	swaggerString  = "string"
	swaggerNumber  = "number"
	swaggerInteger = "integer"
)

var _ ExtendedRegistry = (*defaultFormats)(nil)

// CloneRegistry returns a copy of a registry, e.g. of [Default] or [JSONSchema2020Registry].
//
// Formats added to the copy, replaced or deleted there do not change the original, and vice versa.
// The copy normalizes names like the original, unlike [NewFormats], which always uses [DefaultNameNormalizer].
//
// It returns false if this package did not build the registry.
func CloneRegistry(registry Registry) (ExtendedRegistry, bool) { //nolint:ireturn // the registries are interfaces by design
	original, ok := registry.(*defaultFormats)
	if !ok || original == nil {
		return nil, false
	}

	original.Lock()
	defer original.Unlock()

	return &defaultFormats{
		data:          slices.Clone(original.data),
		normalizeName: original.normalizeName,
	}, true
}

// AddNumber adds or replaces a format that applies to a "number" or to an "integer".
func (f *defaultFormats) AddNumber(swaggerType, name string, format NumberFormat, validator Validator) error {
	if swaggerType != swaggerNumber && swaggerType != swaggerInteger {
		return fmt.Errorf("format %q: swagger type must be number or integer, but got %q: %w", name, swaggerType, ErrFormat)
	}
	if validator == nil {
		return fmt.Errorf("format %q: a validator is required: %w", name, ErrFormat)
	}
	if err := checkNumberFormat(name, format); err != nil {
		return err
	}

	tpe := reflect.TypeOf(format)
	if tpe.Kind() == reflect.Pointer {
		tpe = tpe.Elem()
	}

	f.Lock()
	defer f.Unlock()

	if err := f.checkConflict(swaggerType, name, tpe); err != nil {
		return err
	}

	nme := f.normalizeName(name)
	known := knownFormat{Name: nme, OrigName: name, SwaggerType: swaggerType, Type: tpe, Validator: validator}
	for i, v := range f.data {
		if v.Name == nme {
			f.data[i] = known
			return nil
		}
	}
	f.data = append(f.data, known)

	return nil
}

// checkConflict returns an error if the name or the Go type is registered for another swagger type.
//
// The caller must hold the lock.
func (f *defaultFormats) checkConflict(swaggerType, name string, goType reflect.Type) error {
	nme := f.normalizeName(name)
	for _, v := range f.data {
		if v.SwaggerType != swaggerType && (v.Name == nme || v.Type == goType) {
			return fmt.Errorf("format %q: already registered for a %s, as %q with type %v: %w",
				name, v.SwaggerType, v.OrigName, v.Type, ErrFormat)
		}
	}

	return nil
}

// FormatType returns the Go type of a format, for a swagger type.
func (f *defaultFormats) FormatType(swaggerType, format string) (reflect.Type, bool) {
	known, ok := f.lookup(swaggerType, format)

	return known.Type, ok
}

// SchemaInfo returns the swagger type and the format of a Go type, or of a pointer to this type.
func (f *defaultFormats) SchemaInfo(goType reflect.Type) (swaggerType, format string, ok bool) {
	if goType == nil {
		return "", "", false
	}
	if goType.Kind() == reflect.Pointer {
		goType = goType.Elem()
	}

	f.Lock()
	defer f.Unlock()

	for _, v := range f.data {
		if v.Type != goType {
			continue
		}

		// A registry may share its seeds with another one that has a different normalizer.
		// "duration" is then the original name of a format that this registry resolves to another type.
		if f.normalizeName(v.OrigName) != v.Name {
			return v.SwaggerType, v.Name, true
		}

		return v.SwaggerType, v.OrigName, true
	}

	return "", "", false
}

// GoFormat describes the Go type of a format, for a swagger type.
func (f *defaultFormats) GoFormat(swaggerType, format string) (GoFormat, bool) {
	known, ok := f.lookup(swaggerType, format)
	if !ok {
		return GoFormat{}, false
	}

	return describe(known.SwaggerType, format, known.Type, known.Validator)
}

func (f *defaultFormats) lookup(swaggerType, format string) (knownFormat, bool) {
	f.Lock()
	defer f.Unlock()

	nme := f.normalizeName(format)
	for _, v := range f.data {
		if v.Name == nme && v.SwaggerType == swaggerType {
			return v, true
		}
	}

	return knownFormat{}, false
}

// checkNumberFormat verifies that a sample value writes a JSON number.
//
// Some decimal types write a quoted string by default.
func checkNumberFormat(name string, format NumberFormat) error {
	val := reflect.ValueOf(format)
	if !val.IsValid() || (val.Kind() == reflect.Pointer && val.IsNil()) {
		return fmt.Errorf("format %q: a non-nil value is required: %w", name, ErrFormat)
	}

	data, err := json.Marshal(format)
	if err != nil {
		return fmt.Errorf("format %q: can't write a JSON number: %w: %w", name, err, ErrFormat)
	}
	if !isJSONNumber(string(data)) {
		return fmt.Errorf("format %q: %T writes %s, which is not a JSON number: %w", name, format, data, ErrFormat)
	}
	if str := format.String(); !isJSONNumber(str) {
		return fmt.Errorf("format %q: %T.String returns %q, which is not a JSON number: %w", name, format, str, ErrFormat)
	}

	return nil
}

func parseNumber(target any, name, data string) (any, error) {
	dec, ok := target.(json.Unmarshaler)
	if !ok {
		return nil, errors.InvalidTypeName(name)
	}
	if !isJSONNumber(data) {
		return nil, fmt.Errorf("format %q: %q is not a JSON number: %w", name, data, ErrFormat)
	}
	if err := dec.UnmarshalJSON([]byte(data)); err != nil {
		return nil, err
	}

	return target, nil
}

// isJSONNumber checks the first and last characters because [json.Valid] accepts any JSON value and surrounding spaces.
func isJSONNumber(data string) bool {
	if data == "" || !strings.ContainsRune("-0123456789", rune(data[0])) || !strings.ContainsRune("0123456789", rune(data[len(data)-1])) {
		return false
	}

	return json.Valid([]byte(data))
}
