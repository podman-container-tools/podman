// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package genapp

import (
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/go-openapi/codegen/formatting"
	repo "github.com/go-openapi/codegen/templates-repo"
)

type (
	// Option configures a [GoGenApp].
	Option func(options) options

	options struct {
		templates        *repo.Repository
		outputPath       string
		root             string
		formatOptions    []formatting.Option
		packageGroup     bool
		importsReporters []ImportsReporter
		skipFormat       bool
		skipFormatFunc   func(target string) bool
		modes            modes
	}
)

// WithTemplates sets the repository to render from. [New] needs it.
//
// The repository is built by [github.com/go-openapi/codegen/templates-repo.New], which is where the
// sources, the funcmap and the scoping are decided:
//
//	templates, err := repo.New(
//		repo.FromFS(assets, ""),
//		repo.WithFuncMap(golang.FuncMap(mangling.MakeGoMangler())),
//	)
//	if err != nil {
//		return err
//	}
//
//	app, err := genapp.New(genapp.WithTemplates(templates))
func WithTemplates(templates *repo.Repository) Option {
	return func(o options) options {
		o.templates = templates

		return o
	}
}

// WithOutputPath sets where [GoGenApp.RenderFile] writes. Targets are relative to that directory.
func WithOutputPath(path string) Option {
	return func(o options) options {
		o.outputPath = path

		return o
	}
}

// WithRoot confines every file a [GoGenApp] writes to dir.
//
// The output path must sit at or below dir, and dir must exist. The caller declares the root, so
// WithRoot reports a missing one instead of creating it. Nothing outside dir is written, whether a
// target climbs out with "..", names an absolute path, or reaches a symbolic link pointing away.
// [os.Root] checks each link as it walks the path, where a prefix test on the name alone would miss
// a link halfway down.
//
//	app, err := genapp.New(
//		genapp.WithTemplates(templates),
//		genapp.WithOutputPath("./gen/models"),
//		genapp.WithRoot("./gen"),
//	)
//
// Use it when a spec supplies the target names, such as its operation and model names.
//
// Without it, writes still stay under the output path and the checks on a target still run.
// WithRoot widens the boundary past the output path, for a generator writing into several
// directories of one tree.
//
// It covers this package's writes and no more. [GoGenApp.TidyModule] runs the go command, which
// writes go.mod and go.sum itself, and no root reaches into another process. Reads run unconfined
// too: [GoGenApp.PackagePath] and [GoGenApp.EnclosingModule] walk up from the output path looking
// for a go.mod, and that go.mod usually sits above any root worth setting.
//
// [os.Root] confines path resolution and no more. It does not stop traversal of a bind mount, a
// /proc special file or a device file, so point WithRoot at a directory that holds only generated
// output.
func WithRoot(dir string) Option {
	return func(o options) options {
		o.root = dir

		return o
	}
}

// WithFormatOptions configures the formatter.
//
// Grouping, gofumpt and the rest are settled by
// [github.com/go-openapi/codegen/formatting], and this package re-exports none of it:
//
//	genapp.WithFormatOptions(
//		formatting.WithImportGroups("github.com/go-openapi", baseImport),
//	)
func WithFormatOptions(opts ...formatting.Option) Option {
	return func(o options) options {
		o.formatOptions = append(o.formatOptions, opts...)

		return o
	}
}

// WithPackageImportGroup groups the imports of the output path's module after the groups set by
// [WithFormatOptions], as [formatting.WithImportGroups] would with the result of
// [GoGenApp.PackagePath].
//
// The app calls PackagePath for every file it formats, so a go.mod written by [GoGenApp.InitModule]
// after [New] applies to the next file:
//
//	app, err := genapp.New(
//		genapp.WithTemplates(templates),
//		genapp.WithOutputPath("./gen"),
//		genapp.WithFormatOptions(formatting.WithImportGroups("github.com/go-openapi")),
//		genapp.WithPackageImportGroup(true),
//	)
//	if err != nil {
//		return err
//	}
//
//	if err := app.InitModule(genapp.WithModulePath("example.com/petstore")); err != nil {
//		return err
//	}
//
// The imports of a file under "./gen" then come in four groups: the standard library,
// github.com/go-openapi, example.com/petstore, then the rest.
//
// When PackagePath fails, as with [ErrNoModule], a file that the app would format fails with that
// error, before its template runs, and nothing is written. A file left unformatted needs no
// package path.
func WithPackageImportGroup(enabled bool) Option {
	return func(o options) options {
		o.packageGroup = enabled

		return o
	}
}

