// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package conv

import (
	"errors"
	"math/big"
	"strconv"
	"strings"
)

const decimalBase = 10

// ConvertToNumber turns the decimal representation of a number into the go type that can hold it.
//
// An integer is made of digits only, with an optional sign. It converts exactly, to the first type that fits:
//
//   - uint64 for zero and positive integers
//   - int64 for negative integers
//   - *[big.Int] for integers beyond the limits of these types
//
// A number with a decimal point or an exponent, such as 1.0 or 1e3, converts to:
//
//   - float64, rounded to the nearest value
//   - *[big.Float] when a float64 overflows, or when it would round a non-zero number to zero.
//     Its precision is large enough to keep all the digits.
//
// ConvertToNumber never returns a smaller type, such as uint8 or float32.
//
// The error is a *[strconv.NumError]. It wraps [strconv.ErrSyntax] if the input is not a decimal number:
// this includes "NaN", "Inf", hexadecimal numbers, spaces and underscores.
// It wraps [strconv.ErrRange] if the exponent is beyond the limits of a [big.Float], at about 1e646456993.
//
// # Untrusted input
//
// ConvertToNumber does not limit the length of the input nor the exponent. The caller must check untrusted input:
//
//   - the time to convert a *[big.Int] or a *[big.Float] grows faster than the number of digits:
//     an integer with 1 million digits takes about 1 second
//   - a short input such as 1e10000000 converts at once to a *[big.Float],
//     but printing the result in decimal takes about 15 seconds, and longer for a larger exponent
//   - converting such a *[big.Float] to a *[big.Int] allocates memory in proportion to the exponent:
//     about 240 MiB for 1e600000000
func ConvertToNumber[T ~string | ~[]byte](decimalRep T) (any, error) {
	str := string(decimalRep)

	isInteger, ok := scanDecimal(str)
	if !ok {
		return nil, numberError(str, strconv.ErrSyntax)
	}

	if isInteger {
		return convertToInteger(str)
	}

	return convertToFloat(str)
}

// scanDecimal checks that str only contains characters allowed in a decimal number.
//
// It leaves the check of their order to [strconv], and rules out the other notations supported by [strconv.ParseFloat].
// The first result is true for an integer: digits with an optional sign.
func scanDecimal(str string) (isInteger, ok bool) {
	isInteger = true
	for _, c := range []byte(str) {
		switch {
		case '0' <= c && c <= '9', c == '+', c == '-':
		case c == '.', c == 'e', c == 'E':
			isInteger = false
		default:
			return false, false
		}
	}

	return isInteger, true
}

func convertToInteger(str string) (any, error) {
	i, err := strconv.ParseInt(str, decimalBase, 64)
	if err == nil {
		if i < 0 {
			return i, nil
		}

		return uint64(i), nil
	}

	if !errors.Is(err, strconv.ErrRange) {
		return nil, numberError(str, strconv.ErrSyntax)
	}

	// ParseUint does not accept a sign
	if u, uerr := strconv.ParseUint(strings.TrimPrefix(str, "+"), decimalBase, 64); uerr == nil {
		return u, nil
	}

	b, ok := new(big.Int).SetString(str, decimalBase)
	if !ok {
		return nil, numberError(str, strconv.ErrSyntax)
	}

	return b, nil
}

func convertToFloat(str string) (any, error) {
	f, err := strconv.ParseFloat(str, 64)
	switch {
	case err == nil && (f != 0 || !hasNonZeroMantissa(str)):
		return f, nil
	case err != nil && !errors.Is(err, strconv.ErrRange):
		return nil, numberError(str, strconv.ErrSyntax)
	}

	const (
		bitsPerDigit = 4 // a decimal digit needs 3.33 bits
		minPrecision = 64
	)
	precision := uint(min(max(uint64(len(str))*bitsPerDigit, minPrecision), big.MaxPrec))

	// the syntax is valid at this point: an error means that the exponent is out of range
	b, _, err := big.ParseFloat(str, decimalBase, precision, big.ToNearestEven)
	if err != nil || b.IsInf() || b.Sign() == 0 {
		return nil, numberError(str, strconv.ErrRange)
	}

	return b, nil
}

// hasNonZeroMantissa tells a true zero from a number that [strconv.ParseFloat] rounds to zero without an error.
func hasNonZeroMantissa(str string) bool {
	if i := strings.IndexAny(str, "eE"); i >= 0 {
		str = str[:i]
	}

	return strings.ContainsAny(str, "123456789")
}

func numberError(str string, err error) error {
	return &strconv.NumError{Func: "ConvertToNumber", Num: strings.Clone(str), Err: err}
}
