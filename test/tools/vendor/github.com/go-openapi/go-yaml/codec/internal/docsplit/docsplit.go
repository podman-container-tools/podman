// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package docsplit cuts a YAML stream into documents as it reads it.
//
// It looks at the start of each line only. YAML 1.2.2 forbids a line opening with "---" or "..." inside a document,
// quoted and block scalars included (c-forbidden, 9.1.2), so such a line always ends the document above it.
package docsplit

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	yamlerrors "github.com/go-openapi/go-yaml/errors"
)

const (
	// readSize is the room a read is given, in bytes.
	readSize = 16 << 10
	// maxEmptyReads is the number of reads in a row that may return nothing, as in bufio.
	maxEmptyReads = 100

	markerLen = 3
	bom       = "\ufeff"
)

// Document is one document of the stream, with the directives and comments above it and the "..." that ends it.
//
// The last one may hold no document, only comments.
type Document struct {
	Text []byte
	// Line is the number of the document's first line in the stream, from 1.
	Line int
}

// Reader cuts the stream it reads into documents.
type Reader struct {
	r       io.Reader
	maxSize int

	// buf holds what was read and not yet returned, from start on. at is the start of the line to look at next.
	buf       []byte
	start, at int
	// line numbers the line at start, and lines counts the line breaks from start to at.
	line, lines int
	read        int
	// open is set once the document has a "---" or content, so that a "---" ends it.
	open bool
	// prefix is the start of the lines that belong to the next document, when prefixed is set: a byte order mark opens
	// a document, so the blank and comment lines from it down to a "---" stand above that document.
	// prefixLines counts the line breaks from start to prefix.
	prefix, prefixLines int
	prefixed            bool
	// err holds the error that ended the stream, io.EOF included.
	err error
}

// New returns a Reader of the documents of r. A document of more than maxSize bytes is an error, unless maxSize is 0.
func New(r io.Reader, maxSize int) *Reader {
	s := &Reader{}
	s.Reset(r, maxSize)

	return s
}

// Reset makes s read r, as [New] does. It keeps the buffer.
func (s *Reader) Reset(r io.Reader, maxSize int) {
	*s = Reader{r: r, maxSize: maxSize, buf: s.buf[:0], line: 1}
}

// Detach leaves the text of the last document to its holder: the next call to Next does not write over it.
func (s *Reader) Detach() {
	s.buf = append(make([]byte, 0, len(s.buf)-s.start+readSize), s.buf[s.start:]...)
	s.at -= s.start
	s.prefix -= s.start
	s.start = 0
}

// Read returns the number of bytes in the documents returned so far.
func (s *Reader) Read() int { return s.read }

// Next returns the next document of the stream, and [io.EOF] after the last one.
//
// The text is valid until the next call, unless [Reader.Detach] is called first.
//
// Next reads no further than it needs to: up to the "---" of the next document, the "..." of this one, or the end.
// When the reader fails, Next drops the document it was reading and returns the reader's error.
func (s *Reader) Next() (Document, error) {
	for {
		line, whole, err := s.nextLine()
		if err != nil {
			return Document{}, err
		}
		if !whole && len(line) == 0 {
			// The end of the stream.
			if s.at == s.start {
				return Document{}, io.EOF
			}

			return s.cut(s.at), nil
		}

		text := trimMarks(line)
		if s.open && isMarker(text, "---") {
			if s.prefixed {
				return s.cutPrefix(), nil
			}

			return s.cut(s.at), nil
		}
		switch marked := len(text) < len(line); {
		case hasContent(text):
			s.prefixed = false
		case s.open && marked && !s.prefixed:
			s.prefix, s.prefixLines, s.prefixed = s.at, s.lines, true
		}

		s.at += len(line)
		if whole {
			s.lines++
		}
		if s.maxSize > 0 && s.at-s.start > s.maxSize {
			return Document{}, s.tooLarge()
		}

		if isMarker(text, "...") {
			return s.cut(s.at), nil
		}
		s.open = s.open || opens(text)
	}
}

// opens reports whether a line belongs to a document's content or is its "---". A blank line, a comment or a
// directive stands above it.
func opens(line []byte) bool {
	return hasContent(line) && line[0] != '%'
}

