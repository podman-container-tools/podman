// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package specs

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/go-openapi/go-yaml/parser"
	"github.com/go-openapi/go-yaml/transform"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
)

// addXOrder sets an x-order extension on every property schema of the YAML or JSON document in data, to the
// position of the property in its properties mapping, and returns the amended document.
//
// It replaces any x-order the document already sets on a property. Every other byte of the document is copied: the
// comments, the layout and the quoting stay as written, and a JSON document stays JSON: in a flow mapping, the entry
// is written "x-order": N.
//
// It reads what yaml.v3 reads: a mapping key written twice (each copy of a property is numbered, and every x-order of
// a property is dropped), and a quoted scalar or a flow collection continued on a line indented no further than its
// key.
//
// The document may be a whole spec or any document a $ref reaches. The loader does not know which part of the
// document the $ref points to, so [xOrderer] finds the schemas from the Swagger 2.0 grammar: see [kind].
func addXOrder(data []byte) ([]byte, error) {
	var out bytes.Buffer
	out.Grow(len(data) + len(data)/8)

	x := &xOrderer{}
	if err := transform.Walk(&out, data, x, transform.WithParserOptions(parser.WithAllowDuplicateMapKey(), parser.WithLaxIndent())); err != nil {
		return nil, err
	}
	if err := x.flush(&out); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

// kind classifies a mapping of the document by its place in the Swagger 2.0 grammar.
//
// A $ref may only point to a schema, a parameter, a response or a path item. In a mapping of unknown kind (a
// document root, or any mapping below a key the grammar does not know), the keys that lead to one of these keep their
// meaning: "definitions", "parameters", "responses", "paths", "properties", "schema" and the HTTP methods. Below such
// a key, the grammar is exact, so a property named "properties" is a property name.
type kind uint8

const (
	kindUnknown      kind = iota // a document root, or below a key the grammar does not know
	kindOpaque                   // an example, a default, an enum, an extension: nothing below changes
	kindSchemaMap                // definitions
	kindSchema                   // a schema
	kindProperties               // the properties of a schema
	kindProperty                 // a schema in a properties mapping: it gets an x-order
	kindParameterMap             // the parameters at the root of a spec
	kindParameter                // a parameter
	kindResponseMap              // the responses of an operation, or at the root of a spec
	kindResponse                 // a response
	kindPaths                    // paths
	kindPathItem                 // a path item
	kindOperation                // an operation
)

// classify returns the kind of the value of key name in a mapping of kind k.
func classify(k kind, name string) kind {
	switch k {
	case kindSchemaMap:
		return kindSchema
	case kindProperties:
		return kindProperty
	case kindParameterMap:
		return kindParameter
	default:
		// the keys of the other kinds are keywords: an extension among them is opaque
	}

	if strings.HasPrefix(name, "x-") {
		return kindOpaque
	}

	switch k {
	case kindUnknown:
		return classifyUnknown(name)
	case kindSchema, kindProperty:
		switch name {
		case "properties":
			return kindProperties
		case "items", "additionalProperties", "allOf":
			return kindSchema
		}
	case kindParameter, kindResponse:
		if name == "schema" {
			return kindSchema
		}
	case kindResponseMap:
		return kindResponse
	case kindPaths:
		return kindPathItem
	case kindPathItem, kindOperation:
		switch {
		case name == "parameters":
			return kindParameter // a list of parameters
		case name == "responses" && k == kindOperation:
			return kindResponseMap
		case isMethod(name) && k == kindPathItem:
			return kindOperation
		}
	default:
		// opaque, or an unknown keyword of a known kind
	}

	return kindOpaque
}

func classifyUnknown(name string) kind {
	switch name {
	case "definitions":
		return kindSchemaMap
	case "parameters":
		return kindParameterMap
	case "responses":
		return kindResponseMap
	case "paths":
		return kindPaths
	case "properties":
		return kindProperties
	case "schema":
		return kindSchema
	case "example", "examples", "default", "enum":
		return kindOpaque
	}
	if isMethod(name) {
		return kindOperation
	}

	return kindUnknown
}

func isMethod(name string) bool {
	switch name {
	case "get", "put", "post", "delete", "options", "head", "patch":
		return true
	}

	return false
}

// frame is a mapping the walk is in.
type frame struct {
	depth int  // the depth of the mapping's keys
	kind  kind // the kind of the mapping
	child kind // the kind of the value of the last key
	count int  // the number of properties seen, in a properties mapping
}

// xOrderer is the [transform.Transformer] of [addXOrder].
//
// It holds back the whitespace after each piece, and each comma, until it writes the next piece: dropping an existing
// x-order then drops the whole entry, and the layout around it stays as written.
type xOrderer struct {
	frames []frame

	held     []byte // whitespace read and not written yet
	comma    bool   // a comma read and not written yet
	ourComma bool   // that comma follows an inserted entry

	pending bool // a property name was read: its schema opens next
	order   int  // the x-order of that schema

	dropping bool // the walk is in an x-order entry to drop
	dropped  bool // the value of that entry was dropped
}

// Piece implements [transform.Transformer].
func (x *xOrderer) Piece(w io.Writer, p transform.Piece) error {
	core := p.Trimmed()
	trail := p.Text[len(core):]

	if x.dropping {
		if x.drop(p, core) {
			x.held = append(x.held[:0], trail...)

			return nil
		}
		x.dropping = false
	}

	switch {
	case p.Role == transform.RoleKey && p.Key:
		return x.key(w, p, core, trail)

	case p.Role == transform.RoleIndicator && string(core) == ",":
		x.comma = true
		x.ourComma = false
		x.held = append(x.held, p.Lead...)
		x.held = append(x.held, trail...)

		return nil

	case p.Role == transform.RoleIndicator && (string(core) == "}" || string(core) == "]"):
		x.comma, x.ourComma = false, false // a trailing comma, or the one before a dropped entry

	case p.Role == transform.RoleIndicator && string(core) == "{" && x.pending:
		// a flow schema: the entry goes right after the brace
		x.pending = false
		if err := x.write(w, p.Lead, core); err != nil {
			return err
		}
		x.held = append(x.held[:0], trail...)
		if _, err := fmt.Fprintf(w, "%q: %d", extensions.Order, x.order); err != nil {
			return err
		}
		x.comma, x.ourComma = true, true

		return nil

	case x.pending && keepsPending(p, core):

	default:
		x.pending = false // the property has a scalar or a null value
	}

	return x.emit(w, p.Lead, core, trail)
}

// key handles a mapping key.
func (x *xOrderer) key(w io.Writer, p transform.Piece, core, trail []byte) error {
	for len(x.frames) > 0 && x.frames[len(x.frames)-1].depth > p.Depth {
		x.frames = x.frames[:len(x.frames)-1]
	}

	lead := p.Lead
	if len(x.frames) == 0 || x.frames[len(x.frames)-1].depth < p.Depth {
		// the first key of a mapping
		k := kindUnknown
		if len(x.frames) > 0 {
			k = x.frames[len(x.frames)-1].child
		}
		x.frames = append(x.frames, frame{depth: p.Depth, kind: k})

		if x.pending && k == kindProperty {
			// a block schema: the entry goes in front of its first key, at the key's column
			if err := x.write(w, lead, fmt.Appendf(nil, "%s: %d", extensions.Order, x.order)); err != nil {
				return err
			}
			lead = nil
			x.held = append(x.held[:0], '\n')
			x.held = append(x.held, strings.Repeat(" ", max(int(p.Token.Position.Column)-1, 0))...)
		}
	}
	x.pending = false

	f := &x.frames[len(x.frames)-1]
	name := p.Token.Value
	f.child = classify(f.kind, name)

	switch {
	case f.kind == kindProperties:
		x.pending = true
		x.order = f.count
		f.count++

	case f.kind == kindProperty && name == extensions.Order:
		x.dropping, x.dropped = true, false
		x.held = x.held[:0]

		return nil
	}

	return x.emit(w, lead, core, trail)
}

// drop reports whether p belongs to the x-order entry being dropped: the ":", the value with its anchor or tag, a
// comment on the same line, and the comma after it.
func (x *xOrderer) drop(p transform.Piece, core []byte) bool {
	switch p.Role {
	case transform.RoleIndicator:
		switch string(core) {
		case ":":
			return !x.dropped
		case ",":
			return x.dropped // the comma before the entry stays held for the next key
		}
	case transform.RoleAnchor, transform.RoleTag:
		return !x.dropped
	case transform.RoleValue:
		if !x.dropped {
			x.dropped = true

			return true
		}
	case transform.RoleComment:
		return x.dropped && !bytes.ContainsAny(x.held, "\r\n") && !bytes.ContainsAny(p.Lead, "\r\n")
	default:
		// a key, or anything else past the entry
	}

	return false
}

// keepsPending reports whether p may stand between a property name and its schema.
func keepsPending(p transform.Piece, core []byte) bool {
	switch p.Role {
	case transform.RoleComment, transform.RoleAnchor, transform.RoleTag:
		return true
	case transform.RoleIndicator:
		return string(core) == ":"
	default:
		return false
	}
}

// emit writes the held comma and whitespace, then lead and core, and holds trail.
func (x *xOrderer) emit(w io.Writer, lead, core, trail []byte) error {
	if err := x.write(w, lead, core); err != nil {
		return err
	}
	x.held = append(x.held[:0], trail...)

	return nil
}

// write writes the held comma and whitespace, then lead and core.
func (x *xOrderer) write(w io.Writer, lead, core []byte) error {
	if x.comma {
		comma := ","
		if x.ourComma && len(x.held) == 0 && len(lead) == 0 {
			comma = ", "
		}
		if _, err := io.WriteString(w, comma); err != nil {
			return err
		}
		x.comma, x.ourComma = false, false
	}
	for _, b := range [][]byte{x.held, lead, core} {
		if _, err := w.Write(b); err != nil {
			return err
		}
	}
	x.held = x.held[:0]

	return nil
}

// flush writes the whitespace held at the end of the document.
func (x *xOrderer) flush(w io.Writer) error {
	_, err := w.Write(x.held)

	return err
}
