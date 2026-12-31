// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package validate

import (
	"slices"
	"strings"

	"github.com/go-openapi/spec"
)

const swaggerFormat = "format"

// nativeNumberFormats lists the number formats that need no registry: they map to a builtin Go type.
var nativeNumberFormats = []string{ //nolint:gochecknoglobals // private constant list
	"int", "int8", "int16", integerFormatInt32, integerFormatInt64,
	"uint", "uint8", "uint16", integerFormatUInt32, integerFormatUInt64,
	numberFormatFloat, numberFormatDouble, numberFormatFloat32, numberFormatFloat64,
}

// validateUnknownFormats emits a warning (never an error) for a format that does not apply to the declared type.
//
// The format is either unknown to the registry, or registered for another type, e.g. "duration" with an "integer".
// Swagger 2.0 accepts any format, so the spec remains valid, but no value is checked against this format.
//
// It checks parameters, headers, their items and schemas, as indexed by [analysis.Spec.AllFormats].
func (s *SpecValidator) validateUnknownFormats() *Result {
	res := validatorPools.results.Borrow()
	if s.KnownFormats == nil {
		return res
	}

	formats := s.analyzer.AllFormats()
	for _, pointer := range sortedKeys(formats) {
		typed := formats[pointer]
		if s.isKnownFormat(typed.Type, typed.Format) {
			continue
		}

		at := localRefPath(pointer)
		res.addWarningsAt(at.child(swaggerFormat), unknownFormatMsg(typed.Format, at.dotted(), strings.Join(typed.Type, ",")))
	}

	return res
}

func (s *SpecValidator) isKnownFormat(types spec.StringOrArray, format string) bool {
	if len(types) == 0 || types.Contains(stringType) {
		if knowsStringFormat(s.KnownFormats, format) {
			return true
		}
	}

	if len(types) == 0 || types.Contains(integerType) || types.Contains(numberType) {
		return slices.Contains(nativeNumberFormats, format) || knowsNumberFormat(s.KnownFormats, types, format)
	}

	return false
}
