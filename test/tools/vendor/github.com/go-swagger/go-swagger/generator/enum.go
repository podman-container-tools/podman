// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/go-openapi/spec"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
)

// checkEnum returns an error if a value of the enum of schema cannot be decoded into the Go type of schema.
//
// Generated models decode their enum with json.Unmarshal in an init function, and panic on failure:
// a package with such an enum crashes every program that imports it.
//
// The check covers the JSON type of each value, integral values for integers, and the range of the
// Go type picked by the format, such as int8 or float. A null value is accepted: it decodes to the
// zero value. Schemas with several types, no type, or an x-go-type are not checked.
func checkEnum(schema *spec.Schema) error {
	if len(schema.Enum) == 0 || len(schema.Type) != 1 {
		return nil
	}

	if _, isExternal := schema.Extensions[extensions.GoType]; isExternal {
		return nil
	}

	tpe := schema.Type[0]
	for i, value := range schema.Enum {
		if value == nil {
			continue
		}

		if err := checkEnumValue(tpe, schema.Format, value); err != nil {
			return fmt.Errorf("enum value %s at index %d: %w", enumValueString(value), i, err)
		}
	}

	return nil
}

func checkEnumValue(tpe, format string, value any) error {
	mismatch := fmt.Errorf("does not match type %q", tpe)

	switch tpe {
	case str:
		if _, ok := value.(string); !ok {
			return mismatch
		}
	case boolean:
		if _, ok := value.(bool); !ok {
			return mismatch
		}
	case array:
		if _, ok := value.([]any); !ok {
			return mismatch
		}
	case object:
		if _, ok := value.(map[string]any); !ok {
			return mismatch
		}
	case integer:
		f, ok := enumNumber(value)
		if !ok {
			return mismatch
		}
		if f != math.Trunc(f) {
			return errors.New("is not an integer")
		}
		if lo, hi, bounded := integerRange(format); bounded && (f < lo || f > hi) {
			return fmt.Errorf("overflows format %q", format)
		}
	case number:
		f, ok := enumNumber(value)
		if !ok {
			return mismatch
		}
		if format == "float" && math.Abs(f) > math.MaxFloat32 {
			return fmt.Errorf("overflows format %q", format)
		}
	}

	return nil
}

func enumNumber(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()

		return f, err == nil
	default:
		return 0, false
	}
}

// integerRange returns the bounds of the Go integer type picked by format.
//
// Without a format, or with int64 or uint64, an integer is not bounded here: values beyond 64 bits
// arrive as float64 and cannot be told apart.
func integerRange(format string) (lo, hi float64, bounded bool) {
	switch format {
	case "int8":
		return math.MinInt8, math.MaxInt8, true
	case "int16":
		return math.MinInt16, math.MaxInt16, true
	case "int32":
		return math.MinInt32, math.MaxInt32, true
	case "uint8":
		return 0, math.MaxUint8, true
	case "uint16":
		return 0, math.MaxUint16, true
	case "uint32":
		return 0, math.MaxUint32, true
	case "uint", "uint64":
		return 0, math.MaxFloat64, true
	default:
		return 0, 0, false
	}
}

func enumValueString(value any) string {
	if s, ok := value.(string); ok {
		return strconv.Quote(s)
	}

	b, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}

	return string(b)
}
