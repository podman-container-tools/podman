// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package parserpool holds parsers for the calls that build one, use it and return.
//
// A parser.New costs more than the parse of a document of a few lines: on "a: 1\nb: [x, y]\n" it is most of a
// call's time and of its bytes. A parser reset with [parser.Parser.ResetWithOptions] keeps its arenas instead.
//
// A caller may return a parser only once nothing it hands its own caller points into the parser's memory: the
// token arena, the node arena and the path slabs. An error from the parse keeps a token from the arena, so a call
// that returns an error does not return its parser.
package parserpool

import (
	"sync"

	"github.com/go-openapi/go-yaml/parser"
)

// MaxSource caps the source a pooled parser may have read, in bytes.
//
// A parser keeps the token and node arenas of its widest parse, and their size follows the source. Its tokens also
// keep the source alive until the next parse. A parser that read more is dropped, so one large document does not
// stay in the pool until two collections clear it.
const MaxSource = 64 << 10

var parsers sync.Pool

// Take returns a parser from the pool, reset with opts, or a new one.
func Take(opts ...parser.Option) *parser.Parser {
	if p, ok := parsers.Get().(*parser.Parser); ok {
		p.ResetWithOptions(opts...)

		return p
	}

	return parser.New(opts...)
}

// Keeps reports whether [Put] returns a parser that read src to the pool. A caller that hands out a pointer into
// the parser's memory copies it only then: a parser that is dropped keeps its memory for whoever holds it.
func Keeps(src []byte) bool {
	return len(src) <= MaxSource
}

// Put returns p to the pool once the call that took it has ended. src is the source p read.
//
// Call it only when the call returns no error. A panic skips the call, so a parser left in an unknown state is
// dropped. Put resets p first: an option such as [parser.WithTokens] holds a function of the caller's, which the
// pool would otherwise keep alive.
func Put(p *parser.Parser, src []byte) {
	if !Keeps(src) {
		return
	}
	p.Reset()
	parsers.Put(p)
}
