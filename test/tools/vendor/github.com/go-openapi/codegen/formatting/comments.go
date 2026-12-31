// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package formatting

import (
	"go/ast"
	"go/token"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// commentDirective matches the text of a // comment that a tool reads, with the slashes removed.
//
// The list follows rxCommentDirective in mvdan.cc/gofumpt.
var commentDirective = regexp.MustCompile(
	`^(?:[a-z0-9-]+:[a-z0-9]|export |extern |line |no(?:inspection|lint)\b|#nosec\b|NOSONAR\b|sys(?:nb)?\b)`,
)

// importComments holds the comments taken off the imports, until [spacer] writes them back.
//
// [go/printer] places a comment by its position, so a comment left in the tree drifts to another
// import as soon as the block is sorted. The tree is sorted and printed without them instead.
type importComments struct {
	bySpec map[*ast.ImportSpec]specComments
}

// specComments holds the comments of one import, each ready to print on the import's line.
type specComments struct {
	beside []string // written on the same line as the import
	above  []string // written on the lines just above it
}

// importKey identifies an import line in the printed output.
type importKey struct {
	name string // the alias as written, "" for a bare import
	path string
}

// takeComments removes every comment written inside a parenthesized import block from the file.
//
// It keeps the ones that belong to an import, above it or on its line, and drops the others. A
// declaration importing "C" keeps all its comments in place, because cgo compiles the one above "C".
func takeComments(file *ast.File) *importComments {
	comments := &importComments{bySpec: make(map[*ast.ImportSpec]specComments)}
	if len(file.Comments) == 0 {
		return comments
	}

	for _, gen := range importDecls(file) {
		if !gen.Lparen.IsValid() {
			continue // mergeImports takes these, if the import moves into a block
		}

		for _, spec := range gen.Specs {
			comments.take(spec.(*ast.ImportSpec), nil)
		}

		file.Comments = slices.DeleteFunc(file.Comments, func(group *ast.CommentGroup) bool {
			return group.Pos() > gen.Lparen && group.End() <= gen.Rparen
		})
	}

	return comments
}

// importDecls lists the import declarations, apart from the ones importing "C".
func importDecls(file *ast.File) []*ast.GenDecl {
	var decls []*ast.GenDecl

	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.IMPORT {
			break // imports come first, so the first other declaration ends the search
		}

		if !declaresCgo(gen) {
			decls = append(decls, gen)
		}
	}

	return decls
}

// take moves the comments of one import out of the tree. The caller removes them from the file.
//
// doc holds the comment above the declaration, for an import written without parentheses.
func (c *importComments) take(spec *ast.ImportSpec, doc *ast.CommentGroup) {
	if doc == nil {
		doc = spec.Doc
	}

	taken := specComments{beside: besideTexts(spec.Comment), above: aboveTexts(doc)}
	spec.Doc, spec.Comment = nil, nil

	if len(taken.beside)+len(taken.above) > 0 {
		c.bySpec[spec] = taken
	}
}

// takeStandalone moves the comments around the declarations that [mergeImports] is about to merge.
//
// An import written without parentheses takes the comment above it onto its line. The comment above
// a later block is dropped with the block. A comment holding a //go: directive stays where it is:
// //go:generate works only at the start of a line.
func (c *importComments) takeStandalone(file *ast.File, decls []*ast.GenDecl) {
	if len(file.Comments) == 0 {
		return
	}

	for i, gen := range decls {
		doc := gen.Doc
		if hasGoDirective(doc) {
			doc = nil
		}

		if gen.Lparen.IsValid() {
			if i > 0 {
				removeComments(file, doc)
			}

			continue // the comment above the first block stays there
		}

		if doc != nil {
			gen.Doc = nil
		}

		for _, s := range gen.Specs {
			spec := s.(*ast.ImportSpec)
			beside := spec.Comment
			c.take(spec, doc)
			removeComments(file, doc, beside)
		}
	}
}

