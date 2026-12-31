// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"strings"

	"github.com/go-openapi/codegen/genapp"

	"github.com/go-swagger/go-swagger/generator/internal/language"
)

// buildApp builds the [genapp.GoGenApp] that renders and writes every file of the run.
//
// Prepare calls it once the target, the templates and the formatting options are settled, before
// [GenOpts.initModule] writes a go.mod with the app. The app holds no state: the goroutines of a
// parallel run share it.
//
// The app collects the imports of the files it formats, for [GenOpts.ImportedPackages].
//
// The app writes under [GenOpts.Target]. go-swagger decides per template whether to format, so the
// app formats every target, whatever its extension, unless the call passes [genapp.Unformatted].
//
// The app groups the imports of the target's own packages with [genapp.WithPackageImportGroup]: it
// resolves the import path of the target for each file it formats, so a go.mod written after
// buildApp applies. A run with skipImports, such as markdown, uses no import path.
func (g *GenOpts) buildApp() error {
	outputPath := g.Target
	if outputPath == "" {
		outputPath = "."
	}

	g.imports = new(genapp.ImportSet)

	app, err := genapp.New(
		genapp.WithTemplates(g.templates),
		genapp.WithOutputPath(outputPath),
		genapp.WithFormatOptions(
			language.GoFormatOptions(language.WithGoFumpt(g.Formatting.GoFumpt.Enabled))...,
		),
		genapp.WithPackageImportGroup(!g.skipImports),
		genapp.WithSkipFormatFunc(func(string) bool { return false }),
		genapp.WithImportsReporter(g.imports.Reporter()),
	)
	if err != nil {
		return err
	}

	g.app = app

	return nil
}

// resolveImportPath resolves the import path of [GenOpts.Target] with [language.Options.BaseImport], for
// [GenOpts.targetImport]. Prepare calls it once [GenOpts.initModule] has written any go.mod.
//
// A failure does not fail Prepare: [renderer.writeTo] returns the error for any file it would format.
func (g *GenOpts) resolveImportPath() {
	g.importPath, g.importPathErr = g.LanguageOpts.BaseImport(g.Target)
}

// targetImport returns the import path of [GenOpts.Target], as Prepare resolved it.
func (g *GenOpts) targetImport() (string, error) {
	return g.importPath, g.importPathErr
}

// ImportedPackages returns the packages the generated code imports from other modules, sorted: the go.mod of the
// target needs them.
//
// It lists the import paths of the files the run formatted, without the standard library and the packages of the
// module that holds the target. A file the run left unformatted (skip_format) or did not write (skip_exists) adds
// nothing. Before [GenOpts.Prepare], it returns nil.
func (g *GenOpts) ImportedPackages() []string {
	if g.imports == nil {
		return nil
	}

	own := g.ownModule()
	paths := g.imports.Paths()
	external := paths[:0]
	for _, pth := range paths {
		if own != "" && (pth == own || strings.HasPrefix(pth, own+"/")) {
			continue
		}

		external = append(external, pth)
	}

	return external
}

// ownModule returns the path of the module that holds the target, or the import path of the target under GOPATH,
// or "" when neither is known.
func (g *GenOpts) ownModule() string {
	if modulePath, _, err := genapp.EnclosingModule(g.Target); err == nil {
		return modulePath
	}

	if g.importPathErr == nil {
		return g.importPath
	}

	return ""
}
