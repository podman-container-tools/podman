// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0
//
// The spec sorting follows
// golang.org/x/tools/internal/imports/sortimports.go, itself a copy of go/ast/import.go, which
// carries:
//
//	Copyright 2013 The Go Authors. All rights reserved.
//	Use of this source code is governed by a BSD-style license.

package formatting

import (
	"go/ast"
	"go/token"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// sortImports orders the imports of every import block and removes the duplicates it safely can.
//
// The whole block is one run: a blank line the source left between two imports is not a boundary
// here, so "bytes" written in two groups is one import in the output. gofmt and goimports sort each
// blank-line-separated run on its own and leave that duplicate behind, which the compiler then
// rejects with "bytes redeclared in this block". [groupBreaks] and [spacer] put the blank lines
// back, from the prefixes [WithImportGroups] was given.
//
// It mutates the file and the token.File: every spec takes the position of the first one, so the
// printer lays the block out on consecutive lines. No comment may be left inside the block, which
// [takeComments] sees to. A declaration importing "C" is left alone.
func sortImports(tokFile *token.File, file *ast.File, groups []string, comments *importComments) {
	for i, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.IMPORT {
			break // imports come first, so the first other declaration ends the search
		}

		if len(gen.Specs) == 0 {
			file.Decls = slices.Delete(file.Decls, i, i+1)

			continue
		}

		if !gen.Lparen.IsValid() || declaresCgo(gen) {
			continue // a single import needs no sorting, and cgo reads the comment above "C"
		}

		gen.Specs = sortSpecs(gen.Specs, groups, comments)
		closeGap(tokFile, gen)
	}
}

// closeGap puts the closing parenthesis on the line after the imports.
func closeGap(tokFile *token.File, gen *ast.GenDecl) {
	line := func(pos token.Pos) int { return tokFile.PositionFor(pos, false).Line }

	first := line(gen.Specs[0].Pos())
	for line(gen.Rparen) > first+1 {
		tokFile.MergeLine(first)
	}
}

// mergeImports moves every import declaration into the first one.
//
// A cgo preamble is attached to the import that carries it, so a declaration importing "C" is left
// where it is.
//
// Merging moves the comments around those declarations too: see [importComments.takeStandalone].
func mergeImports(file *ast.File, comments *importComments) {
	decls := importDecls(file)
	if len(decls) <= 1 {
		return
	}

	comments.takeStandalone(file, decls)

	first := decls[0]
	if !first.Lparen.IsValid() {
		// more than one import, so the block needs parentheses, closed before any later comment
		first.Rparen = first.End()
		first.Lparen = first.Pos()
	}

	for _, gen := range decls[1:] {
		first.Specs = append(first.Specs, gen.Specs...)
	}

	file.Decls = slices.DeleteFunc(file.Decls, func(decl ast.Decl) bool {
		gen, ok := decl.(*ast.GenDecl)

		return ok && slices.Contains(decls[1:], gen)
	})
}

func declaresCgo(gen *ast.GenDecl) bool {
	for _, spec := range gen.Specs {
		if specPath(spec) == cgoImport {
			return true
		}
	}

	return false
}

// importGroup reports which group an import path belongs to.
//
// Group 0 is the standard library, group len(groups)+1 is everything the prefixes do not claim, and
// a prefix claims the group at its own index plus one. An import belongs to the first prefix it
// starts with, so a caller passing overlapping prefixes gets the more specific one by passing it
// first.
func importGroup(groups []string, importPath string) int {
	if !isThirdParty(importPath) {
		return 0
	}

	for i, prefix := range groups {
		if strings.HasPrefix(importPath, prefix) || strings.TrimSuffix(prefix, "/") == importPath {
			return i + 1
		}
	}

	return len(groups) + 1
}

// isThirdParty reports whether an import path names something outside the standard library.
//
// The standard library owns every path whose first element holds no dot, which is the same test
// gofmt and goimports apply.
func isThirdParty(importPath string) bool {
	first, _, _ := strings.Cut(importPath, "/")

	return strings.Contains(first, ".")
}

// groupBreaks lists the import paths that open a group, past the first.
//
// The printer lays the sorted block out on consecutive lines, so these are the paths a blank line
// has to precede. [spacer] inserts them while the output is written.
func groupBreaks(file *ast.File, groups []string) []string {
	var breaks []string

	for _, gen := range importDecls(file) {
		previous := -1

		for _, spec := range gen.Specs {
			importPath := specPath(spec)
			group := importGroup(groups, importPath)

			if previous != -1 && group != previous {
				breaks = append(breaks, importPath)
			}

			previous = group
		}
	}

	return breaks
}

// sortSpecs sorts an import block, removes the duplicates and gives every spec the first position.
func sortSpecs(specs []ast.Spec, groups []string, comments *importComments) []ast.Spec {
	if len(specs) <= 1 {
		return specs // a lone import is sorted, and has nothing to collapse against
	}

	start, end := specs[0].Pos(), specs[0].End()

	sort.Stable(byImportSpec{groups: groups, specs: specs})
	specs = dedup(specs, comments)

	for _, s := range specs {
		spec := s.(*ast.ImportSpec)

		if spec.Name != nil {
			spec.Name.NamePos = start
		}

		updateBasicLitPos(spec.Path, start)
		spec.EndPos = end
	}

	return specs
}

// dedup drops a spec that repeats the one before it, now that sorting has made them adjacent.
func dedup(specs []ast.Spec, comments *importComments) []ast.Spec {
	deduped := specs[:0]

	for i, spec := range specs {
		if i == len(specs)-1 || !collapses(spec, specs[i+1]) {
			deduped = append(deduped, spec)

			continue
		}

		comments.merge(specs[i+1].(*ast.ImportSpec), spec.(*ast.ImportSpec))
	}

	return deduped
}

// collapses reports whether two specs import the same path under the same name.
func collapses(previous, next ast.Spec) bool {
	return specPath(next) == specPath(previous) && specName(next) == specName(previous)
}

// updateBasicLitPos moves a literal, keeping its end in step with its start.
//
// ast.BasicLit.ValueEnd arrived in go1.26 and the module still builds on go1.25, so the field is
// reached by reflection. Assign it directly once the go directive moves.
func updateBasicLitPos(lit *ast.BasicLit, pos token.Pos) {
	length := lit.End() - lit.Pos()
	lit.ValuePos = pos

	if end := reflect.ValueOf(lit).Elem().FieldByName("ValueEnd"); end.IsValid() && end.Int() != 0 {
		end.SetInt(int64(pos + length))
	}
}

func specPath(spec ast.Spec) string {
	unquoted, err := strconv.Unquote(spec.(*ast.ImportSpec).Path.Value)
	if err != nil {
		return ""
	}

	return unquoted
}

func specName(spec ast.Spec) string {
	if name := spec.(*ast.ImportSpec).Name; name != nil {
		return name.Name
	}

	return ""
}

type byImportSpec struct {
	groups []string
	specs  []ast.Spec
}

func (x byImportSpec) Len() int      { return len(x.specs) }
func (x byImportSpec) Swap(i, j int) { x.specs[i], x.specs[j] = x.specs[j], x.specs[i] }

func (x byImportSpec) Less(i, j int) bool {
	ipath, jpath := specPath(x.specs[i]), specPath(x.specs[j])

	igroup, jgroup := importGroup(x.groups, ipath), importGroup(x.groups, jpath)
	if igroup != jgroup {
		return igroup < jgroup
	}

	if ipath != jpath {
		return ipath < jpath
	}

	return specName(x.specs[i]) < specName(x.specs[j])
}
