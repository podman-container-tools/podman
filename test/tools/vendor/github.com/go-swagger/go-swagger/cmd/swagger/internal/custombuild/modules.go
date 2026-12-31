// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package custombuild

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// goModule holds the fields of go list -m -json that the builder needs.
type goModule struct {
	Path      string
	Version   string
	Main      bool
	Dir       string
	GoMod     string
	GoVersion string
}

// modules describes the module of the user, or the modules of their workspace.
type modules struct {
	main      []goModule
	workspace string // path of go.work, or empty
	exe       string // ".exe" when the target is Windows
	target    string // such as "linux/amd64"
}

func findModules(ctx context.Context, dir string) (*modules, error) {
	out, err := runGo(ctx, dir, nil, "env", "-json", "GOEXE", "GOWORK", "GOOS", "GOARCH")
	if err != nil {
		return nil, err
	}
	var env struct {
		GOEXE  string `json:"GOEXE"`
		GOWORK string `json:"GOWORK"`
		GOOS   string `json:"GOOS"`
		GOARCH string `json:"GOARCH"`
	}
	if err = json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}

	out, err = runGo(ctx, dir, nil, "list", "-m", "-json")
	if err != nil {
		return nil, err
	}
	main, err := decodeAll[goModule](out)
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	main = slices.DeleteFunc(main, func(m goModule) bool { return m.GoMod == "" })
	if len(main) == 0 {
		return nil, errors.New("no go.mod here: run swagger build in the module that has or requires the package")
	}

	found := &modules{main: main, exe: env.GOEXE, target: env.GOOS + "/" + env.GOARCH}
	if env.GOWORK != "off" {
		found.workspace = env.GOWORK
	}

	return found, nil
}

// goVersion returns the highest go directive of the modules.
func (m *modules) goVersion() string {
	highest := "1.21"
	for _, main := range m.main {
		if version.Compare("go"+main.GoVersion, "go"+highest) > 0 {
			highest = main.GoVersion
		}
	}

	return highest
}

// replacements returns the replace directives of the modules, then of the workspace, which go prefers.
//
// Go ignores the directives of a dependency, and the modules of the user are dependencies of the generated module.
// Relative paths become absolute.
func (m *modules) replacements() (map[module.Version]module.Version, error) {
	replaced := make(map[module.Version]module.Version)
	add := func(file string, directives []*modfile.Replace) {
		for _, directive := range directives {
			target := directive.New
			if target.Version == "" && !filepath.IsAbs(target.Path) {
				target.Path = filepath.Join(filepath.Dir(file), target.Path)
			}
			replaced[directive.Old] = target
		}
	}

	for _, main := range m.main {
		data, err := os.ReadFile(main.GoMod)
		if err != nil {
			return nil, err
		}
		parsed, err := modfile.Parse(main.GoMod, data, nil)
		if err != nil {
			return nil, err
		}
		add(main.GoMod, parsed.Replace)
	}

	if m.workspace != "" {
		data, err := os.ReadFile(m.workspace)
		if err != nil {
			return nil, err
		}
		parsed, err := modfile.ParseWork(m.workspace, data, nil)
		if err != nil {
			return nil, err
		}
		add(m.workspace, parsed.Replace)
	}

	return replaced, nil
}

// sums joins the go.sum files of the user and the one of the go-swagger source, so that go finds the checksums of their
// private modules. A missing file is not an error: go gets the checksums that it needs.
func (m *modules) sums(source string) []byte {
	var files []string
	for _, main := range m.main {
		files = append(files, filepath.Join(filepath.Dir(main.GoMod), "go.sum"))
	}
	if m.workspace != "" {
		files = append(files, m.workspace+".sum")
	}
	if source != "" {
		files = append(files, filepath.Join(source, "go.sum"))
	}

	var joined bytes.Buffer
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		joined.Write(bytes.TrimSpace(data))
		joined.WriteByte('\n')
	}

	return joined.Bytes()
}

// manifest is the content of the generated go.mod.
type manifest struct {
	path     string
	user     *modules
	packages []userPackage

	// for a new swagger
	version string // version of go-swagger
	source  string // or its directory

	// for a plugin
	pinned   []*debug.Module  // dependencies of the running swagger
	excluded []module.Version // newer versions of these
}

func (m manifest) render() ([]byte, error) {
	replaced, err := m.user.replacements()
	if err != nil {
		return nil, err
	}
	required := make(map[string]string)

	for _, pkg := range m.packages {
		required[pkg.Module.Path] = pkg.Module.Version
	}
	for _, main := range m.user.main {
		replace(replaced, main.Path, module.Version{Path: main.Dir})
	}

	if m.version != "" || m.source != "" {
		required[swaggerModule] = m.version
		dropReplace(replaced, swaggerModule)
		if m.source != "" {
			required[swaggerModule] = ""
			replace(replaced, swaggerModule, module.Version{Path: m.source})
		}
	}

	for _, dep := range m.pinned {
		required[dep.Path] = dep.Version
		dropReplace(replaced, dep.Path)
		if dep.Replace == nil {
			continue
		}

		target := module.Version{Path: dep.Replace.Path, Version: dep.Replace.Version}
		if modfile.IsDirectoryPath(target.Path) {
			target.Version = "" // "(devel)" in the build info
		}
		replace(replaced, dep.Path, target)
	}

	return formatGoMod(m.path, m.user.goVersion(), required, replaced, m.excluded)
}

func formatGoMod(
	path, goVersion string,
	required map[string]string,
	replaced map[module.Version]module.Version,
	excluded []module.Version,
) ([]byte, error) {
	file := new(modfile.File)
	if err := file.AddModuleStmt(path); err != nil {
		return nil, err
	}
	if err := file.AddGoStmt(goVersion); err != nil {
		return nil, err
	}
	for path, version := range required {
		if version == "" {
			version = zeroVersion(path)
		}
		file.AddNewRequire(path, version, false)
	}
	for old, target := range replaced {
		if err := file.AddReplace(old.Path, old.Version, target.Path, target.Version); err != nil {
			return nil, err
		}
	}
	for _, version := range excluded {
		if err := file.AddExclude(version.Path, version.Version); err != nil {
			return nil, err
		}
	}
	file.SortBlocks()
	file.Cleanup()

	return file.Format()
}

// replace makes target the only replacement of a module, for all its versions.
func replace(replaced map[module.Version]module.Version, path string, target module.Version) {
	dropReplace(replaced, path)
	replaced[module.Version{Path: path}] = target
}

func dropReplace(replaced map[module.Version]module.Version, path string) {
	for old := range replaced {
		if old.Path == path {
			delete(replaced, old)
		}
	}
}

// zeroVersion returns the version to require for a module that a directory replaces: v0.0.0, or v2.0.0 for a path in /v2.
func zeroVersion(path string) string {
	_, major, _ := module.SplitPathVersion(path)
	if prefix := module.PathMajorPrefix(major); prefix != "" {
		return prefix + ".0.0"
	}

	return "v0.0.0"
}

// runGo runs the go command in dir and returns its output. The error holds what go prints on stderr.
func runGo(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("swagger build needs the go command, which is not in the PATH: see https://go.dev/doc/install")
	}
	if err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s", args[0], err, strings.TrimSpace(stderr.String()))
	}

	return out, nil
}

// decodeAll decodes a sequence of JSON values, as go list prints them.
func decodeAll[T any](data []byte) ([]T, error) {
	var values []T
	decoder := json.NewDecoder(bytes.NewReader(data))
	for {
		var value T
		err := decoder.Decode(&value)
		if errors.Is(err, io.EOF) {
			return values, nil
		}
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
}
