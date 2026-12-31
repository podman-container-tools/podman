// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/go-openapi/spec"
	"github.com/go-openapi/strfmt"
	"github.com/go-swagger/go-swagger/generator/internal/funcmaps"
)

// IsNumberFormat tells if the registry describes the format of a number or an integer, like strfmt.BigInt.
//
// Such a type reads and writes a JSON number with UnmarshalJSON and MarshalJSON.
func (rt resolvedType) IsNumberFormat() bool {
	return rt.goFormat != nil && (rt.goFormat.SwaggerType == number || rt.goFormat.SwaggerType == integer)
}

// HasCmp tells if the Go type of a number format compares its values with a Cmp method, not with the operator <.
func (rt resolvedType) HasCmp() bool {
	return rt.IsNumberFormat() && (rt.goFormat.Ordered == strfmt.OrderedCmp || rt.goFormat.Ordered == strfmt.OrderedCmpPointer)
}

// CmpFunc returns the Go function that compares two values of the type with Cmp, or an empty string when the format has no
// Cmp method.
//
// It is a method expression, such as strfmt.BigInt.Cmp, or a function literal for a type declared from the one of the
// format: a definition or an enum has no Cmp method.
func (rt resolvedType) CmpFunc() string {
	if !rt.HasCmp() || rt.IsExternal || !rt.IsPrimitive {
		return ""
	}

	goType, formatType := strings.TrimPrefix(rt.GoType, "*"), qualifiedGoType(*rt.goFormat)
	switch {
	case !rt.isFormatType(goType):
		return fmt.Sprintf("func(a, b %s) int { x, y := %s(a), %s(b); return x.Cmp(%s) }", goType, formatType, formatType, rt.CmpOperand("y"))
	case rt.goFormat.Ordered == strfmt.OrderedCmpPointer:
		return fmt.Sprintf("func(a, b %s) int { return a.Cmp(&b) }", goType)
	default:
		return goType + ".Cmp"
	}
}

// FormatCmpFunc is [resolvedType.CmpFunc] for values converted to the Go type of the format.
func (rt resolvedType) FormatCmpFunc() string {
	rt.GoType = qualifiedGoType(*rt.goFormat)

	return rt.CmpFunc()
}

// CmpOperand returns the argument of validate.MaximumCmp and validate.MinimumCmp for a variable of the Go type of the
// format: its address when Cmp takes a pointer, as for [math/big.Int].
func (rt resolvedType) CmpOperand(variable string) string {
	if rt.goFormat != nil && rt.goFormat.Ordered == strfmt.OrderedCmpPointer {
		return "&" + variable
	}

	return variable
}

// HasMultipleOf tells if the Go type of a number format has an IsMultipleOf method.
func (rt resolvedType) HasMultipleOf() bool {
	return rt.IsNumberFormat() &&
		(rt.goFormat.MultipleOf == strfmt.MultipleOfMethod || rt.goFormat.MultipleOf == strfmt.MultipleOfMethodPointer)
}

// MultipleOfOperand returns the argument of validate.IsMultipleOf for a variable of the Go type of the format: its address
// when IsMultipleOf takes a pointer.
func (rt resolvedType) MultipleOfOperand(variable string) string {
	if rt.goFormat != nil && rt.goFormat.MultipleOf == strfmt.MultipleOfMethodPointer {
		return "&" + variable
	}

	return variable
}

// MultipleOfFactor returns the factor of a number format as a JSON number that its Go type can read, or an empty string when
// every value is a multiple of it.
//
// An integer is a multiple of the fraction p/q, in lowest terms, when it is a multiple of p: 2.5 gives 5, and 0.5 gives 1.
func (rt resolvedType) MultipleOfFactor(factor float64) string {
	text := numberText(factor)
	if rt.SwaggerType != integer {
		return text
	}

	fraction, ok := new(big.Rat).SetString(text)
	if !ok {
		return text
	}
	if numerator := fraction.Num().String(); numerator != "1" {
		return numerator
	}

	return ""
}

