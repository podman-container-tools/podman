// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package strfmt

import (
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/go-viper/mapstructure/v2"
)

// Format represents a string format.
//
// All implementations of Format provide a string representation and text
// marshaling/unmarshaling interface to be used by encoders (e.g. encoding/[json]).
type Format interface {
	String() string
	encoding.TextMarshaler
	encoding.TextUnmarshaler
}

// NumberFormat represents a format that applies to a JSON number.
//
// MarshalJSON and String must write a JSON number, without quotes.
// Generated code calls String to write a query, path or header parameter.
type NumberFormat interface {
	fmt.Stringer
	json.Marshaler
	json.Unmarshaler
}

// Registry is a registry of string formats, with a validation method.
type Registry interface {
	// Add adds or replaces a string format, and returns true if the format is new.
	//
	// It is intended for init time.
	// The registries of this package panic if the name or the Go type is already registered for a number format.
	Add(name string, strfmt Format, validator Validator) bool
	DelByName(name string) bool
	GetType(name string) (reflect.Type, bool)
	ContainsName(name string) bool
	Validates(name, data string) bool
	Parse(name, data string) (any, error)
	MapStructureHookFunc() mapstructure.DecodeHookFunc
}

// SchemaRegistry maps formats to Go types, for a spec or data validator.
//
// A format applies to one swagger type only: "string", "number" or "integer".
type SchemaRegistry interface {
	// FormatType returns the Go type of a format, for a swagger type.
	//
	// It returns false if the format is unknown or applies to another swagger type,
	// e.g. "duration" with an "integer".
	FormatType(swaggerType, format string) (reflect.Type, bool)

	// SchemaInfo returns the swagger type and the format of a Go type, or of a pointer to this type.
	//
	// When a Go type has several formats, it returns the first one registered.
	SchemaInfo(goType reflect.Type) (swaggerType, format string, ok bool)
}

// CodegenRegistry maps formats to Go types, for a code generator.
//
// It does not expose any [reflect.Type], so an implementation may describe types that are not linked in the generator.
type CodegenRegistry interface {
	// GoFormat describes the Go type of a format, for a swagger type.
	//
	// It returns false if the format is unknown, if it applies to another swagger type,
	// or if generated code can't refer to its Go type by name.
	GoFormat(swaggerType, format string) (GoFormat, bool)
}

// ExtendedRegistry is a [Registry] that also serves validators and code generators.
//
// All registries built by this package implement it: use a type assertion on [Default] or on the result of [NewFormats].
type ExtendedRegistry interface {
	Registry
	SchemaRegistry
	CodegenRegistry

	// AddNumber adds or replaces a format that applies to a "number" or to an "integer".
	//
	// The value passed as format is a sample: AddNumber writes it to check that it yields a JSON number.
	// The validator receives the text of the JSON number.
	//
	// The registry does not check the value any further: the Go type and the validator must reject what they don't support,
	// e.g. "1.5" for an "integer".
	//
	// It returns an error wrapping [ErrFormat] and leaves the registry unchanged if:
	//
	//   - swaggerType is neither "number" nor "integer"
	//   - format or validator is nil
	//   - the sample does not write a JSON number
	//   - the name or the Go type is already registered for another swagger type
	AddNumber(swaggerType, name string, format NumberFormat, validator Validator) error
}
