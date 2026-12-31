// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package strfmt

import (
	"cmp"
	"fmt"
	"math/big"
	"math/bits"
	"strconv"
	"strings"
)

// maxNumberLength is the longest number that [ParseBigInt] and [ParseBigFloat] accept, in bytes.
//
// It takes [math/big.Int] about 40ms to read 100,000 digits, and more than a second to read a million.
const maxNumberLength = 100_000

// decimal is a parsed JSON number: digits * 10^exponent.
type decimal struct {
	negative bool
	digits   string // no leading nor trailing 0. Empty for the number 0.
	exponent int
}

// parseDecimal parses a JSON number of at most maxNumberLength bytes. It returns false for any other text.
//
// Two numbers with the same value give the same decimal, whatever their notation.
func parseDecimal(str string) (decimal, bool) {
	if len(str) > maxNumberLength || !isJSONNumber(str) {
		return decimal{}, false
	}

	return splitDecimal(str)
}

// splitDecimal is [parseDecimal] for a text known to be a JSON number.
func splitDecimal(str string) (decimal, bool) {
	unsigned, negative := strings.CutPrefix(str, "-")
	mantissa, exponentText, hasExponent := strings.Cut(strings.ToLower(unsigned), "e")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	significant := strings.TrimLeft(whole+fraction, "0")
	if significant == "" {
		return decimal{}, true // whatever the exponent
	}

	exponent := 0
	if hasExponent {
		const bits = 32
		parsed, err := strconv.ParseInt(exponentText, decimalBase, bits)
		if err != nil {
			return decimal{}, false
		}
		exponent = int(parsed)
	}

	digits := strings.TrimRight(significant, "0")

	return decimal{
		negative: negative,
		digits:   digits,
		exponent: exponent - len(fraction) + len(significant) - len(digits),
	}, true
}

// magnitude returns n such that 10^(n-1) <= |d| < 10^n.
func (d decimal) magnitude() int {
	return len(d.digits) + d.exponent
}

// cmp compares two numbers exactly.
func (d decimal) cmp(other decimal) int {
	if c := cmp.Compare(d.signum(), other.signum()); c != 0 || d.digits == "" {
		return c
	}

	c := cmp.Compare(d.magnitude(), other.magnitude())
	if c == 0 {
		c = strings.Compare(d.digits, other.digits) // same magnitude: the first digits have the same weight
	}

	return c * d.signum()
}

func (d decimal) signum() int {
	switch {
	case d.digits == "":
		return 0
	case d.negative:
		return -1
	default:
		return 1
	}
}

// isInteger returns true for an integer of at most maxNumberLength digits.
func (d decimal) isInteger() bool {
	return d.exponent >= 0 && d.exponent <= maxNumberLength-len(d.digits)
}

// text writes a JSON number, always the same for the same value.
//
// It writes an exponent only to avoid more than 20 zeros, so that the text of 1e-300000 stays short.
func (d decimal) text() string {
	const maxZeros = 20
	if d.digits == "" {
		return "0"
	}
	if d.exponent <= maxZeros && -d.exponent-len(d.digits) <= maxZeros {
		return d.plain()
	}

	mantissa := d.digits[:1]
	if len(d.digits) > 1 {
		mantissa += "." + d.digits[1:]
	}

	return fmt.Sprintf("%s%se%+d", d.sign(), mantissa, d.exponent+len(d.digits)-1)
}

// plain writes the number without an exponent.
func (d decimal) plain() string {
	if d.exponent >= 0 {
		return d.sign() + d.digits + strings.Repeat("0", d.exponent)
	}

	if point := len(d.digits) + d.exponent; point > 0 {
		return d.sign() + d.digits[:point] + "." + d.digits[point:]
	}

	return d.sign() + "0." + strings.Repeat("0", -d.exponent-len(d.digits)) + d.digits
}

func (d decimal) sign() string {
	if d.negative {
		return "-"
	}

	return ""
}