// hasContent reports whether a line is neither blank nor a comment.
func hasContent(line []byte) bool {
	for _, c := range line {
		switch c {
		case ' ', '\t', '\r', '\n':
		default:
			return c != '#'
		}
	}

	return false
}

func isMarker(line []byte, marker string) bool {
	if len(line) < markerLen || string(line[:markerLen]) != marker {
		return false
	}
	if len(line) == markerLen {
		return true
	}
	switch line[markerLen] {
	case ' ', '\t', '\r', '\n':
		return true
	default:
		return false
	}
}

// cut returns the document that ends at end, and starts the next one there.
func (s *Reader) cut(end int) Document {
	doc := Document{Text: s.buf[s.start:end:end], Line: s.line}
	s.read += end - s.start
	s.line += s.lines
	s.start, s.at, s.lines = end, end, 0
	s.open, s.prefixed = false, false

	return doc
}

// cutPrefix returns the document that ends at s.prefix, and starts the next one there. Next then reads the prefix again.
func (s *Reader) cutPrefix() Document {
	s.lines = s.prefixLines

	return s.cut(s.prefix)
}

func (s *Reader) tooLarge() error {
	s.err = fmt.Errorf("%w: the document at line %d holds more than %d bytes",
		yamlerrors.ErrDocumentTooLarge, s.line, s.maxSize)

	return s.err
}

// nextLine returns the line at s.at with its line break, reading more of the stream as needed.
//
// whole is false for a line the stream ends without a line break, which may be empty.
// A line starting with "---" is returned as soon as its fourth byte is read, when that line ends the document.
func (s *Reader) nextLine() (line []byte, whole bool, err error) {
	for from := 0; ; {
		rest := s.buf[s.at:]
		text := trimMarks(rest)
		if s.open && len(text) > markerLen && isMarker(text, "---") {
			return rest[:len(rest)-len(text)+markerLen+1], true, nil
		}
		if end := lineEnd(rest, from, s.err != nil); end > 0 {
			return rest[:end], true, nil
		}
		if s.maxSize > 0 && len(rest)+s.at-s.start > s.maxSize && (len(text) > markerLen || len(rest) > s.maxSize+markerLen) {
			// The line is no "---", so all of it belongs to this document.
			return nil, false, s.tooLarge()
		}
		if s.err != nil {
			if !errors.Is(s.err, io.EOF) {
				return nil, false, s.err
			}

			return rest, false, nil
		}
		// A "\r" at the end was not settled, so look at it again.
		from = max(len(rest)-1, 0)
		s.fill()
	}
}

// trimMarks drops the byte order marks at the start of a line.
func trimMarks(line []byte) []byte {
	for bytes.HasPrefix(line, []byte(bom)) {
		line = line[len(bom):]
	}

	return line
}

// lineEnd returns the offset after the first line break of text at or after from, and 0 when there is none.
// A "\r" that ends text may be half of a "\r\n", so it counts only once last is set.
func lineEnd(text []byte, from int, last bool) int {
	end := len(text)
	lf := bytes.IndexByte(text[from:], '\n')
	if lf >= 0 {
		end = from + lf
	}
	switch cr := bytes.IndexByte(text[from:end], '\r'); {
	case cr < 0 && lf < 0:
		return 0
	case cr < 0:
		return end + 1
	case from+cr+1 < end:
		return from + cr + 1
	case lf >= 0:
		return end + 1
	case last:
		return len(text)
	default:
		return 0
	}
}

// fill reads once more from the stream into the buffer, and sets s.err when the stream ends.
func (s *Reader) fill() {
	if cap(s.buf)-len(s.buf) < readSize/2 {
		s.makeRoom()
	}
	for range maxEmptyReads {
		n, err := s.r.Read(s.buf[len(s.buf):cap(s.buf)])
		s.buf = s.buf[:len(s.buf)+n]
		s.err = err
		if n > 0 || err != nil {
			return
		}
	}
	s.err = io.ErrNoProgress
}

// makeRoom moves the document being read to the front of the buffer, and doubles the buffer when that frees too little.
func (s *Reader) makeRoom() {
	held := s.buf[s.start:]
	into := s.buf[:len(held)]
	if cap(s.buf)-len(held) < max(readSize/2, len(held)) {
		into = make([]byte, len(held), 2*len(held)+readSize)
	}
	copy(into, held)
	s.buf = into
	s.at -= s.start
	s.prefix -= s.start
	s.start = 0
}
