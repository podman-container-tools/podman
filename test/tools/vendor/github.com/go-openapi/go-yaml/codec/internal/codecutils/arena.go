// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package codecutils

import (
	"strings"
	"unsafe"

	"github.com/go-openapi/go-yaml/internal/nocopy"
)

// Arena holds the strings a decode hands back, copied out of the document and
// boxed in bulk.
//
// The parse never copies: nocopy.String turns the document into a string once
// and every token's Value is a slice of it, so a decoded string used to point
// into the caller's bytes. One key kept out of a 100 MB file then held all
// 100 MB, and a Decoder reading from an io.Reader held the buffer it read.
// Clone gives the caller memory the document does not own.
//
// Copying each string on its own would cost two allocations instead of one: the bytes, then the interface header.
// The Arena allocates both in chunks.
// Its owned strings therefore cost fewer allocations than the windows into the document did.
// A live string pins its chunk, 8 KB at most, and not the document.
// A string longer than 2 KB gets an allocation of its own.
type Arena struct {
	text []byte
	strs []string

	// shared holds the copy made of each long string since Share(true), by the address of its text.
	// The addresses keep the text alive, so none stands for another string. It is nil while the arena shares nothing.
	shared map[*byte]string
}

const (
	// arenaChunk sets the size of one text allocation: 8 KB.
	arenaChunk = 8 << 10
	// arenaBig sets the length above which a string gets an allocation of its own: 2 KB.
	// A longer string would leave little of a chunk free.
	arenaBig = arenaChunk / 4
	// arenaSlab caps the number of string headers boxed by one allocation, and arenaFirstSlab sets the number the first
	// one boxes. Each slab holds twice as many as the one before.
	arenaSlab      = 256
	arenaFirstSlab = 16
	// arenaShared sets the length from which a string is shared. A map lookup costs more than copying a shorter one.
	arenaShared = 64
)

// Share starts or stops sharing. While the arena shares, [Arena.Clone] copies a string of 64 bytes or more once,
// and returns the same copy each time it receives that string again.
//
// Use it to read again the node an alias names: Go strings do not change, so every alias can hold one copy.
// Share(false) forgets the copies. The text of the strings must stay as it is while the arena shares.
func (a *Arena) Share(on bool) {
	switch {
	case !on:
		a.shared = nil
	case a.shared == nil:
		a.shared = make(map[*byte]string)
	}
}

// NextDocument prepares a for the strings of another document. It stops sharing, and drops the slab of headers.
//
// The documents share the text chunk only: a string the caller keeps then holds at most 8 KB of text from others.
// A header slab would hold every string it points to, long ones included.
func (a *Arena) NextDocument() {
	a.strs, a.shared = nil, nil
}

// ShareWith makes a share the copies of b, or stops a sharing when b does not share.
func (a *Arena) ShareWith(b *Arena) { a.shared = b.shared }

// Clone returns s copied into memory the arena owns. See [Arena.Share].
func (a *Arena) Clone(s string) string {
	if a.shared == nil || len(s) < arenaShared {
		return a.clone(s)
	}
	at := unsafe.StringData(s)
	if held := a.shared[at]; len(held) == len(s) {
		return held
	}
	held := a.clone(s)
	a.shared[at] = held

	return held
}

// stringProto carries the type word of an any holding a string. Box copies that
// word rather than fabricating one.
var stringProto any = "proto"

// eface mirrors the layout of an empty interface value: a pointer to the type of the held value,
// then a pointer to the value.
type eface struct {
	typ  unsafe.Pointer
	data unsafe.Pointer
}

// Box returns s as an any.
//
// Writing "any(s)" calls runtime.convTstring, which allocates 16 bytes for the
// string header every time -- 31,458 of them for citm_catalog. This appends to
// a slab of headers instead and points the interface at the one just written,
// so one allocation boxes up to 256 strings. The result is an ordinary
// interface value: it type-asserts, compares and reflects like any other.
//
// The slab is kept alive by the interfaces pointing into it, so a slab whose
// strings are all dropped is collected like anything else.
func (a *Arena) Box(s string) any {
	if len(a.strs) == cap(a.strs) {
		a.strs = make([]string, 0, min(max(2*cap(a.strs), arenaFirstSlab), arenaSlab))
	}
	a.strs = append(a.strs, s)

	v := stringProto
	(*eface)(unsafe.Pointer(&v)).data = unsafe.Pointer(&a.strs[len(a.strs)-1])

	return v
}

// Value returns s as an any, copied out of the document.
func (a *Arena) Value(s string) any {
	return a.Box(a.Clone(s))
}

// clone returns a copy of s of its own.
func (a *Arena) clone(s string) string {
	switch {
	case len(s) == 0:
		return ""
	case len(s) > arenaBig:
		return strings.Clone(s)
	}

	if cap(a.text)-len(a.text) < len(s) {
		a.text = make([]byte, 0, arenaChunk)
	}
	at := len(a.text)
	a.text = append(a.text, s...)

	// The chunk is never appended past its capacity, so the bytes just written
	// stay where they are and the string keeps reading them.
	return nocopy.String(a.text[at:len(a.text)])
}
