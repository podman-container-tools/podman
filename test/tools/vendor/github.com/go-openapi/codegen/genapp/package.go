// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package genapp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// ErrNoModule is returned when nothing above the output path declares a module, and the path is
// under no GOPATH either.
//
// Generated code lands where the caller says, and that may be outside any module: a fresh directory
// in /tmp, a tree beside a repository rather than inside it. [ModuleRequired] asks the same
// question without treating the answer as a failure.
const ErrNoModule Error = "no module and no GOPATH covers the output path"

// EnclosingModule finds the module dir belongs to.
//
// It returns the module path as go.mod declares it, and the directory that go.mod sits in. The
// search walks up from dir and stops at the first go.mod, so a module nested inside another wins,
// which is how the go command reads the same tree.
//
// It reads go.mod files and nothing else: no go command, no environment, no GOPATH. A directory
// that does not exist yet is not an obstacle, since only its name takes part in the answer.
//
// The walk passes over a go.mod that [os.Stat] cannot reach, and a directory named go.mod, as the
// go command does. A WASI runtime returns EBADF for any path outside its preopened directories, and
// the walk climbs past them. A go.mod that stat finds but that cannot be read stops the walk with an
// error.
//
// It returns [ErrNoModule] when the walk reaches the root of the file system without finding one.
//
// EnclosingModule needs no [GoGenApp], so a generator can ask before it builds one. The method
// [GoGenApp.EnclosingModule] asks for the output path.
func EnclosingModule(dir string) (modulePath, moduleDir string, err error) {
	return enclosingModule(os.Stat, dir)
}

// enclosingModule walks up from dir, calling stat on each go.mod it looks for. See
// [EnclosingModule].
func enclosingModule(stat statFunc, dir string) (modulePath, moduleDir string, err error) {
	start, err := filepath.Abs(dir)
	if err != nil {
		return "", "", fmt.Errorf("cannot resolve the directory %q: %w: %w", dir, err, ErrGenApp)
	}

	for current := start; ; {
		declared, found, err := readModulePath(stat, filepath.Join(current, goModFile))
		if err != nil {
			return "", "", err
		}

		if found {
			return declared, current, nil
		}

		parent := filepath.Dir(current)
		if parent == current {
			return "", "", fmt.Errorf("%w above %q: %w", ErrNoModule, start, ErrGenApp)
		}

		current = parent
	}
}

// EnclosingModule finds the module the output path belongs to, as the package function
// [EnclosingModule] does for a directory.
func (g *GoGenApp) EnclosingModule() (modulePath, moduleDir string, err error) {
	return EnclosingModule(g.outputPath)
}

// PackagePath returns the import path of dir.
//
// It is the module path of the enclosing module followed by the way down to dir, so a generator
// can write the import statements that reach the code it is about to produce:
//
//	module example.com/petstore  declared in /src/petstore/go.mod
//	dir                          /src/petstore/gen/models
//	PackagePath                  example.com/petstore/gen/models
//
// A caller generating into a tree that has no module yet calls [InitModule] first, and
// PackagePath then returns what that declared.
//
// Failing a module, a path under GOPATH/src answers too: the way down from src is the import path
// such a tree has when GO111MODULE is off. Modules are looked for first, since they win wherever
// both apply. This fallback reads GOPATH, or the home directory when GOPATH is unset.
//
// It returns [ErrNoModule] when neither names the path. See [ModuleRequired].
//
// PackagePath needs no [GoGenApp]. The method [GoGenApp.PackagePath] asks for the output path.
func PackagePath(dir string) (string, error) {
	start, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("cannot resolve the directory %q: %w: %w", dir, err, ErrGenApp)
	}

	modulePath, moduleDir, err := EnclosingModule(start)
	if err != nil {
		if !errors.Is(err, ErrNoModule) {
			return "", err
		}

		within, found := gopathPackage(start)
		if !found {
			return "", err
		}

		return checkedImportPath(within)
	}

	within, err := filepath.Rel(moduleDir, start)
	if err != nil {
		return "", fmt.Errorf("%q is not under %q: %w: %w", start, moduleDir, err, ErrGenApp)
	}

	importPath := modulePath
	if within != "." {
		importPath = path.Join(modulePath, filepath.ToSlash(within))
	}

	return checkedImportPath(importPath)
}

// PackagePath returns the import path of the output path, as the package function [PackagePath]
// does for a directory.
func (g *GoGenApp) PackagePath() (string, error) {
	return PackagePath(g.outputPath)
}

// checkedImportPath reports a path the go command would not import.
func checkedImportPath(importPath string) (string, error) {
	if err := module.CheckImportPath(importPath); err != nil {
		return "", fmt.Errorf(
			"%q does not name a package, the output path has a directory go would not import: %w: %w",
			importPath, err, ErrGenApp,
		)
	}

	return importPath, nil
}

// ModuleRequired reports whether dir needs a go.mod of its own.
//
// It is true when nothing above dir declares a module, which is when generated code there could
// not be built until [InitModule] gives it one.
//
// It is false when a module already covers dir. That module may be the one the generator is
// running from, so a caller generating into its own repository gets false and needs no go.mod.
//
// GOPATH does not enter into it, though [PackagePath] falls back to it. A tree under GOPATH/src
// builds only with GO111MODULE off, and go has defaulted the other way since 1.16, so such a tree
// does need a go.mod for the go a caller will be running.
//
// ModuleRequired needs no [GoGenApp]. The method [GoGenApp.ModuleRequired] asks for the output
// path.
func ModuleRequired(dir string) (bool, error) {
	_, _, err := EnclosingModule(dir)

	switch {
	case err == nil:
		return false, nil
	case errors.Is(err, ErrNoModule):
		return true, nil
	default:
		return false, err
	}
}

// ModuleRequired reports whether the output path needs a go.mod of its own, as the package
// function [ModuleRequired] does for a directory.
func (g *GoGenApp) ModuleRequired() (bool, error) {
	return ModuleRequired(g.outputPath)
}

// statFunc is the signature of [os.Stat]. [enclosingModule] takes one so that a test can produce
// the errors a WASI runtime returns, which a regular file system does not produce on demand.
type statFunc func(name string) (fs.FileInfo, error)

// readModulePath reads the module path a go.mod declares.
//
// It reports found as false when stat fails on the path, whatever the error, or finds a directory
// there. The go command's findModuleRoot applies the same rule, and needs it: a WASI runtime
// returns EBADF for a path outside its preopened directories, so a walk from /work/out up to
// /go.mod would otherwise fail before it got there.
//
// Once stat finds a file, a read that fails or a file that declares no module is an error, since
// either one stops the go command too.
func readModulePath(stat statFunc, path string) (modulePath string, found bool, err error) {
	if info, statErr := stat(path); statErr != nil || info.IsDir() {
		return "", false, nil //nolint:nilerr // a go.mod stat cannot reach is no go.mod, as for the go command
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return "", false, fmt.Errorf("cannot read %q: %w: %w", path, err, ErrGenApp)
	}

	declared := modfile.ModulePath(content)
	if strings.TrimSpace(declared) == "" {
		return "", false, fmt.Errorf("%q declares no module: %w", path, ErrGenApp)
	}

	return declared, true, nil
}
