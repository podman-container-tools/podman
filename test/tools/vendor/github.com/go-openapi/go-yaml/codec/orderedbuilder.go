// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package codec

import (
	"fmt"

	"github.com/go-openapi/go-yaml/codec/internal/codecutils"
	yamlerrors "github.com/go-openapi/go-yaml/errors"
	"github.com/go-openapi/go-yaml/token"
)

// orderedBuilder builds a [MapSlice] one entry at a time.
//
// It indexes the keys of a large mapping, where [MapSlice.Set] scans the entries at every call.
type orderedBuilder struct {
	items []MapItem
	index codecutils.KeyIndex
	// floats records the name of each float64 an own key decoded to, and floatErr the first collision. See
	// codecutils.FloatNames.
	floats   codecutils.FloatNames
	floatErr error
}

// value returns the mapping built so far.
func (b *orderedBuilder) value() MapSlice { return MapSlice{items: b.items} }

// find returns the position of key, or -1.
func (b *orderedBuilder) find(key any) int {
	return b.index.Find(len(b.items), func(i int) any { return b.items[i].Key }, key)
}

// holds reports whether the mapping has an entry under key.
func (b *orderedBuilder) holds(key any) bool { return b.find(key) >= 0 }

// set stores value under key, as [MapSlice.Set] does.
func (b *orderedBuilder) set(key, value any) error {
	if !codecutils.HashableKey(key) {
		return codecutils.UnusableKey(key)
	}
	if i := b.find(key); i >= 0 {
		b.items[i].Value = value

		return nil
	}
	b.items = append(b.items, MapItem{Key: key, Value: value})

	return nil
}

// refuseFloatCollision returns an error when an "!!omap" entry's key is a float64 the map holds already.
//
// The parse has refused a key written twice under one name before the entries are read, so a float64 found here
// came from another name: "1.0" and "1.00000000000000000001". Under AllowDuplicateMapKey the last value wins.
func (b *orderedBuilder) refuseFloatCollision(key any, allowRepeats bool, at *token.Token) error {
	if _, isFloat := key.(float64); !isFloat || allowRepeats || !b.holds(key) {
		return nil
	}

	return yamlerrors.NewDuplicateKey(fmt.Sprintf(`duplicate key "%v"`, key), at)
}