// isMultipleOf returns true if d is a multiple of factor. Neither may be 0.
//
// d is x*10^n and factor is y*10^m, and neither x nor y ends with a 0:
//   - if n < m, x would be a multiple of 10: the result is false;
//   - if n >= m, x*10^(n-m) must be a multiple of y. A modular power avoids to compute 10^(n-m), which may be huge.
func (d decimal) isMultipleOf(factor decimal) bool {
	if d.exponent < factor.exponent {
		return false
	}

	x, _ := new(big.Int).SetString(d.digits, decimalBase)
	y, _ := new(big.Int).SetString(factor.digits, decimalBase)
	power := new(big.Int).Exp(big.NewInt(decimalBase), big.NewInt(int64(d.exponent)-int64(factor.exponent)), y)
	x.Rem(x, y)

	return x.Mul(x, power).Rem(x, y).Sign() == 0
}

// smallDecimal is a decimal whose digits fit in 64 bits.
type smallDecimal struct {
	negative bool
	digits   uint64 // does not end with a 0
	exponent int
}

// parseSmallDecimal parses a text written by [decimal.text], other than "0". It does not allocate.
//
// It returns false for a number of more than 19 digits, counting the zeros.
func parseSmallDecimal(text string) (smallDecimal, bool) {
	const maxDigits = 19 // 10^19 < 2^64

	var (
		d        smallDecimal
		count    int
		fraction bool
	)
	for i := range len(text) {
		switch c := text[i]; c {
		case '-':
			d.negative = true
		case '.':
			fraction = true
		case 'e':
			exponent, err := strconv.Atoi(text[i+1:])
			if err != nil {
				return smallDecimal{}, false
			}
			d.exponent += exponent

			return d.trim(), true
		default:
			if d.digits != 0 || c != '0' {
				count++
			}
			if count > maxDigits {
				return smallDecimal{}, false
			}
			d.digits = d.digits*decimalBase + uint64(c-'0')
			if fraction {
				d.exponent--
			}
		}
	}

	return d.trim(), true
}

func (d smallDecimal) trim() smallDecimal {
	for d.digits != 0 && d.digits%decimalBase == 0 {
		d.digits /= decimalBase
		d.exponent++
	}

	return d
}

// cmp is [decimal.cmp] for small numbers. Neither may be 0.
func (d smallDecimal) cmp(other smallDecimal) int {
	if d.negative != other.negative {
		if d.negative {
			return -1
		}

		return 1
	}

	lengthD, lengthOther := digitCount(d.digits), digitCount(other.digits)
	c := cmp.Compare(lengthD+d.exponent, lengthOther+other.exponent)
	if c == 0 { // same magnitude: compare the digits, with the same length
		x, y := d.digits, other.digits
		for ; lengthD < lengthOther; lengthD++ {
			x *= decimalBase
		}
		for ; lengthOther < lengthD; lengthOther++ {
			y *= decimalBase
		}
		c = cmp.Compare(x, y)
	}
	if d.negative {
		return -c
	}

	return c
}

func digitCount(digits uint64) int {
	count := 0
	for ; digits > 0; digits /= decimalBase {
		count++
	}

	return count
}

// isMultipleOf is [decimal.isMultipleOf] for small numbers.
func (d smallDecimal) isMultipleOf(factor smallDecimal) bool {
	if d.exponent < factor.exponent {
		return false
	}

	modulus := factor.digits
	mulMod := func(a, b uint64) uint64 {
		hi, lo := bits.Mul64(a, b)

		return bits.Rem64(hi, lo, modulus)
	}

	remainder := d.digits % modulus
	power := decimalBase % modulus
	for n := d.exponent - factor.exponent; n > 0 && remainder != 0; n >>= 1 {
		if n&1 == 1 {
			remainder = mulMod(remainder, power)
		}
		power = mulMod(power, power)
	}

	return remainder == 0
}

// quoteNumber shortens a number to display it in an error message.
func quoteNumber(str string) string {
	const maxDisplayed = 50
	if len(str) <= maxDisplayed {
		return strconv.Quote(str)
	}

	return fmt.Sprintf("%q... (%d bytes)", str[:maxDisplayed], len(str))
}
