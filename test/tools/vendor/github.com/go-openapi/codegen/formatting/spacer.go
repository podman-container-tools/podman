// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0
//
// The import-line matching follows golang.org/x/tools/internal/imports/imports.go, which carries:
//
//	Copyright 2013 The Go Authors. All rights reserved.
//	Use of this source code is governed by a BSD-style license.

package formatting

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// importLine matches a line inside an import block and captures the alias and the path.
var importLine = regexp.MustCompile(`^\s+(?:([\pL\pN_.]+)\s+)?"(.+?)"`)

// importKeyword opens the import block; declarationKeywords close it.
//
// Lines are handed about as bytes rather than strings: the printer emits one line per output line
// and turning each into a string allocated once per line of every file formatted.
var (
	importKeyword       = []byte("import")
	declarationKeywords = [...][]byte{[]byte("var"), []byte("func"), []byte("const"), []byte("type")}
)

// layout lists what [spacer] adds to the printed import block.
type layout struct {
	breaks   []string             // the import paths that open a group, in the order they appear
	comments map[importKey]string // the comment to write at the end of an import line
}

// commentedLine is an import line waiting for its comment, without its newline.
type commentedLine struct {
	code    string
	comment string
}

// spacer writes a blank line before each import that opens a group, and the comments of the imports.
//
// The printer lays a sorted import block out on consecutive lines and offers no way to ask for a
// blank line between two specs, so the separation is written here, as the output goes past. Holding
// one line at a time keeps [Format] from buffering the whole file. Only consecutive commented imports
// are held together, because gofmt aligns their comments.
type spacer struct {
	layout

	out io.Writer

	run     []commentedLine // consecutive commented imports, not written yet
	line    bytes.Buffer
	inBlock bool // inside the import block
	past    bool // the import block is behind us
	err     error
}

func newSpacer(out io.Writer, l layout) *spacer {
	return &spacer{out: out, layout: l}
}

func (s *spacer) Write(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}

	written := len(p)

	for len(p) > 0 {
		end := bytes.IndexByte(p, '\n')
		if end < 0 {
			s.line.Write(p)

			break
		}

		s.line.Write(p[:end+1])
		p = p[end+1:]

		if err := s.emit(s.line.Bytes()); err != nil {
			s.err = err

			return 0, err
		}
		s.line.Reset()
	}

	return written, nil
}

// Flush writes the lines still held, the last one included when it has no newline.
func (s *spacer) Flush() error {
	if s.err != nil {
		return s.err
	}

	if s.line.Len() > 0 {
		if err := s.emit(s.line.Bytes()); err != nil {
			return err
		}
		s.line.Reset()
	}

	return s.flushRun()
}

// emit writes one line, preceded by a blank line when it opens a group. It holds a commented import
// until the run it belongs to ends.
func (s *spacer) emit(line []byte) error {
	s.track(line)

	if !s.inBlock || (len(s.breaks) == 0 && len(s.comments) == 0) {
		return s.write(line)
	}

	match := importLine.FindSubmatch(line)
	if match == nil {
		return s.write(line)
	}

	key := importKey{name: string(match[1]), path: string(match[2])}

	if len(s.breaks) > 0 && key.path == s.breaks[0] {
		s.breaks = s.breaks[1:]

		if err := s.write([]byte("\n")); err != nil {
			return err
		}
	}

	comment, ok := s.comments[key]
	if !ok {
		return s.write(line)
	}

	s.run = append(s.run, commentedLine{code: string(bytes.TrimRight(line, "\n")), comment: comment})

	return nil
}

// write ends the current run of commented imports, then writes the line.
func (s *spacer) write(line []byte) error {
	if err := s.flushRun(); err != nil {
		return err
	}

	_, err := s.out.Write(line)

	return err
}

// flushRun writes the commented imports held so far, with their comments in one column.
func (s *spacer) flushRun() error {
	if len(s.run) == 0 {
		return nil
	}

	width := 0
	for _, held := range s.run {
		width = max(width, utf8.RuneCountInString(held.code))
	}

	for _, held := range s.run {
		padding := strings.Repeat(" ", width-utf8.RuneCountInString(held.code)+1)

		if _, err := io.WriteString(s.out, held.code+padding+held.comment+"\n"); err != nil {
			return err
		}
	}

	s.run = s.run[:0]

	return nil
}

// track follows the output into and out of the import block.
func (s *spacer) track(line []byte) {
	if s.past {
		return
	}

	if !s.inBlock && bytes.HasPrefix(line, importKeyword) {
		s.inBlock = true

		return
	}

	if s.inBlock && opensDeclaration(line) {
		s.inBlock = false
		s.past = true
	}
}

// opensDeclaration reports whether a line starts a top-level declaration, which puts the import
// block behind us.
func opensDeclaration(line []byte) bool {
	for _, keyword := range declarationKeywords {
		if bytes.HasPrefix(line, keyword) {
			return true
		}
	}

	return false
}
