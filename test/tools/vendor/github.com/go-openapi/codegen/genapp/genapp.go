// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package genapp

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/go-openapi/swag/pools/shared"

	"github.com/go-openapi/codegen/formatting"
	repo "github.com/go-openapi/codegen/templates-repo"
)

// defaultDirMode and defaultFileMode set the mode of a generated tree, before the umask: readable
// by everyone, writable by the owner.
const (
	defaultDirMode  fs.FileMode = 0o755
	defaultFileMode fs.FileMode = 0o644
)

// modes holds the modes a [GoGenApp] creates directories and files with. See [WithDirMode] and
// [WithFileMode].
type modes struct {
	dir  fs.FileMode
	file fs.FileMode
}

// defaultModes returns the modes used when no option sets them.
func defaultModes() modes {
	return modes{dir: defaultDirMode, file: defaultFileMode}
}

// GoGenApp renders templates into formatted Go.
//
// It holds a templates repository and the formatting settings, and does the same three things for
// every file a generator produces: execute a template, format what it produced, write it.
type GoGenApp struct {
	options
}

// New builds a [GoGenApp] rendering from the repository [WithTemplates] gives it.
//
// It returns an error when no repository was given. Everything a repository is made of — its
// sources, its funcmap, the roots it is scoped to — is settled by
// [github.com/go-openapi/codegen/templates-repo.New], and a repository that would not build has
// already reported why by the time it reaches here.
func New(opts ...Option) (*GoGenApp, error) {
	o := applyWithDefaults(opts)

	if o.templates == nil {
		return nil, fmt.Errorf("a templates repository is required, see WithTemplates: %w", ErrGenApp)
	}

	return &GoGenApp{options: o}, nil
}

// Templates returns the repository the app renders from, for a caller wanting to document, audit or
// derive it.
func (g *GoGenApp) Templates() *repo.Repository {
	return g.templates
}

// Render executes a template and writes the formatted result to w.
//
// The repository knows each template by a name derived from its asset path; see
// [github.com/go-openapi/codegen/templates-repo].
//
// Render formats unless [WithSkipFormat] is set, or [Unformatted] is passed. It has no target name,
// so [WithSkipFormatFunc] does not apply. It ignores [KeepExisting]. Use [GoGenApp.RenderFile],
// which decides by target name, for a generator writing Go and other things side by side.
//
// A template rendering Go that does not parse leaves w untouched: the formatter reads the whole
// source before it writes anything.
func (g *GoGenApp) Render(w io.Writer, name string, data any, opts ...FileOption) error {
	unformatted := g.skipFormat || applyFileOptions(opts).unformatted

	formatOptions, err := g.fileFormatOptions(unformatted)
	if err != nil {
		return err
	}

	rendered := shared.BorrowBuffer()
	defer shared.RedeemBuffer(rendered)

	if err := g.execute(rendered, name, data); err != nil {
		return err
	}

	if unformatted {
		if _, err := w.Write(rendered.Bytes()); err != nil {
			return fmt.Errorf("cannot write rendered %q: %w: %w", name, err, ErrGenApp)
		}

		return nil
	}

	return g.format(w, name, rendered, formatOptions)
}

