// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package validate

import (
	"math"
	"slices"
	"strconv"

	"github.com/go-openapi/errors"
)

// Comparable is a number that compares to another one with a Cmp method, e.g. *[math/big.Int].
//
// Cmp returns a negative value, zero or a positive value, like [cmp.Compare].
// String returns the number in decimal notation.
type Comparable[T any] interface {
	Cmp(other T) int
	String() string
}

// MaximumCmp validates if a number is smaller than a given maximum.
//
// The comparison is exact.
// The error message shows the maximum as a float64, which holds 15 to 17 significant digits.
func MaximumCmp[T Comparable[T]](path, in string, data, maximum T, exclusive bool) *errors.Validation {
	if c := data.Cmp(maximum); c > 0 || (exclusive && c == 0) {
		return errors.ExceedsMaximum(path, in, displayedBound(maximum), exclusive, data)
	}

	return nil
}

// MinimumCmp validates if a number is greater than a given minimum.
//
// The comparison is exact.
// The error message shows the minimum as a float64, which holds 15 to 17 significant digits.
func MinimumCmp[T Comparable[T]](path, in string, data, minimum T, exclusive bool) *errors.Validation {
	if c := data.Cmp(minimum); c < 0 || (exclusive && c == 0) {
		return errors.ExceedsMinimum(path, in, displayedBound(minimum), exclusive, data)
	}

	return nil
}

// EnumFunc validates if the data is a member of the enum: compare returns 0 for one of the values.
//
// Use it instead of [Enum] when two equal values may have different representations, e.g. 1.5 and 1.50.
// A method expression such as strfmt.BigFloat.Cmp fits compare.
func EnumFunc[T any](path, in string, data T, enum []T, compare func(a, b T) int) *errors.Validation {
	for _, value := range enum {
		if compare(data, value) == 0 {
			return nil
		}
	}

	values := make([]any, 0, len(enum))
	for _, value := range enum {
		values = append(values, value)
	}

	return errors.EnumFail(path, in, data, values)
}

// UniqueItemsFunc validates that the provided slice has unique elements: two elements are equal when compare returns 0.
//
// Use it instead of [UniqueItems] when two equal values may have different representations.
// The function compare must be a strict weak ordering, as in [slices.SortFunc]. The slice is not modified.
func UniqueItemsFunc[T any](path, in string, data []T, compare func(a, b T) int) *errors.Validation {
	if hasDuplicateFunc(data, compare) {
		return errors.DuplicateItems(path, in)
	}

	return nil
}

// UniquePointerItemsFunc is [UniqueItemsFunc] for a slice of pointers. Two nil pointers are equal.
func UniquePointerItemsFunc[T any](path, in string, data []*T, compare func(a, b T) int) *errors.Validation {
	values := make([]T, 0, len(data))
	for _, item := range data {
		if item != nil {
			values = append(values, *item)
		}
	}
	if len(data)-len(values) > 1 || hasDuplicateFunc(values, compare) {
		return errors.DuplicateItems(path, in)
	}

	return nil
}

// hasDuplicateFunc sorts a copy of data, so it needs n*log(n) comparisons for n items.
func hasDuplicateFunc[T any](data []T, compare func(a, b T) int) bool {
	const smallSlice = 8
	if len(data) <= smallSlice {
		for i := range data {
			for j := range i {
				if compare(data[i], data[j]) == 0 {
					return true
				}
			}
		}

		return false
	}

	sorted := slices.Clone(data)
	slices.SortFunc(sorted, compare)
	for i := 1; i < len(sorted); i++ {
		if compare(sorted[i-1], sorted[i]) == 0 {
			return true
		}
	}

	return false
}

// Divisible is a number that checks if it is a multiple of another one, e.g. [github.com/go-openapi/strfmt.BigInt].
//
// IsMultipleOf returns false when the factor is 0.
type Divisible[T any] interface {
	IsMultipleOf(factor T) bool
}

// IsMultipleOf validates if a number is a multiple of the factor, which must be positive.
//
// Unlike [MultipleOf], it does not convert the number to a float64.
func IsMultipleOf[T Divisible[T]](path, in string, data, factor T) *errors.Validation {
	if !data.IsMultipleOf(factor) {
		return errors.NotMultipleOf(path, in, factor, data)
	}

	return nil
}

// displayedBound returns NaN if the text of the bound is not a number.
func displayedBound(bound interface{ String() string }) float64 {
	const bits = 64
	value, err := strconv.ParseFloat(bound.String(), bits)
	if err != nil {
		return math.NaN()
	}

	return value
}
