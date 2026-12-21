// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/go-openapi/codegen/genapp"

	"github.com/go-swagger/go-swagger/generator/internal/language"
)

// moduleNameReplacer turns the characters a directory name may hold, but a module path may not, into dashes.
var moduleNameReplacer = strings.NewReplacer(
	"_", "-",
	"\\", "/",
	":", "-",
	" ", "-",
)

// WithInitModule asks for a go.mod in the target directory, declaring the module modulePath.
//
// An empty modulePath lets [GenOpts.Prepare] derive one from the name of the target directory.
// See [GenOpts.InitModule].
func WithInitModule(modulePath string) Option {
	return func(g *GenOpts) {
		g.InitModule = true
		g.ModulePath = modulePath
	}
}

// DefaultModulePath derives a module path from the name of the target directory.
//
// It keeps the last element of the absolute path, with underscores, colons and spaces turned into
// dashes.
func DefaultModulePath(target string) (string, error) {
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("cannot resolve the target %q: %w", target, err)
	}

	return path.Clean(moduleNameReplacer.Replace(filepath.Base(abs))), nil
}

// initModule writes a go.mod in the target directory when [GenOpts.InitModule] is set.
//
// The go.mod declares the module path and a go directive, and requires nothing: run "go mod tidy"
// in the target to resolve the dependencies of the generated code.
//
// When the target already sits in a module, initModule writes nothing and logs the module it found.
// It returns an error instead if [GenOpts.ModulePath] was set, since the caller asked for a module
// of that name and would not get one.
//
// It writes nothing when the options are only seeded, when dumping template data, or when verifying generated files.
func (g *GenOpts) initModule() error {
	if !g.InitModule || g.novalidate || g.DumpData || g.VerifyFile != nil {
		return nil
	}

	modulePath, moduleDir, err := language.EnclosingModule(g.Target)
	switch {
	case err != nil:
		return fmt.Errorf("cannot look for a module enclosing %q: %w", g.Target, err)
	case modulePath != "" && g.ModulePath != "":
		return fmt.Errorf(
			"cannot initialize module %q in %q: the target is already in module %q, declared in %q",
			g.ModulePath, g.Target, modulePath, filepath.Join(moduleDir, "go.mod"),
		)
	case modulePath != "":
		g.diagnostics.reportf(SeverityInfo, CodeModule, "", "target %q is already in module %q, declared in %q: no go.mod written",
			g.Target, modulePath, filepath.Join(moduleDir, "go.mod"),
		)

		return nil
	}

	declared := g.ModulePath
	if declared == "" {
		if declared, err = DefaultModulePath(g.Target); err != nil {
			return err
		}
	}

	if err := genapp.InitModule(g.Target, genapp.WithModulePath(declared)); err != nil {
		return fmt.Errorf("cannot initialize module %q in %q: %w", declared, g.Target, err)
	}

	g.diagnostics.reportf(SeverityInfo, CodeModule, "", "initialized module %q in %q", declared, g.Target)

	return nil
}
