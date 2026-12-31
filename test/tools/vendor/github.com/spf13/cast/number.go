// Copyright © 2014 Steve Francia <spf@spf13.com>.
//
// Use of this source code is governed by an MIT-style
// license that can be found in the LICENSE file.

package cast

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

var errNegativeNotAllowed = errors.New("unable to cast negative value")

type float64EProvider interface {
	Float64() (float64, error)
}

type float64Provider interface {
	Float64() float64
}

// Number is a type parameter constraint for functions accepting number types.
//
// It represents the supported number types this package can cast to.
type Number interface {
	Integer | float32 | float64
}

// Integer represents the signed and unsigned integer types this package can cast to.
type Integer interface {
	int | int8 | int16 | int32 | int64 | uint | uint8 | uint16 | uint32 | uint64
}

// ToNumberE casts any value to a [Number] type.
// Integer strings use base 0 (prefix detection). Use [ToBaseE] to specify a base.
func ToNumberE[T Number](i any) (T, error) {
	return toNumberE[T](i, 0)
}

// ToNumber casts any value to a [Number] type.
func ToNumber[T Number](i any) T {
	v, _ := ToNumberE[T](i)

	return v
}

// ToBaseE casts i to an [Integer], parsing strings in the given base.
// Base 0 detects prefixes as in [strconv.ParseInt]: 0b for binary, 0o or a
// leading zero for octal, and 0x for hexadecimal. Otherwise it uses decimal.
// Bases 2 through 36 parse the digits directly, without prefix detection.
// Use base 10 for zero-padded decimal strings such as "08" or "010".
//
// Bases 0 and 10 truncate decimal fractions as [ToNumberE] does. Other bases
// require integer digits. The base is only checked when parsing a non-empty
// string. Other inputs, including [json.Number], behave as they do in [ToNumberE].
func ToBaseE[T Integer](i any, base int) (T, error) {
	return toNumberE[T](i, base)
}

// ToBase is like [ToBaseE] but returns zero on error.
func ToBase[T Integer](i any, base int) T {
	v, _ := ToBaseE[T](i, base)

	return v
}

func isUnsigned[T Number]() bool {
	var t T
	switch any(t).(type) {
	case uint, uint8, uint16, uint32, uint64:
		return true
	default:
		return false
	}
}

// toNumber returns false if the input needs further conversion.
func toNumber[T Number](i any) (T, bool) {
	switch s := i.(type) {
	case T:
		return s, true
	case int:
		return T(s), true
	case int8:
		return T(s), true
	case int16:
		return T(s), true
	case int32:
		return T(s), true
	case int64:
		return T(s), true
	case uint:
		return T(s), true
	case uint8:
		return T(s), true
	case uint16:
		return T(s), true
	case uint32:
		return T(s), true
	case uint64:
		return T(s), true
	case float32:
		return T(s), true
	case float64:
		return T(s), true
	case bool:
		if s {
			return 1, true
		}

		return 0, true
	case nil:
		return 0, true
	case time.Weekday:
		return T(s), true
	case time.Month:
		return T(s), true
	}

	return 0, false
}

func toNumberE[T Number](i any, base int) (T, error) {
	i, _ = indirect(i)

	if isUnsigned[T]() {
		v, valid, ok := toUnsignedNumber[T](i)
		if !valid {
			return 0, errNegativeNotAllowed
		}

		if ok {
			return v, nil
		}
	} else if v, ok := toNumber[T](i); ok {
		return v, nil
	}

	var n T
	var text string
	switch s := i.(type) {
	case string:
		text = s
	case json.Number:
		// A JSON number is already numeric, even when decoded with UseNumber.
		text = string(s)
		base = 0
	case float64EProvider:
		if _, ok := any(n).(float64); !ok {
			return 0, fmt.Errorf(errorMsg, i, i, n)
		}

		v, err := s.Float64()
		if err != nil {
			return 0, fmt.Errorf(errorMsg, i, i, n)
		}

		return T(v), nil
	case float64Provider:
		if _, ok := any(n).(float64); !ok {
			return 0, fmt.Errorf(errorMsg, i, i, n)
		}

		return T(s.Float64()), nil
	default:
		if i, ok := resolveAlias(i); ok {
			return toNumberE[T](i, base)
		}

		return 0, fmt.Errorf(errorMsg, i, i, n)
	}

	if text == "" {
		return 0, nil
	}

	v, err := parseNumber[T](text, base)
	if err != nil {
		return 0, fmt.Errorf(errorMsgWith, i, i, n, err)
	}

	return v, nil
}

