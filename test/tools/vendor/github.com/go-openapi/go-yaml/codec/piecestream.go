// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package codec

import (
	"bytes"
	"errors"
	"io"
	"reflect"

	"github.com/go-openapi/go-yaml/codec/internal/codecutils"
	"github.com/go-openapi/go-yaml/codec/internal/docsplit"
	yamlerrors "github.com/go-openapi/go-yaml/errors"
	"github.com/go-openapi/go-yaml/internal/limits"
	"github.com/go-openapi/go-yaml/internal/nocopy"
	"github.com/go-openapi/go-yaml/parser"
)

// pieceReader reads a stream one document at a time, so that a Decoder holds one document and not the stream.
type pieceReader struct {
	docsplit.Reader

	// st walks the documents. It keeps the counts of aliases and merges from one document to the next, because
	// their limits cover the stream.
	st *walkState
	// opts holds the parser options of the walk, and shared the number of them that every document takes.
	// The last one gives a document its first line.
	opts   []parser.Option
	shared int
	// treeOnly is set by the first document the walk cannot decode. The rest of the stream is read into trees, as it is
	// for a stream held in memory.
	treeOnly bool
	// delivered counts the documents passed to a Decode.
	delivered int
}

// openPieces applies the options, and sets d to read its stream one document at a time.
//
// It returns false for a stream held in memory: a [bytes.Buffer] already holds every document.
func (d *Decoder) openPieces() (bool, error) {
	if d.pieces != nil {
		return true, nil
	}
	if d.firstOnly {
		return false, nil
	}
	if !d.isResolvedReference {
		if err := d.resolveReference(); err != nil {
			return false, err
		}
	}
	if _, inMemory := d.reader.(*bytes.Buffer); inMemory && d.maxDocumentSize <= 0 {
		return false, nil
	}

	p := d.spare
	if p == nil {
		p = &pieceReader{}
	}
	d.spare = nil
	p.Reset(d.reader, d.maxDocumentSize)
	p.st, p.treeOnly, p.delivered, p.shared = nil, false, 0, 0
	d.pieces = p

	return true, nil
}

// decodePiece reads the next document of the stream into the value v points to.
//
// It walks the document, or reads it into a tree where the walk cannot decode it. A piece normally holds one document.
// If the parser finds more in it, the tree holds them all, and each Decode takes the next one.
func (d *Decoder) decodePiece(v reflect.Value) error {
	for {
		if d.parsedFile != nil {
			if d.streamIndex < len(d.parsedFile.Docs) || d.pendingErr != nil {
				d.pieces.delivered++

				return d.decode(v)
			}
			d.parsedFile, d.src = nil, nil
			d.anchorNodeMaps, d.commentMaps = nil, nil
		}

		doc, err := d.pieces.Next()
		if errors.Is(err, io.EOF) {
			if d.pieces.delivered == 0 {
				// An empty stream sets the destination to its zero.
				codecutils.SetZero(v.Elem())
			}

			return io.EOF
		}
		if err != nil {
			d.streamErr, d.source = err, yamlerrors.Source{}

			return err
		}
		if !d.pieces.treeOnly && d.canWalk(v) {
			done, err := d.walkPiece(v, doc)
			if done || err != nil {
				return err
			}
			if !d.pieces.treeOnly {
				// The piece held no document, only comments.
				continue
			}
		}
		if err := d.plantPiece(doc, 0); err != nil {
			return err
		}
	}
}

// walkPiece walks one document into v. It returns false when it delivered none, and sets treeOnly when the document
// needs a tree.
func (d *Decoder) walkPiece(v reflect.Value, doc docsplit.Document) (bool, error) {
	p := d.pieces
	if p.shared == 0 {
		d.firstLine = 0
		p.opts = walkOptions(d)
		p.shared = len(p.opts)
	}
	p.opts = append(p.opts[:p.shared], parser.WithFirstLine(doc.Line))
	if d.walkParser == nil {
		d.walkParser = parser.New(p.opts...)
	} else {
		d.walkParser.ResetWithOptions(p.opts...)
	}
	if p.st == nil {
		p.st = newWalkState(d, doc.Text, d.walkParser)
	}
	st := p.st
	st.p = d.walkParser
	st.resume(p.Read())
	st.reset(v)
	st.walk(doc.Text)

	if st.needsTree {
		p.treeOnly = true

		return false, nil
	}
	p.delivered += st.delivered

	err := st.docErr
	if st.err != nil {
		// A syntax error stops the stream. It fails this Decode, or the next one if this document was complete.
		d.streamErr = st.err
		if st.delivered == 0 {
			err = st.err
		}
	}
	if err != nil || d.streamErr != nil {
		// The error names tokens of the parser and text of the piece. Leave it both.
		d.source = yamlerrors.Source{Text: nocopy.String(doc.Text), FirstLine: doc.Line}
		d.walkParser = nil
		p.Detach()
	}
	if st.others > 0 {
		if err := d.plantPiece(doc, st.delivered); err != nil {
			return false, err
		}
	}

	return st.delivered > 0, err
}

// plantPiece reads doc into a tree, for decode to take the documents from index on.
func (d *Decoder) plantPiece(doc docsplit.Document, index int) error {
	// The nodes point into their source and may outlive the piece.
	d.src, d.firstLine = bytes.Clone(doc.Text), doc.Line
	d.source = yamlerrors.Source{Text: nocopy.String(d.src), FirstLine: doc.Line}
	d.extendBudgets(d.pieces.Read())

	file, err := d.parse(d.src)
	if file == nil {
		d.streamErr = err

		return err
	}
	d.parsedFile, d.pendingErr, d.streamIndex = file, err, index

	return nil
}

// extendBudgets sets the budgets for the n bytes of the stream read so far, and keeps the counts.
func (d *Decoder) extendBudgets(n int) {
	d.budget, d.mergeBudget = limits.Values(n), limits.Merges(n)
	if d.text == nil {
		d.text = &aliasText{}
	}
	d.text.budget, d.text.tree = limits.Text(n), nil
	d.meter = nil
	d.strs.Share(false)
	d.expanding, d.expanded = nil, nil
}

// resume readies st to walk another document of its stream, of which n bytes were read so far.
func (st *walkState) resume(n int) {
	st.budget, st.mergeBudget, st.text.budget = limits.Values(n), limits.Merges(n), limits.Text(n)
	st.b.budget, st.b.mergeBudget = st.budget, st.mergeBudget
	st.rest, st.others, st.delivered = false, 0, 0
	st.needsTree, st.err, st.docErr = false, nil, nil
}
