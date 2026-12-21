// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package codecutils

import (
	"fmt"

	"github.com/go-openapi/go-yaml/token"
)

// FloatNames records, for each float64 the keys of one mapping decode to, the name of the key.
//
// YAML names a float key by its digits, and a float64 holds about 17 of them. So "1.0" and
// "1.00000000000000000001" are two keys to the parse, which records no repeat, and one key of a Go map.
// So are "1e2000" and ".inf". A reader that keys an any by value asks [FloatNames.Collision] before it writes an
// entry, so the second value does not replace the first without an error. It asks for an entry a "<<" brings in
// too: a merged key that rounds to the float64 of another key under another name is not the same key.
type FloatNames map[float64]string

// Collision records name for key when key is a float64, and returns the name of an earlier key of the mapping
// that decoded to the same float64 under another name. A key written again under one name does not collide: the
// parse records that repeat, and the reader refuses it from the AST. A merged key under the name of an own key
// does not collide either: the own key overrides it.
func (n *FloatNames) Collision(key any, name string) (string, bool) {
	f, isFloat := key.(float64)
	if !isFloat {
		return "", false
	}
	if *n == nil {
		*n = make(FloatNames)
	}
	held, found := (*n)[f]
	if !found {
		(*n)[f] = name

		return "", false
	}

	return held, held != name
}

// NameOf returns the name recorded for f, or the name f gives itself when none is recorded.
func (n FloatNames) NameOf(f float64) string {
	if name, found := n[f]; found {
		return name
	}

	return token.KeyNameOfFloat(f, 64)
}

// HoldsMoreDigits reports whether a recorded name has digits that its float64 does not keep. Only such a mapping
// needs its names kept for a later "<<": for any other, NameOf gives the name from the float64.
func (n FloatNames) HoldsMoreDigits() bool {
	for f, name := range n {
		if name != token.KeyNameOfFloat(f, 64) {
			return true
		}
	}

	return false
}

// FloatCollision returns the message for two keys that decode to one float64. It names them in sorted order, so
// that the walk, which may meet the merged key first, and the tree, which meets the own key first, agree.
func FloatCollision(one, other string) string {
	if other < one {
		one, other = other, one
	}

	return fmt.Sprintf("keys %q and %q decode to one float64", one, other)
}
