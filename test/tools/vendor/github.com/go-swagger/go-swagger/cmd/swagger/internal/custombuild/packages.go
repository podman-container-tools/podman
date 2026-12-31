// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package custombuild

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
)

const (
	registerFormats = "RegisterFormats"
	addFuncs        = "AddFuncs"

	registerFormatsSignature = "func RegisterFormats(registry strfmt.ExtendedRegistry) error"
	addFuncsSignature        = "func AddFuncs(funcs template.FuncMap)"
)

// userPackage holds the fields of go list -json that the builder needs, and the functions that the package exports.
type userPackage struct {
	ImportPath string
	Name       string
	Dir        string
	Module     *goModule
	GoFiles    []string
	CgoFiles   []string

	HasFormats bool `json:"-"`
	HasFuncs   bool `json:"-"`
}

// findPackages locates packages from dir, a directory of the user's module, and checks that the generated code can use them.
func findPackages(ctx context.Context, dir string, patterns []string) ([]userPackage, error) {
	args := []string{"list", "-find", "-json=ImportPath,Name,Dir,Module,GoFiles,CgoFiles", "--"}
	out, err := runGo(ctx, dir, nil, append(args, patterns...)...)
	if err != nil {
		return nil, err
	}
	packages, err := decodeAll[userPackage](out)
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("no package matches %s", strings.Join(patterns, " "))
	}

	for i := range packages {
		if err := packages[i].check(); err != nil {
			return nil, fmt.Errorf("package %s: %w", packages[i].ImportPath, err)
		}
	}

	return packages, nil
}

func (p *userPackage) check() error {
	switch {
	case p.Module == nil:
		return errors.New("it belongs to no module")
	case p.Name == "main":
		return errors.New("it is a main package, which can't be imported: move its functions to another package")
	case slices.Contains(strings.Split(p.ImportPath, "/"), "internal"):
		return errors.New("it is internal, so the new main package can't import it: move it out of the internal directory")
	}

	if err := p.findFunctions(); err != nil {
		return err
	}
	if !p.HasFormats && !p.HasFuncs {
		return fmt.Errorf("it exports none of these functions:\n\t%s\n\t%s", registerFormatsSignature, addFuncsSignature)
	}

	return nil
}

// findFunctions looks for the functions by name. The compiler checks their signatures.
func (p *userPackage) findFunctions() error {
	for _, name := range slices.Concat(p.GoFiles, p.CgoFiles) {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}

		for _, decl := range file.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Recv != nil {
				continue
			}

			switch function.Name.Name {
			case registerFormats:
				p.HasFormats = true
			case addFuncs:
				p.HasFuncs = true
			}
		}
	}

	return nil
}
