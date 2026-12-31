// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package genapp

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

type (
	// ModOption configures the go.mod that [InitModule] writes, or the changes [EditModule] makes to one.
	ModOption func(modOptions) modOptions

	modOptions struct {
		modulePath string
		goVersion  string
		toolchain  string
		requires   []requirement
		replaces   []replacement
		replace    bool
	}
)

type requirement struct {
	path     string
	version  string
	indirect bool
}

type replacement struct {
	oldPath    string
	newPath    string
	newVersion string
}

// WithModulePath names the module, as the argument to "go mod init" does.
//
// The path is cleaned and slash-separated, and it is checked as an import path, as "go mod init" checks
// it. A path such as "petstore", with no dot in its first element, is accepted: "go mod init" takes it,
// though "go get" cannot download such a module.
func WithModulePath(pth string) ModOption {
	return func(o modOptions) modOptions {
		o.modulePath = path.Clean(filepath.ToSlash(pth))

		return o
	}
}

// WithGoVersion sets the go directive, as in "1.25.0".
//
// It defaults to the minor release of the Go toolchain that built this program: "1.27" for a
// program built with go1.27.4, where "go mod init" would write "1.27.4". Any 1.27 patch release then
// builds the module. A development build of Go defaults to "1.26".
//
// The default follows the toolchain that built the generator, not the Go installed where the
// generated code builds. Set the version explicitly to the oldest Go release the generated code
// supports.
func WithGoVersion(version string) ModOption {
	return func(o modOptions) modOptions {
		o.goVersion = version

		return o
	}
}

// WithToolchain sets the toolchain directive, as in "go1.25.0", or "default" to pin the module to
// whatever toolchain is installed.
//
// The two directives are spelled differently — "go 1.25.0" carries no prefix, "toolchain go1.25.0"
// does — so a bare version is accepted here and written in the form the directive takes.
//
// There is no default: "go mod init" writes no toolchain line, and the go command adds one when it
// needs a toolchain newer than the one installed. Set it to say which toolchain a generated module
// is meant to build with, whatever is on the machine that generated it.
func WithToolchain(name string) ModOption {
	return func(o modOptions) modOptions {
		if name != "" && name != toolchainDefault && !strings.HasPrefix(name, "go") {
			name = "go" + name
		}

		o.toolchain = name

		return o
	}
}

// WithRequire adds a require directive, as in ("github.com/go-openapi/strfmt", "v0.24.0").
//
// A generated module knows what its templates import, and saying so here means "go mod tidy" has
// versions to start from rather than resolving every import from scratch. Mark a requirement
// indirect when nothing the module itself holds imports it.
func WithRequire(pth, version string, indirect bool) ModOption {
	return func(o modOptions) modOptions {
		o.requires = append(o.requires, requirement{path: pth, version: version, indirect: indirect})

		return o
	}
}

// WithReplace adds a replace directive, as "go mod edit -replace" does: every version of the module
// oldPath comes from newPath.
//
// With an empty newVersion, newPath is a directory: a path starting with "./" or "../", or an
// absolute path. The go command reads a relative directory from the directory of the go.mod:
//
//	genapp.WithReplace("example.com/models", "../models", "")
//
// With a newVersion, newPath is a module path:
//
//	genapp.WithReplace("github.com/go-openapi/strfmt", "github.com/example/strfmt", "v0.24.1")
//
// A second replace of the same oldPath supersedes the first.
func WithReplace(oldPath, newPath, newVersion string) ModOption {
	return func(o modOptions) modOptions {
		o.replaces = append(o.replaces, replacement{oldPath: oldPath, newPath: newPath, newVersion: newVersion})

		return o
	}
}

// WithReplaceExisting overwrites a go.mod that is already there.
//
// Without it [InitModule] leaves an existing file alone and reports [fs.ErrExist], as
// "go mod init" does. [EditModule] ignores it.
func WithReplaceExisting(replace bool) ModOption {
	return func(o modOptions) modOptions {
		o.replace = replace

		return o
	}
}