// merge adds the comments of a duplicate import to the import that stays, each text once.
func (c *importComments) merge(kept, dropped *ast.ImportSpec) {
	from, ok := c.bySpec[dropped]
	if !ok {
		return
	}

	// the dropped import comes first in the source
	to := c.bySpec[kept]
	c.bySpec[kept] = specComments{
		beside: append(from.beside, to.beside...),
		above:  append(from.above, to.above...),
	}

	delete(c.bySpec, dropped)
}

// lines returns the comment to print on each import line.
//
// The key is the alias and the path, so call it once the aliases are final and the duplicates gone.
func (c *importComments) lines(goFumpt bool) map[importKey]string {
	if len(c.bySpec) == 0 {
		return nil
	}

	lines := make(map[importKey]string, len(c.bySpec))
	for spec, taken := range c.bySpec {
		lines[importKey{name: specName(spec), path: specPath(spec)}] = taken.line(goFumpt)
	}

	return lines
}

// line joins the comments into one, directives first: golangci-lint ignores a //nolint that does not
// open the comment.
func (s specComments) line(goFumpt bool) string {
	texts := make([]string, 0, len(s.beside)+len(s.above))

	for _, text := range slices.Concat(s.beside, s.above) {
		if goFumpt {
			text = spaced(text)
		}

		if !slices.Contains(texts, text) {
			texts = append(texts, text)
		}
	}

	slices.SortStableFunc(texts, func(a, b string) int {
		switch {
		case isDirective(a) == isDirective(b):
			return 0
		case isDirective(a):
			return -1
		default:
			return 1
		}
	})

	return strings.Join(texts, " ")
}

// besideTexts returns the comments written on an import's line, unchanged unless one spans lines.
func besideTexts(group *ast.CommentGroup) []string {
	if group == nil {
		return nil
	}

	for _, comment := range group.List {
		if strings.Contains(comment.Text, "\n") {
			return aboveTexts(group)
		}
	}

	texts := make([]string, 0, len(group.List))
	for _, comment := range group.List {
		texts = append(texts, comment.Text)
	}

	return []string{strings.Join(texts, " ")}
}

// aboveTexts joins the lines of a comment group into one // comment, and keeps each directive apart.
func aboveTexts(group *ast.CommentGroup) []string {
	if group == nil {
		return nil
	}

	var texts, words []string

	for _, comment := range group.List {
		if isDirective(comment.Text) {
			texts = append(texts, strings.TrimSpace(comment.Text))

			continue
		}

		words = append(words, commentWords(comment.Text)...)
	}

	if len(words) > 0 {
		texts = append(texts, "// "+strings.Join(words, " "))
	}

	return texts
}

// commentWords splits a comment into words, without its markers or the * that opens a block's lines.
func commentWords(text string) []string {
	if body, ok := strings.CutPrefix(text, "//"); ok {
		return strings.Fields(body)
	}

	var words []string

	body := strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
	for line := range strings.Lines(body) {
		words = append(words, strings.Fields(strings.TrimLeft(strings.TrimSpace(line), "*"))...)
	}

	return words
}

func isDirective(text string) bool {
	body, ok := strings.CutPrefix(text, "//")

	return ok && commentDirective.MatchString(body)
}

// spaced writes //text as // text, as gofumpt does. gofumpt never sees these comments: they are out
// of the tree while its rules run.
func spaced(text string) string {
	body, ok := strings.CutPrefix(text, "//")
	if !ok || isDirective(text) {
		return text
	}

	if first, _ := utf8.DecodeRuneInString(body); !unicode.IsLetter(first) && !unicode.IsNumber(first) {
		return text
	}

	return "// " + body
}

func hasGoDirective(group *ast.CommentGroup) bool {
	return group != nil && slices.ContainsFunc(group.List, func(comment *ast.Comment) bool {
		return strings.HasPrefix(comment.Text, "//go:")
	})
}

// removeComments deletes comment groups from the file. A nil group is ignored.
func removeComments(file *ast.File, groups ...*ast.CommentGroup) {
	file.Comments = slices.DeleteFunc(file.Comments, func(group *ast.CommentGroup) bool {
		return slices.Contains(groups, group)
	})
}