// RenderFile executes a template and writes the result to target, under the output path.
//
// It creates the directories the target needs. A target ending in ".go" is formatted; anything else
// is written as rendered. See [WithSkipFormatFunc] and [WithSkipFormat], and [Unformatted] to skip
// formatting for one call.
//
// The file appears whole or not at all: RenderFile writes beside the target and renames over it, so
// a template that fails to render or to format leaves whatever was there untouched, and a write
// that fails halfway leaves no half-written target.
//
// When the formatter rejects what a template rendered, the unformatted output is kept beside the
// target, named for it with a ".unformatted" suffix, and the error names the file. A parse error
// reports a line and a column, and reading them means reading the source they came from; that
// source would otherwise be gone.
func (g *GoGenApp) RenderFile(target, name string, data any, opts ...FileOption) error {
	cleaned, err := checkedTarget(target)
	if err != nil {
		return err
	}

	file := applyFileOptions(opts)
	if err := g.checkKept(target, cleaned, file); err != nil {
		return err
	}

	file.unformatted = file.unformatted || g.skipsFormat(cleaned)

	formatOptions, err := g.fileFormatOptions(file.unformatted)
	if err != nil {
		return err
	}

	rendered := shared.BorrowBuffer()
	defer shared.RedeemBuffer(rendered)

	if err := g.execute(rendered, name, data); err != nil {
		return err
	}

	root, down, err := g.openRoot()
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	written := destination{
		root:      root,
		rel:       filepath.Join(down, filepath.FromSlash(cleaned)),
		target:    target,
		displayed: filepath.Join(g.outputPath, filepath.FromSlash(cleaned)),
	}

	if dir := written.dir(); dir != "." {
		if err := root.MkdirAll(dir, g.modes.dir); err != nil {
			return fmt.Errorf("cannot create the directory for %q: %w: %w", target, err, ErrGenApp)
		}
	}

	return g.writeFile(written, name, rendered, file, formatOptions)
}

// RenderBytes executes a template and returns what [GoGenApp.RenderFile] would write to target,
// without writing anything.
//
// It applies the same rules as RenderFile: the same checks on target, so a target RenderFile
// rejects is rejected here too, and the same choice to format, by target name, [WithSkipFormat],
// [WithSkipFormatFunc] and [Unformatted]. The imports reporters run for a formatted file, as they
// do for RenderFile. Nothing touches the disk, so the output path and [WithRoot] play no part.
//
// Use it to compare what a generator would produce with what is on disk, as go-swagger's verify
// command does, or to test a template.
//
// When the formatter rejects what a template rendered, RenderBytes returns the error and no bytes.
// There is no file to keep the unformatted output beside: use [Unformatted] to get it.
func (g *GoGenApp) RenderBytes(target, name string, data any, opts ...FileOption) ([]byte, error) {
	cleaned, err := checkedTarget(target)
	if err != nil {
		return nil, err
	}

	file := applyFileOptions(opts)
	if err := g.checkKept(target, cleaned, file); err != nil {
		return nil, err
	}

	unformatted := file.unformatted || g.skipsFormat(cleaned)

	formatOptions, err := g.fileFormatOptions(unformatted)
	if err != nil {
		return nil, err
	}

	rendered := shared.BorrowBuffer()
	defer shared.RedeemBuffer(rendered)

	if err := g.execute(rendered, name, data); err != nil {
		return nil, err
	}

	if unformatted {
		return bytes.Clone(rendered.Bytes()), nil
	}

	formatted := shared.BorrowBuffer()
	defer shared.RedeemBuffer(formatted)

	if err := g.format(formatted, name, rendered, formatOptions); err != nil {
		return nil, fmt.Errorf("cannot render %q: %w", target, err)
	}

	return bytes.Clone(formatted.Bytes()), nil
}

// execute renders one template into the buffer it is given.
//
// The buffer comes from the shared pool rather than the [GoGenApp], which holds no state so that
// [GoGenApp.Render] and [GoGenApp.RenderFile] may run concurrently.
//
// [github.com/go-openapi/swag/pools/shared.RedeemBuffer] drops a buffer grown past 64 KiB instead
// of recycling it, so a generator that emits one enormous file does not park an enormous buffer in
// a pool the whole process shares. A file that size costs an allocation; the ones a generator
// usually writes run a couple of kilobytes and are recycled.
func (g *GoGenApp) execute(into *bytes.Buffer, name string, data any) error {
	tpl, err := g.templates.Get(name)
	if err != nil {
		return fmt.Errorf("no template %q: %w: %w", name, err, ErrGenApp)
	}

	if err := tpl.Execute(into, data); err != nil {
		return fmt.Errorf("cannot render template %q: %w: %w", name, err, ErrGenApp)
	}

	return nil
}

// format runs the formatter over what a template rendered.
// unformattedSuffix names the file a failed format leaves behind.
const unformattedSuffix = ".unformatted"