// ImportsReporter receives the [formatting.ImportsReport] of one formatted file, with the name of
// the template that rendered it. See [WithImportsReporter].
type ImportsReporter func(template string, report *formatting.ImportsReport)

// WithImportsReporter calls each reporter, in order, once for every file the app formats. A file
// written unformatted gets no call: see [WithSkipFormat] and [WithSkipFormatFunc].
//
// Repeating the option adds reporters to the ones already set. Nil reporters are skipped.
//
// Use [ImportSet.Reporter] to gather the imports of a whole run, as a generator does to print the
// packages the generated code needs.
//
// [formatting.Format] keeps an import when it cannot tell which package name the import declares,
// because deleting it could break code that uses that name. The report marks such an import
// [formatting.ImportInDoubt]. Use a reporter to collect them:
//
//	genapp.WithImportsReporter(func(template string, report *formatting.ImportsReport) {
//		if report.HasImportsInDoubt() {
//			log.Printf("%s: %v", template, report.PathsInDoubt())
//		}
//	})
//
// Pass the collected paths to [github.com/go-openapi/codegen/formatting/resolve.Names], then give
// the names back with [WithFormatOptions] and [formatting.WithResolvedImports]. The next run prunes
// those imports exactly. [ExampleWithImportsReporter] runs the whole loop.
//
// A [GoGenApp] may format files from several goroutines at once, and calls the reporters from each
// of them. A reporter that keeps state must lock it, as [ImportSet] does.
func WithImportsReporter(reporters ...ImportsReporter) Option {
	return func(o options) options {
		for _, report := range reporters {
			if report != nil {
				o.importsReporters = append(o.importsReporters, report)
			}
		}

		return o
	}
}

// WithSkipFormat writes every target as the template rendered it.
//
// A template that produces Go which does not parse makes [GoGenApp.RenderFile] fail with nothing
// written, and finding out why means reading the output. Turn this on and the file lands
// unformatted.
func WithSkipFormat(skipped bool) Option {
	return func(o options) options {
		o.skipFormat = skipped

		return o
	}
}

// WithSkipFormatFunc decides which targets [GoGenApp.RenderFile] formats.
//
// The default formats a target whose name ends in ".go" and copies anything else through.
func WithSkipFormatFunc(skip func(target string) bool) Option {
	return func(o options) options {
		o.skipFormatFunc = skip

		return o
	}
}

// skipsFormat reports whether a target is written as rendered.
func (o options) skipsFormat(target string) bool {
	return o.skipFormat || o.skipFormatFunc(target)
}

// applyWithDefaults folds the chain over the zero options, left to right, then settles the one
// default that is not a zero value.
func applyWithDefaults(opts []Option) options {
	var o options

	for _, apply := range opts {
		o = apply(o)
	}

	defaults := defaultModes()
	if o.modes.dir == 0 {
		o.modes.dir = defaults.dir
	}

	if o.modes.file == 0 {
		o.modes.file = defaults.file
	}

	if o.skipFormatFunc == nil {
		o.skipFormatFunc = func(target string) bool {
			return !strings.EqualFold(filepath.Ext(target), ".go")
		}
	}

	return o
}

// WithFileMode sets the mode [GoGenApp.RenderFile] and [GoGenApp.InitModule] create files with.
//
// The default is 0o644. The mode goes through the umask, as for [os.OpenFile], so a umask of 0o022
// leaves 0o644 as is and a umask of 0o077 gives 0o600. Only the permission bits count; zero keeps the
// default.
//
// A file the app replaces gets the mode afresh: the new content goes to a new file, renamed over
// the old one.
func WithFileMode(mode fs.FileMode) Option {
	return func(o options) options {
		o.modes.file = mode.Perm()

		return o
	}
}

// WithDirMode sets the mode the app creates directories with, the output path included.
//
// The default is 0o755. The mode goes through the umask, as for [os.MkdirAll]. A directory that
// exists keeps its mode. Only the permission bits count; zero keeps the default.
func WithDirMode(mode fs.FileMode) Option {
	return func(o options) options {
		o.modes.dir = mode.Perm()

		return o
	}
}
