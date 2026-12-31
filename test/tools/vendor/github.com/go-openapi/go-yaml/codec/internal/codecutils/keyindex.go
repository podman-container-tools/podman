// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package codecutils

import "github.com/go-openapi/go-yaml/token"

// indexFrom is the number of keys from which [KeyIndex] and [NameIndex] look a key up in a Go map.
//
// Below it they scan the keys, which allocates nothing.
const indexFrom = 32

// KeyIndex finds a decoded key among the keys of an ordered mapping, where [SameMapKey] decides that two keys are one.
//
// The caller holds the keys in a slice, and only appends to it. The zero value is ready to use.
type KeyIndex struct {
	at map[keyID]int
	// indexed counts the keys already entered in at.
	indexed int
}

// keyID holds the kind and the name that [KeyIDOf] returns for a key.
type keyID struct {
	kind token.KeyKind
	name string
}

// Find returns the position of key among the n keys that keyAt returns, or -1.
//
// It scans the keys for a key that [KeyIDOf] has no name for, whatever n is.
func (x *KeyIndex) Find(n int, keyAt func(int) any, key any) int {
	if n >= indexFrom {
		if kind, name, named := KeyIDOf(key); named {
			x.grow(n, keyAt)
			if i, held := x.at[keyID{kind, name}]; held {
				return i
			}

			// A key with a name never equals one without, so the keys missing from the index cannot match.
			return -1
		}
	}
	for i := range n {
		if SameMapKey(keyAt(i), key) {
			return i
		}
	}

	return -1
}

// grow enters the keys appended since the last call.
func (x *KeyIndex) grow(n int, keyAt func(int) any) {
	if x.at == nil {
		x.at = make(map[keyID]int, 2*n)
	}
	for ; x.indexed < n; x.indexed++ {
		if kind, name, named := KeyIDOf(keyAt(x.indexed)); named {
			x.at[keyID{kind, name}] = x.indexed
		}
	}
}

// NameIndex finds a name among the member names of a JSON object.
//
// The caller holds the names in a slice, and only appends to it. The zero value is ready to use.
type NameIndex struct {
	names map[string]int
	// indexed counts the names already entered in names.
	indexed int
}

// Holds reports whether name is one of the n names that nameAt returns.
func (x *NameIndex) Holds(n int, nameAt func(int) string, name string) bool {
	return x.Index(n, nameAt, name) >= 0
}

// Index returns the index of the first of the n names that nameAt returns to equal name, or -1.
func (x *NameIndex) Index(n int, nameAt func(int) string, name string) int {
	if n < indexFrom {
		for i := range n {
			if nameAt(i) == name {
				return i
			}
		}

		return -1
	}

	if x.names == nil {
		x.names = make(map[string]int, 2*n)
	}
	for ; x.indexed < n; x.indexed++ {
		if name := nameAt(x.indexed); !x.holds(name) {
			x.names[name] = x.indexed
		}
	}
	if i, held := x.names[name]; held {
		return i
	}

	return -1
}

// holds reports whether names has an entry for name. Index keeps the first entry for a name a slice repeats.
func (x *NameIndex) holds(name string) bool {
	_, held := x.names[name]

	return held
}