func toUnsignedNumber[T Number](i any) (T, bool, bool) {
	switch s := i.(type) {
	case T:
		return s, true, true
	case int:
		if s < 0 {
			return 0, false, false
		}

		return T(s), true, true
	case int8:
		if s < 0 {
			return 0, false, false
		}

		return T(s), true, true
	case int16:
		if s < 0 {
			return 0, false, false
		}

		return T(s), true, true
	case int32:
		if s < 0 {
			return 0, false, false
		}

		return T(s), true, true
	case int64:
		if s < 0 {
			return 0, false, false
		}

		return T(s), true, true
	case uint:
		return T(s), true, true
	case uint8:
		return T(s), true, true
	case uint16:
		return T(s), true, true
	case uint32:
		return T(s), true, true
	case uint64:
		return T(s), true, true
	case float32:
		if s < 0 {
			return 0, false, false
		}

		return T(s), true, true
	case float64:
		if s < 0 {
			return 0, false, false
		}

		return T(s), true, true
	case bool:
		if s {
			return 1, true, true
		}

		return 0, true, true
	case nil:
		return 0, true, true
	case time.Weekday:
		if s < 0 {
			return 0, false, false
		}

		return T(s), true, true
	case time.Month:
		if s < 0 {
			return 0, false, false
		}

		return T(s), true, true
	}

	return 0, true, false
}

func parseNumber[T Number](s string, base int) (T, error) {
	var t T
	bitSize := int(unsafe.Sizeof(t)) * 8

	switch any(t).(type) {
	case float32, float64:
		v, err := strconv.ParseFloat(s, bitSize)

		return T(v), err
	}

	if base == 0 || base == 10 {
		s = trimDecimal(s)
	}

	if isUnsigned[T]() {
		v, err := strconv.ParseUint(strings.TrimLeft(s, "+"), base, bitSize)

		return T(v), err
	}

	v, err := strconv.ParseInt(s, base, bitSize)

	return T(v), err
}

// ToFloat64E casts an interface to a float64 type.
func ToFloat64E(i any) (float64, error) {
	return ToNumberE[float64](i)
}

// ToFloat32E casts an interface to a float32 type.
func ToFloat32E(i any) (float32, error) {
	return ToNumberE[float32](i)
}

// ToInt64E casts an interface to an int64 type.
func ToInt64E(i any) (int64, error) {
	return ToNumberE[int64](i)
}

// ToInt32E casts an interface to an int32 type.
func ToInt32E(i any) (int32, error) {
	return ToNumberE[int32](i)
}

// ToInt16E casts an interface to an int16 type.
func ToInt16E(i any) (int16, error) {
	return ToNumberE[int16](i)
}

// ToInt8E casts an interface to an int8 type.
func ToInt8E(i any) (int8, error) {
	return ToNumberE[int8](i)
}

// ToIntE casts an interface to an int type.
// A leading zero selects octal. Use [ToBaseE] with base 10 for padded decimal strings.
func ToIntE(i any) (int, error) {
	return ToNumberE[int](i)
}

// ToUintE casts an interface to a uint type.
// A leading zero selects octal. Use [ToBaseE] with base 10 for padded decimal strings.
func ToUintE(i any) (uint, error) {
	return ToNumberE[uint](i)
}

// ToUint64E casts an interface to a uint64 type.
func ToUint64E(i any) (uint64, error) {
	return ToNumberE[uint64](i)
}

// ToUint32E casts an interface to a uint32 type.
func ToUint32E(i any) (uint32, error) {
	return ToNumberE[uint32](i)
}

// ToUint16E casts an interface to a uint16 type.
func ToUint16E(i any) (uint16, error) {
	return ToNumberE[uint16](i)
}

// ToUint8E casts an interface to a uint8 type.
func ToUint8E(i any) (uint8, error) {
	return ToNumberE[uint8](i)
}

func trimZeroDecimal(s string) string {
	var foundZero bool
	for i := len(s); i > 0; i-- {
		switch s[i-1] {
		case '.':
			if foundZero {
				return s[:i-1]
			}
		case '0':
			foundZero = true
		default:
			return s
		}
	}
	return s
}

var stringNumberRe = regexp.MustCompile(`^([-+]?\d*)(\.\d*)?$`)

// see [BenchmarkDecimal] for details about the implementation
func trimDecimal(s string) string {
	if !strings.Contains(s, ".") {
		return s
	}

	matches := stringNumberRe.FindStringSubmatch(s)
	if matches != nil {
		// matches[1] is the captured integer part with sign
		s = matches[1]

		// handle special cases
		switch s {
		case "-", "+":
			s += "0"
		case "":
			s = "0"
		}

		return s
	}

	return s
}
