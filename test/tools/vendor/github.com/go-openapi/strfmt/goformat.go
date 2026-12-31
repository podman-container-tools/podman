// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package strfmt

import (
	"net/url"
	"path"
	"reflect"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

// GoFormat describes the Go type of a format to a code generator.
type GoFormat struct {
	// Format is the name to pass to [Registry].Parse and [Registry].Validates.
	Format string

	// SwaggerType is the only swagger type this format applies to: "string", "number" or "integer".
	SwaggerType string

	// GoType is the name of the Go type, without its package.
	GoType string

	// PkgPath is the import path of the package that declares the Go type.
	PkgPath string

	// PkgName is the name of this package, which may differ from the last element of PkgPath,
	// e.g. "decimal" for "example.com/decimal/v3".
	PkgName string

	// Underlying is the kind of the Go type.
	Underlying Underlying

	// Zero is the Go expression of the initial value, without the package, e.g. "Date{}".
	//
	// [HexColor] and [RGBColor] start with a valid color because the empty string is not valid.
	Zero string

	// Ordered selects how generated code compares two values, to check minimum and maximum.
	Ordered Ordering

	// MultipleOf selects how generated code checks multipleOf.
	MultipleOf Divisibility

	// Validator is the name of the function that validates the format, without its package.
	//
	// It is empty if generated code can't call the validator by name: only an exported function of a package has such a name.
	// A closure, a method, a generic function or an unexported function does not.
	Validator string

	// ValidatorPkgPath is the import path of the package that declares Validator. It may differ from PkgPath.
	//
	// It is the path of a main package if the validator is declared there: other code can't import it.
	ValidatorPkgPath string

	// Registered is true when the format is known to a [Registry] at runtime.
	//
	// When false, generated code must not call Parse or Validates for this format.
	Registered bool
}

// IsScalar returns true if a Go constant converts to this type.
func (g GoFormat) IsScalar() bool {
	return g.Underlying != UnderlyingOther
}

// Underlying is the kind of a Go type, reduced to the cases that matter to a code generator.
type Underlying uint8

const (
	// UnderlyingOther is a struct, a slice, an array, etc. No constant converts to such a type.
	UnderlyingOther Underlying = iota

	// UnderlyingString is a type declared from string.
	UnderlyingString

	// UnderlyingInteger is a type declared from a signed or unsigned integer.
	UnderlyingInteger

	// UnderlyingFloat is a type declared from float32 or float64.
	UnderlyingFloat

	// UnderlyingBool is a type declared from bool.
	UnderlyingBool
)

// Ordering selects how generated code compares two values a and b.
//
// It is always [OrderedNone] for a string format, whatever the Go type:
// JSON schema applies minimum and maximum to numbers only.
type Ordering uint8

const (
	// OrderedNone means that values can't be compared.
	OrderedNone Ordering = iota

	// OrderedNative compares with a < b.
	OrderedNative

	// OrderedCmp compares with a.Cmp(b) < 0.
	OrderedCmp

	// OrderedCmpPointer compares with a.Cmp(&b) < 0.
	OrderedCmpPointer
)

// Divisibility selects how generated code checks that a value a is a multiple of b.
//
// It is always [MultipleOfNone] for a string format, whatever the Go type:
// JSON schema applies multipleOf to numbers only.
type Divisibility uint8

const (
	// MultipleOfNone means that there is no way to check it.
	MultipleOfNone Divisibility = iota

	// MultipleOfNative uses the native operators of a number.
	MultipleOfNative

	// MultipleOfMethod calls a.IsMultipleOf(b).
	MultipleOfMethod

	// MultipleOfMethodPointer calls a.IsMultipleOf(&b).
	MultipleOfMethodPointer
)

// goTypeOverride holds the facts that reflection gets wrong for a Go type. Empty fields are ignored.
type goTypeOverride struct {
	goType string
	zero   string
}

var goTypeOverrides = map[reflect.Type]goTypeOverride{ //nolint:gochecknoglobals // private lookup table, never modified
	reflect.TypeFor[Base64]():          {zero: "Base64([]byte(nil))"},
	reflect.TypeFor[DurationISO8601](): {goType: "DurationISO8601"}, // alias of a generic type
	reflect.TypeFor[HexColor]():        {zero: `HexColor("#000000")`},
	reflect.TypeFor[RGBColor]():        {zero: `RGBColor("rgb(0,0,0)")`},
}

// describe builds a [GoFormat] from a Go type and its validator.
//
// It returns false when another package can't refer to the type by name: unexported or generic type.
func describe(swaggerType, format string, t reflect.Type, validator Validator) (GoFormat, bool) {
	override := goTypeOverrides[t]

	name := override.goType
	if name == "" {
		name = t.Name()
	}
	if first, _ := utf8.DecodeRuneInString(name); !unicode.IsUpper(first) || strings.Contains(name, "[") {
		return GoFormat{}, false
	}

	zero := override.zero
	if zero == "" {
		zero = zeroOf(t, name)
	}

	pkgName, _, _ := strings.Cut(t.String(), ".")
	validatorPkgPath, validatorName := functionName(validator)

	return GoFormat{
		Format:      format,
		SwaggerType: swaggerType,
		GoType:      name,
		PkgPath:     t.PkgPath(),
		PkgName:     pkgName,
		Underlying:  underlyingOf(t),
		Zero:        zero,
		Ordered:     orderingOf(swaggerType, t),
		MultipleOf:  divisibilityOf(swaggerType, t),
		Registered:  true,

		Validator:        validatorName,
		ValidatorPkgPath: validatorPkgPath,
	}, true
}

// functionName returns the import path and the name of an exported function, or empty strings for any other function.
//
// The runtime names a function "example.com/shop.IsSKU", a closure "example.com/shop.Register.func1",
// a method value "example.com/shop.T.Check-fm" and a generic function "example.com/shop.Check[...]".
func functionName(validator Validator) (pkgPath, name string) {
	fn := runtime.FuncForPC(reflect.ValueOf(validator).Pointer())
	if fn == nil {
		return "", "" // the validator is nil
	}

	dir, last := path.Split(fn.Name())
	pkg, name, _ := strings.Cut(last, ".")
	if first, _ := utf8.DecodeRuneInString(name); !unicode.IsUpper(first) || strings.ContainsAny(name, ".[-") {
		return "", ""
	}

	// The linker escapes the dots of the last element: "gopkg.in/yaml%2ev3".
	pkgPath, err := url.PathUnescape(dir + pkg)
	if err != nil {
		return "", ""
	}

	return pkgPath, name
}

func underlyingOf(t reflect.Type) Underlying {
	switch t.Kind() {
	case reflect.String:
		return UnderlyingString
	case reflect.Bool:
		return UnderlyingBool
	case reflect.Float32, reflect.Float64:
		return UnderlyingFloat
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return UnderlyingInteger
	default:
		return UnderlyingOther
	}
}

// orderingOf prefers a Cmp method to the native operators.
func orderingOf(swaggerType string, t reflect.Type) Ordering {
	if swaggerType != swaggerNumber && swaggerType != swaggerInteger {
		return OrderedNone
	}

	switch methodArg(t, "Cmp", reflect.Int) {
	case t:
		return OrderedCmp
	case reflect.PointerTo(t):
		return OrderedCmpPointer
	}

	switch underlyingOf(t) {
	case UnderlyingInteger, UnderlyingFloat:
		return OrderedNative
	default:
		return OrderedNone
	}
}

// divisibilityOf prefers an IsMultipleOf method to the native operators.
func divisibilityOf(swaggerType string, t reflect.Type) Divisibility {
	if swaggerType != swaggerNumber && swaggerType != swaggerInteger {
		return MultipleOfNone
	}

	switch methodArg(t, "IsMultipleOf", reflect.Bool) {
	case t:
		return MultipleOfMethod
	case reflect.PointerTo(t):
		return MultipleOfMethodPointer
	}

	switch underlyingOf(t) {
	case UnderlyingInteger, UnderlyingFloat:
		return MultipleOfNative
	default:
		return MultipleOfNone
	}
}

// methodArg returns the type of the only argument of a method of t or *t, or nil if there is no such method
// with a single result of this kind.
func methodArg(t reflect.Type, name string, result reflect.Kind) reflect.Type {
	const receiverAndArg = 2
	m, ok := reflect.PointerTo(t).MethodByName(name)
	if !ok || m.Type.NumIn() != receiverAndArg || m.Type.NumOut() != 1 || m.Type.Out(0).Kind() != result {
		return nil
	}

	return m.Type.In(1)
}

func zeroOf(t reflect.Type, name string) string {
	switch t.Kind() {
	case reflect.String:
		return name + `("")`
	case reflect.Bool:
		return name + "(false)"
	case reflect.Slice, reflect.Map:
		return name + "(nil)"
	case reflect.Struct, reflect.Array:
		return name + "{}"
	default:
		return name + "(0)"
	}
}