// numberBound is a maximum or a minimum, as a JSON number that the Go type of a number format can read.
type numberBound struct {
	Text      string
	Exclusive bool
}

// MaximumBound returns the maximum of a number format.
func (rt resolvedType) MaximumBound(maximum float64, exclusive bool) numberBound {
	return rt.numberBound(maximum, math.Floor(maximum), exclusive)
}

// MinimumBound returns the minimum of a number format.
func (rt resolvedType) MinimumBound(minimum float64, exclusive bool) numberBound {
	return rt.numberBound(minimum, math.Ceil(minimum), exclusive)
}

// numberBound replaces the bound of an integer by the closest integer allowed: "x < 1.5" is "x <= 1".
func (rt resolvedType) numberBound(bound, rounded float64, exclusive bool) numberBound {
	if rt.SwaggerType == integer && bound != rounded {
		bound, exclusive = rounded, false
	}

	return numberBound{Text: numberText(bound), Exclusive: exclusive}
}

// maximumLiteral returns the Go literal that generated code uses for a maximum, or an empty string when there is none.
//
// It is a number, or a string with the JSON number that the Go type of a number format reads.
func (rt resolvedType) maximumLiteral(maximum *float64, exclusive bool, goType string) string {
	if maximum == nil || !rt.HasCmp() {
		return funcmaps.NumericLiteral(maximum, goType, true)
	}

	return strconv.Quote(rt.MaximumBound(*maximum, exclusive).Text)
}

// minimumLiteral is [resolvedType.maximumLiteral] for a minimum.
func (rt resolvedType) minimumLiteral(minimum *float64, exclusive bool, goType string) string {
	if minimum == nil || !rt.HasCmp() {
		return funcmaps.NumericLiteral(minimum, goType, true)
	}

	return strconv.Quote(rt.MinimumBound(*minimum, exclusive).Text)
}

// multipleOfLiteral is [resolvedType.maximumLiteral] for the factor of multipleOf.
//
// It is empty when every value is a multiple of the factor: there is nothing to check.
func (rt resolvedType) multipleOfLiteral(multipleOf *float64, goType string) string {
	if multipleOf == nil || !rt.HasMultipleOf() {
		return funcmaps.NumericLiteral(multipleOf, goType, false)
	}

	factor := rt.MultipleOfFactor(*multipleOf)
	if factor == "" {
		return ""
	}

	return strconv.Quote(factor)
}

// NumberText returns a value of the spec as a JSON number: see [numberText].
func (rt resolvedType) NumberText(value any) string {
	f, isNumber := enumNumber(value)
	if !isNumber {
		return fmt.Sprint(value) // not a number: the generated code panics or keeps the zero value
	}

	return numberText(f)
}

// numberText writes the shortest decimal that parses back to value. An integer has no exponent.
func numberText(value float64) string {
	const bits = 64
	if value == math.Trunc(value) {
		return strconv.FormatFloat(value+0, 'f', -1, bits) // + 0 removes the sign of -0
	}

	return strconv.FormatFloat(value, 'g', -1, bits)
}

// guardNumberFormat removes (with a warning) the validations that generated code can't check on a number format.
func guardNumberFormat(diagnostics *diagnostics, resolved resolvedType, schema interface {
	Validations() spec.SchemaValidations
	SetValidations(validations spec.SchemaValidations)
},
) {
	if !resolved.IsNumberFormat() {
		return
	}

	v := schema.Validations()
	skip := warnSkipValidation(diagnostics, "with format \""+resolved.goFormat.Format+"\"")
	if resolved.goFormat.MultipleOf == strfmt.MultipleOfNone && v.MultipleOf != nil {
		skip("multipleOf", v.MultipleOf)
		v.MultipleOf = nil
	}
	if resolved.goFormat.Ordered == strfmt.OrderedNone {
		multipleOf := v.MultipleOf
		v.MultipleOf = nil // keep it out of the warnings
		v.ClearNumberValidations(skip)
		v.MultipleOf = multipleOf
	}
	schema.SetValidations(v)
}
