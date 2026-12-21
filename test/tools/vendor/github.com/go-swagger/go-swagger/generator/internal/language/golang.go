// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package language

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"

	"github.com/go-openapi/codegen/formatting"
	"github.com/go-openapi/codegen/formatting/enable/gofumpt"
)

var moduleRe = regexp.MustCompile(`module[ \t]+([^\s]+)`)

// GolangOpts returns [Options] for rendering items as golang code.
func GolangOpts(extraInitialisms ...string) *Options {
	opts := new(Options)
	opts.ReservedWords = []string{
		"break", "default", "func", "interface", "select",
		"case", "defer", "go", "map", "struct",
		"chan", "else", "goto", "package", "switch",
		"const", "fallthrough", "if", "range", "type",
		"continue", "for", "import", "return", "var",
	}
	opts.ExtraInitialisms = extraInitialisms
	opts.formatFunc = defaultGoFormatFunc() // this default may be overridden by [GenOpts]
	opts.fileNameFunc = opts.defaultGoFilenameFunc(goOtherReservedSuffixes())
	opts.dirNameFunc = defaultGoDirnameFunc()
	opts.BaseImportFunc = defaultGoBaseImportErr

	opts.Init()

	return opts
}

// defaultGoFormatFunc formats go code with [formatting.Format].
//
// It never adds an import: a template writes every import its code may need, and the formatter
// drops those the code does not use. Pruning is forced, so a bare import is taken to bind the name
// its path ends with. A template imports a package whose name differs from its path with an alias.
//
// A package may be imported under several names, since x-go-type lets a spec name the import of each
// type. A name bound to two packages fails.
func defaultGoFormatFunc() FormatterFunc {
	return func(_ string, content []byte, fmtOpts ...FormatOption) ([]byte, error) {
		o := FormatOptsWithDefault(fmtOpts)

		opts := []formatting.Option{
			formatting.WithImportGroups(o.LocalPrefixes...),
			formatting.WithForceImportsPruning(),
			formatting.WithPackagesUnderSeveralNames(),
		}
		if o.GoFumpt {
			opts = append(opts, formatting.WithGoFumpt())
		}

		var buf bytes.Buffer
		if _, err := formatting.Format(&buf, content, opts...); err != nil {
			return nil, err
		}

		return buf.Bytes(), nil
	}
}

// ConfigureGoFumpt sets the gofumpt rules [WithGoFumpt] applies.
//
// langVersion is the go version the generated code targets, as in "go1.25". Empty means go1,
// which holds back the rules that need a newer language. extraRules names the rules gofumpt
// leaves off, as its -extra flag does.
//
// The settings hold for the whole program: call it before formatting anything.
func ConfigureGoFumpt(langVersion string, extraRules []string) error {
	opts := []gofumpt.Option{gofumpt.WithLangVersion(langVersion)}
	if len(extraRules) > 0 {
		opts = append(opts, gofumpt.WithExtraRules(extraRules...))
	}

	return gofumpt.Configure(opts...)
}

func (o *Options) defaultGoFilenameFunc(reservedSuffixes map[string]bool) MangleFunc {
	return func(name string) string {
		parts := strings.Split(o.Mangler.FileName(name), "_")
		if reservedSuffixes[parts[len(parts)-1]] {
			parts = append(parts, "swagger")
		}
		return strings.Join(parts, "_")
	}
}

func defaultGoDirnameFunc() MangleFunc {
	return func(name string) string {
		switch name {
		case "vendor", "internal":
			return strings.Join([]string{name, "swagger"}, "_")
		}
		return name
	}
}

// DefaultGoBaseImportErr resolves the Go import path for the given target directory.
//
// It uses the enclosing go.mod. It reads GOPATH, or the home directory when GOPATH is unset, only when no go.mod
// encloses target.
func DefaultGoBaseImportErr(target string) (string, error) {
	return defaultGoBaseImportErr(target)
}

func defaultGoBaseImportErr(target string) (string, error) {
	target = filepath.Clean(target)
	if target == "" {
		target = "."
	}

	targetAbsPath, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("could not evaluate base import path with target %q: %w", target, err)
	}

	targetAbsPathExtended, err := filepath.EvalSymlinks(targetAbsPath)
	if err != nil {
		return "", fmt.Errorf("could not evaluate base import path with target %q (with symlink resolution): %w", targetAbsPath, err)
	}

	mod, goModuleAbsPath, err := tryResolveModule(targetAbsPath)
	switch {
	case err != nil:
		return "", fmt.Errorf("failed to resolve module using go.mod file: %w", err)
	case mod != "":
		relTgt := relPathToRelGoPath(goModuleAbsPath, targetAbsPath)
		if !strings.HasSuffix(mod, relTgt) {
			return filepath.ToSlash(mod + relTgt), nil
		}

		return filepath.ToSlash(mod), nil
	}

	gopath := os.Getenv("GOPATH")
	if gopath == "" {
		homeDir, herr := os.UserHomeDir()
		if herr != nil {
			return "", fmt.Errorf("could not evaluate home dir for current user: %w", herr)
		}

		gopath = filepath.Join(homeDir, "go")
	}

	pth, err := exploreGoPath(gopath, targetAbsPath, targetAbsPathExtended)
	if err != nil {
		return "", err
	}

	if pth == "" {
		return "", errors.New(`target must reside inside a location within $GOPATH/src or be a module: generate with --init-module, or run "go mod init" in the target`)
	}

	return filepath.ToSlash(pth), nil
}

