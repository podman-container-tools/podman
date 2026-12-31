// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package strfmt

import (
	"database/sql/driver"
	"fmt"
	"math"
	"math/big"
	"strconv"
)

var _ NumberFormat = (*BigFloat)(nil)

// maxFloatExponent is within the range of a [big.Float], which stops near 10^646,000,000.
const maxFloatExponent = 500_000_000

// BigFloat represents a number of any precision, as a JSON number.
//
// It applies to the swagger type "number". Its zero value is 0.
//
// A BigFloat keeps every digit, but not the notation: it writes "1.10" as "1.1", and "1E2" as "100".
// Two equal numbers are equal with the operator ==, and are the same key of a map.
//
// Use [BigFloat.Float] to compute with it.
//
// swagger:strfmt bigfloat.
type BigFloat struct {
	// A big.Float would be slow to write: 20s for 1e-300000, which is only 9 bytes to read.
	text string // see decimal.text, or empty for 0
}

// IsBigFloat returns true if the string is a JSON number of at most 100,000 bytes, between 1e-500000000 and 1e500000000,
// or their opposites, or 0.
func IsBigFloat(str string) bool {
	_, err := ParseBigFloat(str)

	return err == nil
}

// NewBigFloat builds a [BigFloat] from the shortest decimal notation that identifies value at its precision.
//
// It returns an error if value is nil or infinite. It is slow when the exponent of value is below -10,000.
func NewBigFloat(value *big.Float) (BigFloat, error) {
	if value == nil || value.IsInf() {
		return BigFloat{}, fmt.Errorf("%v is not a valid strfmt.BigFloat: %w", value, ErrFormat)
	}

	return ParseBigFloat(value.Text('g', -1))
}

// ParseBigFloat parses a JSON number. See [IsBigFloat] for the limits.
func ParseBigFloat(str string) (BigFloat, error) {
	number, ok := parseDecimal(str)
	if !ok {
		return BigFloat{}, fmt.Errorf("%s is not a valid strfmt.BigFloat: %w", quoteNumber(str), ErrFormat)
	}
	if number.digits == "" {
		return BigFloat{}, nil
	}

	if magnitude := number.magnitude(); magnitude > maxFloatExponent || magnitude < -maxFloatExponent {
		return BigFloat{}, fmt.Errorf("the exponent of %s is out of range for a strfmt.BigFloat: %w", quoteNumber(str), ErrFormat)
	}

	return BigFloat{text: number.text()}, nil
}

// Float returns the value as a [big.Float].
//
// Its precision is large enough to tell apart any two numbers with this many digits, and at least 64 bits.
func (b BigFloat) Float() *big.Float {
	const (
		minPrecision = 64
		guardBits    = 2
	)
	precision := max(minPrecision, uint(math.Ceil(float64(len(b.text))*math.Log2(decimalBase)))+guardBits)
	value, _, err := big.ParseFloat(b.String(), decimalBase, precision, big.ToNearestEven)
	if err != nil {
		return new(big.Float) // not reachable: b holds a valid number
	}

	return value
}

// Cmp returns -1, 0 or 1 when b is less than, equal to or greater than other. The comparison is exact.
func (b BigFloat) Cmp(other BigFloat) int {
	if b.text != "" && other.text != "" {
		if x, ok := parseSmallDecimal(b.text); ok {
			if y, ok := parseSmallDecimal(other.text); ok {
				return x.cmp(y)
			}
		}
	}

	return b.decimal().cmp(other.decimal())
}

// Equal returns true if the two numbers are equal.
func (b BigFloat) Equal(other BigFloat) bool {
	return b == other
}

// IsMultipleOf returns true if b is a multiple of factor. The check is exact.
//
// The sign of factor does not matter. It returns false if factor is 0.
func (b BigFloat) IsMultipleOf(factor BigFloat) bool {
	if factor.text == "" {
		return false
	}
	if b.text == "" {
		return true
	}

	if x, ok := parseSmallDecimal(b.text); ok {
		if y, ok := parseSmallDecimal(factor.text); ok {
			return x.isMultipleOf(y)
		}
	}

	return b.decimal().isMultipleOf(factor.decimal())
}

// String returns the number in decimal notation, with an exponent if it saves more than 20 zeros.
func (b BigFloat) String() string {
	if b.text == "" {
		return "0"
	}

	return b.text
}

// Scan reads a value from a database driver: a number, or its decimal notation. NULL is 0.
func (b *BigFloat) Scan(raw any) error {
	switch v := raw.(type) {
	case nil:
		*b = BigFloat{}

		return nil
	case int64:
		return b.UnmarshalText(strconv.AppendInt(nil, v, decimalBase))
	case float64:
		const bits = 64

		return b.UnmarshalText(strconv.AppendFloat(nil, v, 'g', -1, bits))
	case string:
		return b.UnmarshalText([]byte(v))
	case []byte:
		return b.UnmarshalText(v)
	default:
		return fmt.Errorf("cannot sql.Scan() strfmt.BigFloat from: %#v: %w", v, ErrFormat)
	}
}

// MarshalText returns the number in decimal notation.
func (b BigFloat) MarshalText() ([]byte, error) {
	return []byte(b.String()), nil
}

// UnmarshalText sets the [BigFloat] from its decimal notation.
func (b *BigFloat) UnmarshalText(data []byte) error {
	parsed, err := ParseBigFloat(string(data))
	if err != nil {
		return err
	}
	*b = parsed

	return nil
}

// MarshalJSON returns the [BigFloat] as a JSON number, without quotes.
func (b BigFloat) MarshalJSON() ([]byte, error) {
	return b.MarshalText()
}

// UnmarshalJSON sets the [BigFloat] from a JSON number. It rejects a quoted number.
func (b *BigFloat) UnmarshalJSON(data []byte) error {
	if string(data) == jsonNull {
		return nil
	}

	return b.UnmarshalText(data)
}

// Value converts a [BigFloat] to a database driver value: a string in decimal notation.
func (b BigFloat) Value() (driver.Value, error) {
	return driver.Value(b.String()), nil
}

// DeepCopyInto copies the receiver and writes its value into out.
func (b *BigFloat) DeepCopyInto(out *BigFloat) {
	*out = *b
}

// DeepCopy copies the receiver into a new [BigFloat].
func (b *BigFloat) DeepCopy() *BigFloat {
	if b == nil {
		return nil
	}

	return new(*b)
}

// GobEncode implements the gob.GobEncoder interface.
func (b BigFloat) GobEncode() ([]byte, error) {
	return b.MarshalText()
}

// GobDecode implements the gob.GobDecoder interface.
func (b *BigFloat) GobDecode(data []byte) error {
	return b.UnmarshalText(data)
}

// MarshalBinary implements the encoding.[encoding.BinaryMarshaler] interface.
func (b BigFloat) MarshalBinary() ([]byte, error) {
	return b.MarshalText()
}

// UnmarshalBinary implements the encoding.[encoding.BinaryUnmarshaler] interface.
func (b *BigFloat) UnmarshalBinary(data []byte) error {
	return b.UnmarshalText(data)
}

func (b BigFloat) decimal() decimal {
	if b.text == "" {
		return decimal{}
	}
	d, _ := splitDecimal(b.text) // b holds a valid number

	return d
}
