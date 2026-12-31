// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/go-openapi/codegen/genapp"
)

// namingContext exposes a simplified data model applied to path templates.
type namingContext struct {
	Name, CliAppName,
	Package, APIPackage, ServerPackage, ClientPackage, CliPackage, ModelPackage, MainPackage,
	Target string
	Tags    []string
	UseTags bool
	Context any
}

// renderer drives template rendering: it resolves a template's output location, then hands the
// target to the [genapp.GoGenApp] that [GenOpts.Prepare] built, which executes the template, formats
// the result and writes the file.
//
// It embeds *GenOpts to reach the generation options (func map, templates
// repository, language options, sections, target, include flags...).
type renderer struct {
	*GenOpts
}

func newRenderer(g *GenOpts) *renderer {
	return &renderer{GenOpts: g}
}

// low-level API: execute code generation steps for a single file

// write resolves the location of the target, then renders it with [renderer.writeTo].
func (g *renderer) write(t *TemplateOpts, data any) error {
	dir, fname, err := g.location(t, data)
	if err != nil {
		return fmt.Errorf("failed to resolve template location for template %s: %w", t.Name, err)
	}

	return g.writeTo(t, data, dir, fname)
}

// writeTo renders the template of t into dir/fname, with [genapp.GoGenApp].
//
// The file lands under --target: a layout placing it elsewhere fails.
//
// The template's skip_format setting maps to [genapp.Unformatted], and a write-once target
// (SkipExists) to [genapp.KeepExisting]: a kept file counts as not written, and gets a
// [CodeSkippedFile] diagnostic.
//
// With [GenOpts.VerifyFile] set, nothing is written: the callback gets the bytes the run would write.
func (g *renderer) writeTo(t *TemplateOpts, data any, dir, fname string) error {
	target, err := g.relativeTarget(t, dir, fname)
	if err != nil {
		return err
	}

	if !t.SkipFormat && !g.skipImports && g.importPathErr != nil {
		return errTarget(g.Target, g.importPathErr)
	}

	opts := []genapp.FileOption{
		genapp.Unformatted(t.SkipFormat),
		genapp.KeepExisting(t.SkipExists),
	}

	if g.VerifyFile != nil {
		content, verifyErr := g.app.RenderBytes(target, t.templateName(), data, opts...)
		if errors.Is(verifyErr, genapp.ErrKept) {
			g.skipped(t, dir, fname)

			return nil
		}
		if verifyErr != nil {
			return fmt.Errorf("failed to generate %q from template %s: %w", filepath.Join(dir, fname), t.Name, verifyErr)
		}

		g.VerifyFile(filepath.Join(dir, fname), content)

		return nil
	}

	err = g.app.RenderFile(target, t.templateName(), data, opts...)
	if errors.Is(err, genapp.ErrKept) {
		g.skipped(t, dir, fname)

		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to generate %q from template %s: %w", filepath.Join(dir, fname), t.Name, err)
	}

	g.diagnostics.fileWritten()

	return nil
}

// skipped reports the file dir/fname that the template of t writes once, and that exists.
func (g *renderer) skipped(t *TemplateOpts, dir, fname string) {
	g.diagnostics.reportf(SeverityInfo, CodeSkippedFile, "",
		"skipped %q: the file exists, and template %s writes it only once", filepath.Join(dir, fname), t.Name)
}

// relativeTarget returns the path of the file dir/fname relative to --target, which the app writes
// under. It fails when the file lands outside --target.
func (g *renderer) relativeTarget(t *TemplateOpts, dir, fname string) (string, error) {
	outputPath := g.Target
	if outputPath == "" {
		outputPath = "."
	}

	// --target and a path template may differ in being absolute or relative
	absOutput, err := filepath.Abs(outputPath)
	if err != nil {
		return "", fmt.Errorf("could not locate target %q: %w", outputPath, err)
	}

	absFile, err := filepath.Abs(filepath.Join(dir, fname))
	if err != nil {
		return "", fmt.Errorf("could not locate %q: %w", filepath.Join(dir, fname), err)
	}

	target, err := filepath.Rel(absOutput, absFile)
	if err != nil || !filepath.IsLocal(target) {
		return "", fmt.Errorf(
			"the layout places %q from template %s outside the target %q: generated files must stay under --target",
			filepath.Join(dir, fname), t.Name, outputPath)
	}

	return target, nil
}

