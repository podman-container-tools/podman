// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package transform

import (
	"bytes"
	"io"

	"github.com/go-openapi/go-yaml/ast"
	"github.com/go-openapi/go-yaml/token"
)

// Rewrite is one rewrite [Normalize] applies. Pass [StripComments] and the others to Normalize.
type Rewrite func(*normalizer)

// StripComments removes every comment.
//
// A comment on a line of its own goes with its line, indentation and line break included. A comment after a value
// goes with the spaces before it, and the line break after it stays. Blank lines stay as written, except those that
// would open the output. A "#" line inside a block scalar is content, and stays.
func StripComments() Rewrite {
	return func(n *normalizer) { n.stripComments = true }
}

// Normalize returns a [Transformer] that applies the rewrites to a document in one pass, and copies everything they
// do not touch byte for byte.
//
//	err := transform.Walk(w, src, transform.Normalize(transform.StripComments()))
//
// The Transformer holds the end of each piece until the next one arrives, so use it for one [Walk] at a time.
func Normalize(rewrites ...Rewrite) Transformer {
	n := &normalizer{atLineStart: true}
	for _, rewrite := range rewrites {
		rewrite(n)
	}

	return n
}

// normalizer applies the rewrites [Normalize] was given.
//
// It writes each piece as it arrives, except for the blanks the piece's text ends with: "1 " of "a: 1 # c" is
// written "1" and the space held in filler. A stripped comment after it drops the space; any other piece writes it
// first.
type normalizer struct {
	stripComments bool
	quote         Quote
	canonical     bool

	// keepNext records that a tag CanonicalScalars kept was released before its scalar, which stays as written.
	keepNext bool

	// trimLead records that a tag dropped at the start of a line leaves its column to the next piece, whose leading
	// blanks go.
	trimLead bool

	// afterBlockHeader records that the last piece was a block scalar's "|" or ">" header.
	afterBlockHeader bool

	// tag is a tag CanonicalScalars holds until the next piece shows what it stands on.
	tag *heldTag

	// flowDepth counts the flow collections open at the piece being written.
	flowDepth int
	// parentColumn is the column of the last key or "-" written, which a block scalar written after it indents past.
	parentColumn int
	// held is a scalar waiting for the next piece to choose between its block and one-line forms.
	held *heldScalar

	// filler holds the blanks the last piece written ended with.
	filler []byte
	// atLineStart records that the output ends on a line break, or that nothing was written yet.
	atLineStart bool
	// written records that some text was written.
	written bool
}

// Piece writes p, rewritten.
func (n *normalizer) Piece(w io.Writer, p Piece) error {
	if n.held != nil {
		if err := n.release(w, &p); err != nil {
			return err
		}
	}
	n.track(p)

	var (
		forced ast.NodeType
		keep   bool
	)
	if n.canonical {
		var (
			done bool
			err  error
		)
		if forced, keep, done, err = n.releaseHeldTag(w, p); done || err != nil {
			return err
		}
	}
	if n.stripComments && p.Role == RoleComment {
		return n.dropComment(w, p)
	}
	if n.canonical {
		// A tag written on a key comes as a key piece, and may follow a tag written on the mapping.
		if p.Role == RoleTag || p.Role == RoleKey {
			if done, err := n.holdTag(w, p); done {
				return err
			}
		}
	}

	if err := n.writeFiller(w); err != nil {
		return err
	}
	if err := n.writeLead(w, p.Lead); err != nil {
		return err
	}

	// A block scalar's content comes as the value piece after its header, and stays as written.
	blockContent := n.afterBlockHeader
	n.afterBlockHeader = p.Token != nil && (p.Token.Type == token.LiteralType || p.Token.Type == token.FoldedType)
	if n.canonical && !keep && !blockContent && (p.Role == RoleKey || p.Role == RoleValue) {
		if text := n.canonicalText(p, forced); text != nil {
			filler := p.Text[len(bytes.TrimRight(p.Text, " \t\r\n")):]

			return n.writeText(w, append(text, filler...))
		}
	}
	if n.quote != 0 && (p.Role == RoleKey || p.Role == RoleValue) {
		if line, block := n.requote(p); line != nil {
			filler := p.Text[len(bytes.TrimRight(p.Text, " \t\r\n")):]
			if block != nil {
				n.held = &heldScalar{line: line, block: block, filler: filler}

				return nil
			}

			return n.writeText(w, append(line, filler...))
		}
	}

	return n.writeText(w, p.Text)
}

