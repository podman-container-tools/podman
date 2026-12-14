// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package transform

import (
	"bytes"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/go-openapi/go-yaml/ast"
	"github.com/go-openapi/go-yaml/parser"
	"github.com/go-openapi/go-yaml/token"
)

// Quote is a quoting style for [QuoteStyle].
type Quote uint8

const (
	// DoubleQuote writes "a", with escapes.
	DoubleQuote Quote = iota + 1
	// SingleQuote writes 'a', with no escapes.
	SingleQuote
)

// QuoteStyle writes every quoted scalar in one style. A plain scalar stays plain.
//
// A single-quoted scalar has no escapes, so a value holding a line break or a character YAML cannot print stays
// double-quoted under SingleQuote.
//
// A quoted scalar the document wrote over several lines becomes a folded block, ">-" over its lines, where the
// block reads back the same value: "a" over "  b" in double quotes reads "a b", and so does ">-" over "a" over "b".
// Where a block cannot stand -- inside a flow collection, as a key, or before a comment on the same line -- or does
// not read back the same value, the scalar is written on one line.
func QuoteStyle(q Quote) Rewrite {
	return func(n *normalizer) { n.quote = q }
}

// requote returns the text a quoted scalar takes under the quote style, and a block form for it where it has one.
// It returns nil, nil for a scalar already in the style, and for a double-quoted one single quotes cannot hold.
func (n *normalizer) requote(p Piece) (line, block []byte) {
	tk := p.Token
	if tk == nil {
		return nil, nil
	}
	var from Quote
	switch tk.Type {
	case token.DoubleQuoteType:
		from = DoubleQuote
	case token.SingleQuoteType:
		from = SingleQuote
	default:
		return nil, nil
	}

	value := tk.Value
	to := n.quote
	if to == from {
		return nil, nil
	}
	if to == SingleQuote && !singleQuotable(value) {
		return nil, nil
	}

	line = []byte(quoted(value, to))
	if p.Key || n.flowDepth > 0 {
		return line, nil
	}
	text := bytes.TrimRight(p.Text, " \t\r\n")
	if !bytes.ContainsAny(text, "\r\n") {
		return line, nil
	}

	return line, foldedBlock(text, from, value, n.blockIndent())
}

// quoted writes value in the style q.
func quoted(value string, q Quote) string {
	if q == SingleQuote {
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}

	return strconv.Quote(value)
}

// singleQuotable reports whether a single-quoted scalar on one line can hold value: no line break, and nothing
// [token.NeedsQuotedSpelling] finds.
func singleQuotable(value string) bool {
	return !strings.ContainsAny(value, "\r\n") && !token.NeedsQuotedSpelling(value)
}

// foldedBlock returns ">-" over the lines of a quoted scalar written over several lines, or nil where that block
// does not read back value. Each line loses the blanks around it, as folding takes them, and a double-quoted scalar
// with an escape has no block form here.
func foldedBlock(text []byte, from Quote, value string, indent int) []byte {
	body := text[1 : len(text)-1]
	if from == DoubleQuote && bytes.IndexByte(body, '\\') >= 0 {
		return nil
	}
	if from == SingleQuote {
		body = bytes.ReplaceAll(body, []byte("''"), []byte("'"))
	}

	brk := "\n"
	if bytes.Contains(body, []byte("\r\n")) {
		brk = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n")
	pad := strings.Repeat(" ", indent)

	var block, probe strings.Builder
	block.WriteString(">-")
	probe.WriteString("k: >-\n")
	for _, line := range lines {
		line = strings.Trim(line, " \t")
		block.WriteString(brk)
		if line != "" {
			block.WriteString(pad)
			block.WriteString(line)
			probe.WriteString("  " + line)
		}
		probe.WriteString("\n")
	}

	file, err := parser.ParseBytes([]byte(probe.String()))
	if err != nil || len(file.Docs) != 1 {
		return nil
	}
	got, err := blockValue(file)
	if err != nil || got != value {
		return nil
	}

	return []byte(block.String())
}

// blockValue returns the value of the block scalar foldedBlock parsed back, the value of "k".
func blockValue(file *ast.File) (string, error) {
	mapping, ok := file.Docs[0].Body.(*ast.MappingNode)
	if !ok || len(mapping.Values) != 1 {
		return "", errNoBlock
	}
	literal, ok := mapping.Values[0].Value.(*ast.LiteralNode)
	if !ok || literal.Value == nil {
		return "", errNoBlock
	}

	return literal.Value.Value, nil
}

var errNoBlock = errors.New("no block scalar")

// blockIndent returns the indentation of a block's lines: two columns past the key or "-" the scalar stands under.
func (n *normalizer) blockIndent() int {
	return n.parentColumn + 2
}

// heldScalar is a quoted scalar with a block form, held until the next piece shows whether the block can end its
// line.
type heldScalar struct {
	line, block, filler []byte
}

// release writes the held scalar: its block form where next starts on a line of its own, else its one-line form.
// A nil next is the end of the document.
func (n *normalizer) release(w io.Writer, next *Piece) error {
	held := n.held
	n.held = nil
	text := held.block
	if next != nil {
		opensLine := len(next.Lead) == 0 && len(next.Text) > 0 && (next.Text[0] == '\n' || next.Text[0] == '\r')
		ownLine := opensLine || bytes.ContainsAny(held.filler, "\r\n") || bytes.ContainsAny(next.Lead, "\r\n") ||
			(n.stripComments && next.Role == RoleComment)
		if !ownLine {
			text = held.line
		}
	}

	return n.writeText(w, append(text, held.filler...))
}