// location resolves the folder and file name of the generation target.
func (g *renderer) location(t *TemplateOpts, data any) (folder string, fileName string, err error) {
	if t.literalPaths {
		return t.Target, t.FileName, nil
	}

	ctx, err := g.extractContext(data)
	if err != nil {
		return "", "", err
	}

	// resolve path templates from the configuration (implements the naming convention for path templates).
	targetName, fileNameName := t.pathTemplates()

	pthTpl, err := g.templates.Get(targetName) // template that renders the target folder name
	if err != nil {
		return "", "", fmt.Errorf("no target path for section %q: %w", t.Name, err)
	}

	fNameTpl, err := g.templates.Get(fileNameName) // template that renders the targe file name
	if err != nil {
		return "", "", fmt.Errorf("no file name for section %q: %w", t.Name, err)
	}

	var pthBuf bytes.Buffer
	if e := pthTpl.Execute(&pthBuf, ctx); e != nil {
		return "", "", e
	}

	var fNameBuf bytes.Buffer
	if e := fNameTpl.Execute(&fNameBuf, ctx); e != nil {
		return "", "", e
	}

	if g.IsMarkdownSite { // the rules for go file names do not apply, such as no name ending in _test
		return strings.TrimSpace(pthBuf.String()), strings.TrimSpace(fNameBuf.String()), nil
	}

	// a path template is written for a reader: we need to sanitize any leading or trailing blanks leaked by the template.
	return strings.TrimSpace(pthBuf.String()), g.fileName(strings.TrimSpace(fNameBuf.String())), nil
}

// extractContext introspects the data model to be used for codegen, and extract a minimal context
// that is sufficient to resolve the destination folder and file name using path templates.
func (g *renderer) extractContext(data any) (namingContext, error) {
	v := reflect.Indirect(reflect.ValueOf(data))
	fld := v.FieldByName("Name")
	var name string
	if fld.IsValid() {
		name = fld.String()
	}

	fldpack := v.FieldByName("Package")
	pkg := g.APIPackage
	if fldpack.IsValid() {
		pkg = fldpack.String()
	}

	var tags []string
	tagsF := v.FieldByName("Tags")
	if tagsF.IsValid() {
		if tt, ok := reflect.TypeAssert[[]string](tagsF); ok {
			tags = tt
		}
	}

	var useTags bool
	useTagsF := v.FieldByName("UseTags")
	if useTagsF.IsValid() {
		var ok bool
		useTags, ok = reflect.TypeAssert[bool](useTagsF)
		if !ok {
			return namingContext{}, fmt.Errorf("expected UseTags to be bool, but got %T", useTagsF.Interface())
		}
	}

	return namingContext{
		Name:          name,
		CliAppName:    g.CliAppName,
		Package:       pkg,
		APIPackage:    g.APIPackage,
		ServerPackage: g.ServerPackage,
		ClientPackage: g.ClientPackage,
		CliPackage:    g.CliPackage,
		ModelPackage:  g.ModelPackage,
		MainPackage:   g.MainPackage,
		Target:        g.Target,
		Tags:          tags,
		UseTags:       useTags,
		Context:       data,
	}, nil
}

// render executes the code generation template named in a section, against the data of that section.
func (g *renderer) render(t *TemplateOpts, data any) ([]byte, error) {
	templ, err := g.templates.Get(t.templateName())
	if err != nil {
		return nil, fmt.Errorf("no template for section %q: %w", t.Name, err)
	}

	var tBuf bytes.Buffer
	if err := templ.Execute(&tBuf, data); err != nil {
		return nil, fmt.Errorf("template execution failed for template %s: %w", t.Name, err)
	}

	return tBuf.Bytes(), nil
}

func (g *renderer) fileName(in string) string {
	ext := filepath.Ext(in)
	return g.LanguageOpts.Mangler.FileName(strings.TrimSuffix(in, ext)) + ext
}

func (g *renderer) shouldRenderOperations() bool {
	return g.IncludeHandler || g.IncludeParameters || g.IncludeResponses
}

// higher-level API: iterate over all targets in all sections

func (g *renderer) renderApplication(app *GenApp) error {
	for _, tp := range g.Sections.Application {
		templ := tp
		if err := g.write(&templ, app); err != nil {
			return err
		}
	}

	if len(g.Sections.PostModels) > 0 {
		for _, templateToPin := range g.Sections.PostModels {
			templateConfig := templateToPin
			for _, modelToPin := range app.Models {
				modelData := modelToPin
				if err := g.write(&templateConfig, modelData); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func (g *renderer) renderOperationGroup(gg *GenOperationGroup) error {
	if g.shouldRenderOperations() && len(gg.Operations) > 0 {
		g.diagnostics.rendered(&g.diagnostics.packages)
	}

	for _, tp := range g.Sections.OperationGroups {
		templ := tp
		if !g.shouldRenderOperations() {
			continue
		}

		if err := g.write(&templ, gg); err != nil {
			return err
		}
	}

	return nil
}

func (g *renderer) renderOperation(gg *GenOperation) error {
	if g.shouldRenderOperations() && len(g.Sections.Operations) > 0 {
		g.diagnostics.rendered(&g.diagnostics.operations)
	}

	for _, tp := range g.Sections.Operations {
		templ := tp
		if !g.shouldRenderOperations() {
			continue
		}

		if err := g.write(&templ, gg); err != nil {
			return err
		}
	}

	return nil
}

func (g *renderer) renderDefinition(gg *GenDefinition) error {
	if g.IncludeModel && len(g.Sections.Models) > 0 {
		g.diagnostics.rendered(&g.diagnostics.models)
	}

	for _, tp := range g.Sections.Models {
		templ := tp
		if !g.IncludeModel {
			continue
		}

		if err := g.write(&templ, gg); err != nil {
			return err
		}
	}

	return nil
}
