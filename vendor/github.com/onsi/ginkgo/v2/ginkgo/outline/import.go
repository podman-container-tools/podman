// Copyright 2013 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Most of the required functions were available in the
// "golang.org/x/tools/go/ast/astutil" package, but not exported.
// They were copied from https://github.com/golang/tools/blob/2b0845dc783e36ae26d683f4915a5840ef01ab0f/go/ast/astutil/imports.go

package outline

import (
	"go/ast"
	"path"
	"slices"
	"strconv"
	"strings"
)

// packageNamesForImports returns the local names of the requested imported packages.
func packageNamesForImports(f *ast.File, paths ...string) []string {
	var names []string
	for _, spec := range f.Imports {
		importedPath := importPath(spec)
		if !slices.Contains(paths, importedPath) {
			continue
		}
		name := path.Base(importedPath)
		if importedPath == ginkgoImportPath {
			name = "ginkgo"
		}
		if spec.Name != nil {
			name = spec.Name.Name
		}
		switch name {
		case "_":
			continue
		case ".":
			name = ""
		}
		names = append(names, name)
	}
	return names
}

// importsGinkgoModule returns whether f imports any package of the Ginkgo module.
func importsGinkgoModule(f *ast.File) bool {
	for _, spec := range f.Imports {
		importedPath := importPath(spec)
		if importedPath == ginkgoImportPath || strings.HasPrefix(importedPath, ginkgoImportPath+"/") {
			return true
		}
	}
	return false
}

// importPath returns the unquoted import path of s,
// or "" if the path is not properly quoted.
func importPath(s *ast.ImportSpec) string {
	t, err := strconv.Unquote(s.Path.Value)
	if err != nil {
		return ""
	}
	return t
}
