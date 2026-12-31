// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package strfmt

import (
	"database/sql/driver"
	"fmt"
	"math/big"
)

var _ NumberFormat = (*BigInt)(nil)

// BigInt represents an integer of any size, as a JSON number.
//
// It applies to the swagger type "integer". Its zero value is 0.
//
// A BigInt is immutable, so it is safe to copy. Use [BigInt.Int] to compute with it.
//
// swagger:strfmt bigint.
type BigInt struct {
	value *big.Int // nil for 0, so that 0 equals BigInt{}. Never modified.
}

// IsBigInt returns true if the string is a JSON number with an integer value of at most 100,000 digits.
//
// Like the type "integer" of JSON schema, it accepts "1e3" and "1.0".
func IsBigInt(str string) bool {
	number, ok := parseDecimal(str)

	return ok && number.isInteger()
}

// NewBigInt builds a [BigInt] from a copy of value. A nil value is 0.
func NewBigInt(value *big.Int) BigInt {
	if value == nil || value.Sign() == 0 {
		return BigInt{}
	}

	return BigInt{value: new(big.Int).Set(value)}
}

// ParseBigInt parses a JSON number with an integer value. See [IsBigInt] for the limits.
func ParseBigInt(str string) (BigInt, error) {
	number, ok := parseDecimal(str)
	if !ok || !number.isInteger() {
		return BigInt{}, fmt.Errorf("%s is not a valid strfmt.BigInt: %w", quoteNumber(str), ErrFormat)
	}
	if number.digits == "" {
		return BigInt{}, nil
	}

	value, ok := new(big.Int).SetString(number.plain(), decimalBase)
	if !ok {
		return BigInt{}, fmt.Errorf("%s is not a valid strfmt.BigInt: %w", quoteNumber(str), ErrFormat)
	}

	return BigInt{value: value}, nil
}

// Int returns a copy of the value as a [big.Int].
func (b BigInt) Int() *big.Int {
	if b.value == nil {
		return new(big.Int)
	}

	return new(big.Int).Set(b.value)
}

// Cmp returns -1, 0 or 1 when b is less than, equal to or greater than other.
func (b BigInt) Cmp(other BigInt) int {
	var zero big.Int
	x, y := b.value, other.value
	if x == nil {
		x = &zero
	}
	if y == nil {
		y = &zero
	}

	return x.Cmp(y)
}

// Equal returns true if the two numbers are equal.
func (b BigInt) Equal(other BigInt) bool {
	return b.Cmp(other) == 0
}

// IsMultipleOf returns true if b is a multiple of factor. The sign of factor does not matter. It returns false if factor is 0.
func (b BigInt) IsMultipleOf(factor BigInt) bool {
	if factor.value == nil {
		return false
	}
	if b.value == nil {
		return true
	}
	if b.value.IsInt64() && factor.value.IsInt64() {
		return b.value.Int64()%factor.value.Int64() == 0
	}

	return new(big.Int).Rem(b.value, factor.value).Sign() == 0
}

// String returns the number in decimal notation.
func (b BigInt) String() string {
	if b.value == nil {
		return "0"
	}

	return b.value.String()
}

// Scan reads a value from a database driver: an integer, or its decimal notation. NULL is 0.
func (b *BigInt) Scan(raw any) error {
	switch v := raw.(type) {
	case nil:
		*b = BigInt{}

		return nil
	case int64:
		*b = NewBigInt(big.NewInt(v))

		return nil
	case string:
		return b.UnmarshalText([]byte(v))
	case []byte:
		return b.UnmarshalText(v)
	default:
		return fmt.Errorf("cannot sql.Scan() strfmt.BigInt from: %#v: %w", v, ErrFormat)
	}
}

// MarshalText returns the number in decimal notation.
func (b BigInt) MarshalText() ([]byte, error) {
	return []byte(b.String()), nil
}

// UnmarshalText sets the [BigInt] from its decimal notation.
func (b *BigInt) UnmarshalText(data []byte) error {
	parsed, err := ParseBigInt(string(data))
	if err != nil {
		return err
	}
	*b = parsed

	return nil
}

// MarshalJSON returns the [BigInt] as a JSON number, without quotes.
func (b BigInt) MarshalJSON() ([]byte, error) {
	return b.MarshalText()
}

// UnmarshalJSON sets the [BigInt] from a JSON number. It rejects a quoted number.
func (b *BigInt) UnmarshalJSON(data []byte) error {
	if string(data) == jsonNull {
		return nil
	}

	return b.UnmarshalText(data)
}

// Value converts a [BigInt] to a database driver value: a string in decimal notation.
func (b BigInt) Value() (driver.Value, error) {
	return driver.Value(b.String()), nil
}

// DeepCopyInto copies the receiver and writes its value into out.
func (b *BigInt) DeepCopyInto(out *BigInt) {
	*out = *b
}

// DeepCopy copies the receiver into a new [BigInt].
func (b *BigInt) DeepCopy() *BigInt {
	if b == nil {
		return nil
	}

	return new(*b)
}

// GobEncode implements the gob.GobEncoder interface.
func (b BigInt) GobEncode() ([]byte, error) {
	return b.MarshalText()
}

// GobDecode implements the gob.GobDecoder interface.
func (b *BigInt) GobDecode(data []byte) error {
	return b.UnmarshalText(data)
}

// MarshalBinary implements the encoding.[encoding.BinaryMarshaler] interface.
func (b BigInt) MarshalBinary() ([]byte, error) {
	return b.MarshalText()
}

// UnmarshalBinary implements the encoding.[encoding.BinaryUnmarshaler] interface.
func (b *BigInt) UnmarshalBinary(data []byte) error {
	return b.UnmarshalText(data)
}
