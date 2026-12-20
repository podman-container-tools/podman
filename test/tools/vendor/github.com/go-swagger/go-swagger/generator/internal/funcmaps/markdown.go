// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package funcmaps

import (
	"fmt"
	"strings"
	"text/template"
	"unicode"

	"github.com/go-swagger/go-swagger/generator/internal/language"
)

// Kinds of link targets in the generated markdown, as passed to mdTitle and mdAnchor.
const (
	mdModel     = "model"     // a model or an inlined model: name is its go type name
	mdOperation = "operation" // an operation: name is its operation name
	mdResponse  = "response"  // a response of an operation: name is the operation name, then the status code
	mdSchema    = "schema"    // the schema of a response: name is the operation name, then the status code
)

// Values of the --markdown-anchors option.
const (
	MarkdownAnchorsGitHub     = "github"
	MarkdownAnchorsAttributes = "attributes"
)

// MarkdownFuncMap returns the functions that build the link targets of the generated markdown, for anchors
// [MarkdownAnchorsGitHub] or [MarkdownAnchorsAttributes]. [DefaultFuncMap] holds them for github.
//
// mdTitle builds the heading text of a target, and mdAnchor its id: the slug of that text. A link and its target
// therefore agree, and the id is the same in both modes:
//
//	### {{ mdTitle "model" "Pet" }}        → ### Model: Pet                 (github)
//	### Pet {#{{ mdAnchor "model" "Pet" }}} → ### Pet {#model-pet}          (attributes)
//	[Pet](#{{ mdAnchor "model" "Pet" }})   → [Pet](#model-pet)
//
// The name of a response or a schema has two parts: the operation name, then the status code or "default".
// mdAnchors returns anchors, for the templates to choose a heading layout.
func MarkdownFuncMap(lang *language.Options, anchors string) template.FuncMap {
	mangler := lang.Mangler

	title := func(kind string, parts ...any) (string, error) {
		name, code, err := mdParts(kind, parts)
		if err != nil {
			return "", err
		}

		switch kind {
		case mdModel:
			return "Model: " + name, nil
		case mdOperation:
			return "Operation: " + mangler.ExportedName(name), nil
		case mdResponse:
			return mangler.ExportedName(name) + " " + code, nil
		default: // mdSchema
			return mangler.ExportedName(name) + " " + code + " schema", nil
		}
	}

	anchor := func(kind string, parts ...any) (string, error) {
		t, err := title(kind, parts...)
		if err != nil {
			return "", err
		}

		return Slugify(t), nil
	}

	return template.FuncMap{
		"slugify":   Slugify,
		"mdTitle":   title,
		"mdAnchor":  anchor,
		"mdAnchors": func() string { return anchors },
	}
}

// mdParts checks the parts of a target's name against its kind: a name, then a status code for a response or a
// schema.
func mdParts(kind string, parts []any) (name, code string, err error) {
	const withCode = 2 // a response or a schema: the operation name, then the status code

	want := 1
	switch kind {
	case mdModel, mdOperation:
	case mdResponse, mdSchema:
		want = withCode
	default:
		return "", "", fmt.Errorf("unknown markdown target %q", kind)
	}

	if len(parts) != want {
		return "", "", fmt.Errorf("a markdown %s target takes %d name part(s), got %d: %v", kind, want, len(parts), parts)
	}

	name = fmt.Sprint(parts[0])
	if want == withCode {
		code = fmt.Sprint(parts[1])
	}

	return name, code, nil
}

// Slugify returns the id GitHub derives from the text of a heading, as github-slugger does: it lowercases the text,
// keeps letters, combining marks, decimal digits, "_", "-" and spaces, drops every other rune, then turns each space
// into "-". GitLab and Hugo (autoHeadingIDType: github) derive the same id.
//
// It does not add the "-1", "-2" suffixes renderers give to repeated headings: the templates never repeat the heading
// of a link target.
func Slugify(text string) string {
	var b strings.Builder
	b.Grow(len(text))

	for _, r := range strings.ToLower(text) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-', unicode.IsLetter(r), unicode.IsMark(r), unicode.IsDigit(r), unicode.Is(unicode.Pc, r):
			b.WriteRune(r)
		}
	}

	return b.String()
}