// dumpUnformatted keeps what a template rendered, so a parse error can be read against its source.
//
// The formatter may have printed part of a file before it failed, so the file is truncated and
// written again from the rendered bytes, then moved off the temporary name to path plus
// [unformattedSuffix]. The name is visible and predictable on purpose: the file sits beside the
// target it failed to become, and the next run over that target replaces it rather than adding
// another.
//
// The returned error carries the formatting failure and adds the path. It attaches no second
// [ErrGenApp]: the cause already carries one.
func dumpUnformatted(d destination, file *os.File, temporary string, rendered *bytes.Buffer, cause error) error {
	dumped := d.sibling(unformattedSuffix)

	written := func() error {
		if err := file.Truncate(0); err != nil {
			return err
		}

		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}

		if _, err := file.Write(rendered.Bytes()); err != nil {
			return err
		}

		if err := file.Close(); err != nil {
			return err
		}

		return commit(dumped, temporary)
	}()

	if written != nil {
		return fmt.Errorf(
			"could not keep the unformatted output at %q (%w): %w", dumped.displayed, written, cause,
		)
	}

	return fmt.Errorf("the unformatted output is kept at %q: %w", dumped.displayed, cause)
}

// format writes the formatted render, then passes the imports report to every reporter set by
// [WithImportsReporter].
//
// The formatter keeps every import it cannot name. The report lists their paths, ready for
// [github.com/go-openapi/codegen/formatting/resolve].
func (g *GoGenApp) format(w io.Writer, name string, rendered *bytes.Buffer, formatOptions []formatting.Option) error {
	report, err := formatting.Format(w, rendered, formatOptions...)
	if err != nil {
		return fmt.Errorf("template %q rendered Go that does not format: %w: %w", name, err, ErrGenApp)
	}

	for _, reportImports := range g.importsReporters {
		reportImports(name, report)
	}

	return nil
}

// writeFile writes the target through a temporary file in the same directory, then renames.
//
// file.unformatted holds the choice of [GoGenApp.RenderFile]: the call, [WithSkipFormat] or [WithSkipFormatFunc].
func (g *GoGenApp) writeFile(
	d destination, name string, rendered *bytes.Buffer, file fileOptions, formatOptions []formatting.Option,
) (err error) {
	temporary, temporaryRel, err := createTemp(d.root, d.dir(), filepath.Base(d.rel), g.modes.file)
	if err != nil {
		return fmt.Errorf("cannot create a temporary file for %q: %w: %w", d.target, err, ErrGenApp)
	}

	keep := false

	defer func() {
		if err == nil || keep {
			return
		}

		_ = temporary.Close()
		_ = d.root.Remove(temporaryRel)
	}()

	if file.unformatted {
		if _, err = temporary.Write(rendered.Bytes()); err != nil {
			return fmt.Errorf("cannot write %q: %w: %w", d.target, err, ErrGenApp)
		}
	} else if formatErr := g.format(temporary, name, rendered, formatOptions); formatErr != nil {
		keep = true
		err = dumpUnformatted(d, temporary, temporaryRel, rendered, formatErr)

		return err
	}

	if err = temporary.Close(); err != nil {
		return fmt.Errorf("cannot close %q: %w: %w", d.target, err, ErrGenApp)
	}

	if file.keepExisting {
		return commitIfAbsent(d, temporaryRel, d.root.Link)
	}

	return commit(d, temporaryRel)
}

// fileFormatOptions returns the options to format one file with: those of [WithFormatOptions], then
// the group of [WithPackageImportGroup]. It returns nil for a file left unformatted.
//
// The package path is resolved for each file, so the app keeps no state between calls. It costs a
// walk up the directories for a go.mod, about 26 µs for a target three levels below it.
func (g *GoGenApp) fileFormatOptions(unformatted bool) ([]formatting.Option, error) {
	if unformatted {
		return nil, nil
	}

	if !g.packageGroup {
		return g.formatOptions, nil
	}

	packagePath, err := g.PackagePath()
	if err != nil {
		return nil, fmt.Errorf("cannot group the imports of the output path %q: %w", g.outputPath, err)
	}

	// clipped, so that concurrent calls never append to a shared backing array
	return append(slices.Clip(g.formatOptions), formatting.WithImportGroups(packagePath)), nil
}