// toolchainDefault pins a module to the installed toolchain, whatever it is.
const toolchainDefault = "default"

// buildVersion matches the minor release in a [runtime.Version] string: "1.27" in "go1.27.4" or in
// "go1.27rc1". A development build reports something like "devel go1.28-abc123", which it does not
// match.
var buildVersion = regexp.MustCompile(`^go(\d+\.\d+)`)

// fallbackGoVersion is the go directive written when the building toolchain reports no release.
const fallbackGoVersion = "1.26"

// defaultGoVersion returns the go directive to write when a caller names none.
func defaultGoVersion() string { return goVersionOf(runtime.Version()) }

// goVersionOf returns the minor release in a [runtime.Version] string, or [fallbackGoVersion].
func goVersionOf(toolchain string) string {
	if matched := buildVersion.FindStringSubmatch(toolchain); matched != nil {
		return matched[1]
	}

	return fallbackGoVersion
}

func applyModWithDefaults(opts []ModOption) (modOptions, error) {
	o := applyModOptions(modOptions{goVersion: defaultGoVersion()}, opts)

	if o.modulePath == "" || o.modulePath == "." {
		return o, fmt.Errorf("a module path is required, see WithModulePath: %w", ErrGenApp)
	}

	return o, o.check()
}

// applyModOptions applies opts over o.
func applyModOptions(o modOptions, opts []ModOption) modOptions {
	for _, apply := range opts {
		o = apply(o)
	}

	return o
}

// check returns an error for the first option set to a value the go command would reject. It skips
// the directives left empty, which [EditModule] leaves unchanged.
func (o modOptions) check() error {
	// module.CheckPath wants a dot in the first element, as a module to download needs. "go mod init"
	// takes any import path, and so does InitModule.
	if o.modulePath != "" {
		if err := module.CheckImportPath(o.modulePath); err != nil {
			return fmt.Errorf("%q is not a module path: %w: %w", o.modulePath, err, ErrGenApp)
		}
	}

	if o.toolchain != "" && !modfile.ToolchainRE.MatchString(o.toolchain) {
		return fmt.Errorf(
			"%q is not a toolchain name, want something like go1.25.0 or %q: %w",
			o.toolchain, toolchainDefault, ErrGenApp,
		)
	}

	if o.goVersion != "" && !modfile.GoVersionRE.MatchString(o.goVersion) {
		return fmt.Errorf("%q is not a go version, want something like 1.25.0: %w", o.goVersion, ErrGenApp)
	}

	// modfile takes a requirement without looking at it, and a version it would not have written
	// reaches the go command as a broken go.mod rather than as an error here.
	for _, required := range o.requires {
		if err := module.Check(required.path, required.version); err != nil {
			return fmt.Errorf(
				"cannot require %q at %q: %w: %w", required.path, required.version, err, ErrGenApp,
			)
		}
	}

	for _, replaced := range o.replaces {
		if err := replaced.check(); err != nil {
			return err
		}
	}

	return nil
}

// check returns an error for a replace directive the go command would reject.
func (r replacement) check() error {
	if err := module.CheckImportPath(r.oldPath); err != nil {
		return fmt.Errorf("cannot replace %q: %w: %w", r.oldPath, err, ErrGenApp)
	}

	if r.newVersion == "" {
		if !modfile.IsDirectoryPath(r.newPath) {
			return fmt.Errorf(
				"cannot replace %q with %q: a replacement with no version is a directory, starting with ./ or ../: %w",
				r.oldPath, r.newPath, ErrGenApp,
			)
		}

		return nil
	}

	if err := module.Check(r.newPath, r.newVersion); err != nil {
		return fmt.Errorf("cannot replace %q with %q at %q: %w: %w", r.oldPath, r.newPath, r.newVersion, err, ErrGenApp)
	}

	return nil
}
