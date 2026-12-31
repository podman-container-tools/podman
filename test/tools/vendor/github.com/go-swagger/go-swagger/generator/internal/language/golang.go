// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package language

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/go-openapi/codegen/formatting"
	"github.com/go-openapi/codegen/formatting/enable/gofumpt"
	"github.com/go-openapi/codegen/genapp"
)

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

// GoFormatOptions returns the [formatting] options that format generated go code, for fmtOpts
// applied on top of [DefaultFormatOpts].
//
// The formatter never adds an import: a template writes every import its code may need, and the
// formatter drops those the code does not use. Pruning is forced, so a bare import is taken to bind
// the name its path ends with. A template imports a package whose name differs from its path with
// an alias.
//
// A package may be imported under several names, since x-go-type lets a spec name the import of each
// type. A name bound to two packages fails.
func GoFormatOptions(fmtOpts ...FormatOption) []formatting.Option {
	o := FormatOptsWithDefault(fmtOpts)

	opts := []formatting.Option{
		formatting.WithImportGroups(o.LocalPrefixes...),
		formatting.WithForceImportsPruning(),
		formatting.WithPackagesUnderSeveralNames(),
	}
	if o.GoFumpt {
		opts = append(opts, formatting.WithGoFumpt())
	}

	return opts
}

// defaultGoFormatFunc formats go code with [formatting.Format] and [GoFormatOptions].
func defaultGoFormatFunc() FormatterFunc {
	return func(_ string, content []byte, fmtOpts ...FormatOption) ([]byte, error) {
		var buf bytes.Buffer
		if _, err := formatting.Format(&buf, content, GoFormatOptions(fmtOpts...)...); err != nil {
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
// It calls [genapp.PackagePath]: the module path of the enclosing go.mod, followed by the way down to target. Without
// a go.mod, it uses the path under GOPATH/src, reading GOPATH or the home directory when GOPATH is unset.
func DefaultGoBaseImportErr(target string) (string, error) {
	return defaultGoBaseImportErr(target)
}

func defaultGoBaseImportErr(target string) (string, error) {
	if target == "" {
		target = "."
	}

	pth, err := genapp.PackagePath(target)
	if errors.Is(err, genapp.ErrNoModule) {
		return "", fmt.Errorf(
			`target must reside inside a location within $GOPATH/src or be a module: generate with --init-module, or run "go mod init" in the target: %w`,
			err,
		)
	}

	return pth, err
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