// Flush writes what the last piece left held: a scalar waiting on its form, and the blanks it ended with.
func (n *normalizer) Flush(w io.Writer) error {
	if n.tag != nil {
		if _, _, err := n.releaseTag(w, Piece{}); err != nil {
			return err
		}
	}
	if n.held != nil {
		if err := n.release(w, nil); err != nil {
			return err
		}
	}

	return n.writeFiller(w)
}

// track records the flow collections open and the column of the last key or "-".
func (n *normalizer) track(p Piece) {
	if p.Token == nil {
		return
	}
	switch p.Role {
	case RoleKey:
		n.parentColumn = int(p.Token.Position.Column) - 1
	case RoleIndicator:
		switch p.Token.Type {
		case token.SequenceStartType, token.MappingStartType:
			n.flowDepth++
		case token.SequenceEndType, token.MappingEndType:
			n.flowDepth--
		case token.SequenceEntryType:
			n.parentColumn = int(p.Token.Position.Column) - 1
		default:
			// nothing to track
		}
	default:
		// nothing to track
	}
}

// dropComment leaves out a comment.
//
// On a line of its own, the comment goes with its line: the indentation before it, which the last piece's blanks or
// the comment's lead hold, and its line break. The line breaks before it stay. After a value, it goes with the spaces
// before it, and its line break stays.
func (n *normalizer) dropComment(w io.Writer, p Piece) error {
	body, rest := commentLine(p.Text)
	ownLine := n.atLineStart || bytes.ContainsAny(p.Lead, "\r\n") || bytes.ContainsAny(n.filler, "\r\n")
	if ownLine {
		// The line's indentation follows the last line break of the held blanks and the lead together.
		filler, lead := n.filler, p.Lead[:lastBreakEnd(p.Lead)]
		if len(lead) == 0 {
			filler = filler[:lastBreakEnd(filler)]
		}
		n.filler = n.filler[:0]
		if err := n.writeLead(w, filler); err != nil {
			return err
		}
		if err := n.writeLead(w, lead); err != nil {
			return err
		}

		return n.writeText(w, rest)
	}

	n.filler = n.filler[:0]

	return n.writeText(w, p.Text[len(bytes.TrimRight(body, "\r\n")):])
}

// commentLine splits a comment's text after its line break: the comment and its break, then the blanks after them.
func commentLine(text []byte) ([]byte, []byte) {
	end := bytes.IndexAny(text, "\r\n")
	if end < 0 {
		return text, nil
	}
	end++
	if text[end-1] == '\r' && end < len(text) && text[end] == '\n' {
		end++
	}

	return text[:end], text[end:]
}

// writeFiller writes the blanks held back from the last piece.
func (n *normalizer) writeFiller(w io.Writer) error {
	if len(n.filler) == 0 {
		return nil
	}
	filler := n.filler
	n.filler = n.filler[:0]

	return n.write(w, filler)
}

// writeLead writes the source before a piece. Line breaks that would open the output are left out.
func (n *normalizer) writeLead(w io.Writer, lead []byte) error {
	if n.trimLead {
		n.trimLead = false
		lead = bytes.TrimLeft(lead, " \t")
	}
	if !n.written {
		lead = lead[lastBreakEnd(lead):]
	}

	return n.write(w, lead)
}

// writeText writes a piece's text and holds back the blanks it ends with.
func (n *normalizer) writeText(w io.Writer, text []byte) error {
	trimmed := bytes.TrimRight(text, " \t\r\n")
	if err := n.write(w, trimmed); err != nil {
		return err
	}
	n.filler = append(n.filler, text[len(trimmed):]...)

	return nil
}

func (n *normalizer) write(w io.Writer, b []byte) error {
	if len(b) == 0 {
		return nil
	}
	if _, err := w.Write(b); err != nil {
		return err
	}
	last := b[len(b)-1]
	n.atLineStart = last == '\n' || last == '\r'
	if len(bytes.TrimLeft(b, " \t\r\n\ufeff")) > 0 {
		n.written = true
	}

	return nil
}

// lastBreakEnd returns the offset just past the last line break in b, or 0.
func lastBreakEnd(b []byte) int {
	return bytes.LastIndexAny(b, "\r\n") + 1
}
