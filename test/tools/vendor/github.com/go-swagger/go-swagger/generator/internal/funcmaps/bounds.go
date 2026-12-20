// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package funcmaps

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// The ranges of the integer validators as float64: math.MaxInt64 and math.MaxUint64 round up to these powers of 2.
const (
	twoPow63 = 0x1p63
	twoPow64 = 0x1p64
)

// largestPlainInteger caps the integers formatNumber prints in full; %v switches to an exponent at the same point.
const largestPlainInteger = 1e21

// formatNumber prints a numeric validation (minimum, maximum, multipleOf) for a doc comment.
//
// %v prints the shortest form that parses back to the float64: 1000000 prints as 1e+06, and
// -9223372036854775808 as -9.223372036854776e+18. formatNumber prints an integer in full, from its exact
// float64 value, and a fraction in decimal form. It keeps the exponent for integers of 1e21 and above.
func formatNumber(n *float64) string {
	if n == nil {
		return ""
	}

	v := *n
	switch {
	case v == 0:
		return "0" // not -0
	case math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) >= largestPlainInteger:
		return strconv.FormatFloat(v, 'g', -1, 64)
	case math.Trunc(v) == v:
		return new(big.Float).SetFloat64(v).Text('f', 0)
	default:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
}

// integerRange returns the range [lo, hi) of the integer validator used for goType:
// validate.MinimumInt and MaximumInt take an int64, MinimumUint and MaximumUint a uint64.
//
// ok is false when goType is not an integer type.
func integerRange(goType string) (lo, hi float64, ok bool) {
	switch {
	case strings.HasPrefix(goType, "int"):
		return -twoPow63, twoPow63, true
	case strings.HasPrefix(goType, "uint"):
		return 0, twoPow64, true
	default:
		return 0, 0, false
	}
}

// integerBound returns bound as an integer literal for the integer validator of goType.
//
// It returns "" when bound is not an integer, or falls outside the range of the validator:
// the template then uses the float64 validator.
func integerBound(bound *float64, goType string) string {
	lo, hi, ok := integerRange(goType)
	if !ok || bound == nil {
		return ""
	}

	v := *bound
	if math.Trunc(v) != v || v < lo || v >= hi {
		return ""
	}

	// strconv.FormatFloat prints the shortest decimal that parses back to v, padded with zeros:
	// -2^63 would print as -9223372036854776000, which overflows int64. The conversion is exact.
	if lo < 0 {
		return strconv.FormatInt(int64(v), 10)
	}

	return strconv.FormatUint(uint64(v), 10)
}

// NumericLiteral is the Go literal validation templates print for bound.
//
// integerBoundPath selects the integer validator literal (integerBound) when the
// template takes that path. Otherwise the literal matches text/template's default
// formatting of the float64.
func NumericLiteral(bound *float64, goType string, integerBoundPath bool) string {
	if bound == nil {
		return ""
	}
	if integerBoundPath {
		if literal := integerBound(bound, goType); literal != "" && (strings.HasPrefix(goType, "int") || strings.HasPrefix(goType, "uint")) {
			return literal
		}
	}

	return fmt.Sprintf("%v", *bound)
}

// aboveIntegerRange returns true when no value of goType can exceed maximum, so the check is always met.
func aboveIntegerRange(maximum *float64, goType string) bool {
	_, hi, ok := integerRange(goType)

	return ok && maximum != nil && *maximum >= hi
}

// belowIntegerRange returns true when no value of goType can be lower than minimum, so the check is always met.
func belowIntegerRange(minimum *float64, goType string) bool {
	lo, _, ok := integerRange(goType)

	return ok && minimum != nil && *minimum < lo
}
