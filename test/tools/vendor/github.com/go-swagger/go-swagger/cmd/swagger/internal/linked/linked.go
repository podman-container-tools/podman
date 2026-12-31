// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package linked holds the packages that swagger build linked into the running binary.
//
// The main package calls [Set] once, before it runs a command. An official binary has none.
package linked

import (
	"fmt"
	"slices"
	"text/template"

	"github.com/go-openapi/strfmt"
)

// Package is a Go package with formats, template functions, or both.
type Package struct {
	// Path is the import path.
	Path string

	// RegisterFormats adds the formats of the package to a registry. It may be nil.
	RegisterFormats func(strfmt.ExtendedRegistry) error

	// AddFuncs adds the template functions of the package to a map. It may be nil.
	AddFuncs func(template.FuncMap)
}

var packages []Package

// Set replaces the linked packages. It must not run at the same time as a command.
func Set(pkgs ...Package) {
	packages = slices.Clone(pkgs)
}

// Packages returns the linked packages, in the order of the command line of swagger build.
func Packages() []Package {
	return slices.Clone(packages)
}

// Formats returns the functions that register the formats. Their errors name the package.
func Formats() []func(strfmt.ExtendedRegistry) error {
	var formats []func(strfmt.ExtendedRegistry) error
	for _, pkg := range packages {
		if pkg.RegisterFormats == nil {
			continue
		}

		formats = append(formats, func(registry strfmt.ExtendedRegistry) error {
			if err := pkg.RegisterFormats(registry); err != nil {
				return fmt.Errorf("package %s: %w", pkg.Path, err)
			}

			return nil
		})
	}

	return formats
}

// Funcs returns the functions that add template functions.
func Funcs() []func(template.FuncMap) {
	var funcs []func(template.FuncMap)
	for _, pkg := range packages {
		if pkg.AddFuncs != nil {
			funcs = append(funcs, pkg.AddFuncs)
		}
	}

	return funcs
}