func exploreGoPath(gopath, targetAbsPath, targetAbsPathExtended string) (pth string, err error) {
	for _, gp := range filepath.SplitList(gopath) {
		_, err := os.Stat(filepath.Join(gp, "src")) //nolint:gosec // GOPATH traversal is expected
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}

			return "", err
		}

		gopathExtended, err := filepath.EvalSymlinks(gp)
		if err != nil {
			return "", err
		}

		gopathExtended = filepath.Join(gopathExtended, "src")
		gp = filepath.Join(gp, "src")

		if ok, relativepath := CheckPrefixAndFetchRelativePath(targetAbsPath, gp); ok {
			pth = relativepath
			break
		}

		if ok, relativepath := CheckPrefixAndFetchRelativePath(targetAbsPath, gopathExtended); ok {
			pth = relativepath
			break
		}

		if ok, relativepath := CheckPrefixAndFetchRelativePath(targetAbsPathExtended, gopathExtended); ok {
			pth = relativepath
			break
		}
	}

	return pth, nil
}

// resolveGoModFile opens the first go.mod found walking up from dir.
//
// Like the go command, it skips a go.mod it cannot stat, whatever the reason: a WASI runtime, for one, returns EBADF
// for a path outside its preopened directories. It returns [fs.ErrNotExist] when the walk reaches the root.
func resolveGoModFile(dir string) (*os.File, string, error) {
	goModPath := filepath.Join(dir, "go.mod")
	if info, err := os.Stat(goModPath); err != nil || info.IsDir() {
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, "", fs.ErrNotExist
		}

		return resolveGoModFile(parent)
	}

	f, err := os.Open(goModPath)
	if err != nil {
		return nil, "", err
	}

	return f, dir, nil
}

func relPathToRelGoPath(modAbsPath, absPath string) string {
	if absPath == "." {
		return ""
	}

	path := strings.TrimPrefix(absPath, modAbsPath)
	pathItems := strings.Split(path, string(filepath.Separator))
	return strings.Join(pathItems, "/")
}

// EnclosingModule finds the go.mod that BaseImport reads for dir.
//
// It walks up from the absolute path of dir and returns the module path declared by the first go.mod it finds, and the
// directory holding it. It returns empty strings when no go.mod encloses dir.
func EnclosingModule(dir string) (modulePath, moduleDir string, err error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", fmt.Errorf("could not resolve %q: %w", dir, err)
	}

	return tryResolveModule(abs)
}

func tryResolveModule(baseTargetPath string) (string, string, error) {
	f, goModAbsPath, err := resolveGoModFile(baseTargetPath)
	switch {
	case os.IsNotExist(err):
		return "", "", nil
	case err != nil:
		return "", "", err
	}
	defer func() {
		_ = f.Close()
	}()

	src, err := io.ReadAll(f)
	if err != nil {
		return "", "", err
	}

	match := moduleRe.FindSubmatch(src)
	const matchSubExpression = 2
	if len(match) != matchSubExpression {
		return "", "", nil
	}

	return string(match[1]), goModAbsPath, nil
}

// CheckPrefixAndFetchRelativePath checks if childpath is under parentpath
// and returns the relative path if so.
func CheckPrefixAndFetchRelativePath(childpath string, parentpath string) (bool, string) {
	cp, pp := childpath, parentpath
	if goruntime.GOOS == "windows" {
		cp = strings.ToLower(cp)
		pp = strings.ToLower(pp)
	}

	if strings.HasPrefix(cp, pp) {
		pth, err := filepath.Rel(parentpath, childpath)
		if err != nil {
			return false, ""
		}
		return true, pth
	}

	return false, ""
}

func goOtherReservedSuffixes() map[string]bool {
	return map[string]bool{
		// goos
		"aix":       true,
		"android":   true,
		"darwin":    true,
		"dragonfly": true,
		"freebsd":   true,
		"hurd":      true,
		"illumos":   true,
		"ios":       true,
		"js":        true,
		"linux":     true,
		"nacl":      true,
		"netbsd":    true,
		"openbsd":   true,
		"plan9":     true,
		"solaris":   true,
		"windows":   true,
		"zos":       true,

		// arch
		"386":         true,
		"amd64":       true,
		"amd64p32":    true,
		"arm":         true,
		"armbe":       true,
		"arm64":       true,
		"arm64be":     true,
		"loong64":     true,
		"mips":        true,
		"mipsle":      true,
		"mips64":      true,
		"mips64le":    true,
		"mips64p32":   true,
		"mips64p32le": true,
		"ppc":         true,
		"ppc64":       true,
		"ppc64le":     true,
		"riscv":       true,
		"riscv64":     true,
		"s390":        true,
		"s390x":       true,
		"sparc":       true,
		"sparc64":     true,
		"wasm":        true,

		// other reserved suffixes
		"test": true,
	}
}
