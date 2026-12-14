// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package language provides the language-specific options used by the
// go-swagger code generator. The primary type is [Options], which describes
// formatting, naming, and import resolution rules for a target language.
package language

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-swagger/go-swagger/generator/internal/naming"
)

// FormatterFunc formats generated go code. See [Options.SetFormatFunc].
type FormatterFunc func(filename string, src []byte, opts ...FormatOption) ([]byte, error)

// MangleFunc is a function that transforms a name string.
type MangleFunc func(string) string

// FormatOption allows for more flexible code formatting settings.
type FormatOption func(*FormatOpts)

// FormatOpts holds options for code formatting.
type FormatOpts struct {
	// LocalPrefixes are import path prefixes, each grouped on its own between the standard library
	// and the other imports, in the order given.
	LocalPrefixes []string

	// GoFumpt applies the gofumpt rules. See [ConfigureGoFumpt].
	GoFumpt bool
}

// WithFormatLocalPrefixes adds local prefixes to group imports.
func WithFormatLocalPrefixes(prefixes ...string) FormatOption {
	return func(o *FormatOpts) {
		o.LocalPrefixes = append(o.LocalPrefixes, prefixes...)
	}
}

// WithGoFumpt applies the gofumpt rules on top of gofmt.
func WithGoFumpt(enabled bool) FormatOption {
	return func(o *FormatOpts) {
		o.GoFumpt = enabled
	}
}

// DefaultFormatOpts is the default set of formatting options.
var DefaultFormatOpts = FormatOpts{
	LocalPrefixes: []string{"github.com/go-openapi"},
}

// FormatOptsWithDefault applies the given options on top of [DefaultFormatOpts].
func FormatOptsWithDefault(opts []FormatOption) FormatOpts {
	o := DefaultFormatOpts
	o.LocalPrefixes = slices.Clone(o.LocalPrefixes) // an option appending to it never writes to the default

	for _, apply := range opts {
		apply(&o)
	}

	return o
}

// Options describes a target language to the code generator.
type Options struct {
	ReservedWords    []string
	BaseImportFunc   func(string) (string, error) `json:"-"`
	ExtraInitialisms []string
	Mangler          naming.Mangler

	reservedWordsSet map[string]struct{}
	initialized      bool
	formatFunc       FormatterFunc
	fileNameFunc     MangleFunc // language specific source file naming rules
	dirNameFunc      MangleFunc // language specific directory naming rules
}

// UseLegacyNaming names things as go-swagger did up to v0.36. See [naming.NewLegacy].
func (l *Options) UseLegacyNaming() {
	l.Mangler = naming.NewLegacy(l.ExtraInitialisms...)
}

// UseTitleCasedNaming title-cases a word written in upper case that is not a known initialism: "ACMEChallengeType"
// gives "AcmeChallengeType". See [naming.NewTitleCased].
//
// [Options.UseLegacyNaming] replaces the mangler this sets.
func (l *Options) UseTitleCasedNaming() {
	l.Mangler = naming.NewTitleCased(l.ExtraInitialisms...)
}

// SetFormatFunc sets the formatting function for this language.
func (l *Options) SetFormatFunc(fn FormatterFunc) {
	l.formatFunc = fn
}

// Init the language option.
func (l *Options) Init() {
	if l.initialized {
		return
	}

	l.Mangler = naming.New(l.ExtraInitialisms...)

	l.initialized = true
	l.reservedWordsSet = make(map[string]struct{})

	for _, rw := range l.ReservedWords {
		l.reservedWordsSet[rw] = struct{}{}
	}
}

// MangleName makes sure a reserved word gets a safe name.
func (l *Options) MangleName(name, suffix string) string {
	if _, ok := l.reservedWordsSet[l.Mangler.FileName(name)]; !ok {
		return name
	}

	return strings.Join([]string{name, suffix}, "_")
}

// MangleVarName makes sure a reserved word gets a safe name.
func (l *Options) MangleVarName(name string) string {
	nm := l.Mangler.VarName(name)
	if _, ok := l.reservedWordsSet[nm]; !ok {
		return nm
	}

	return nm + "Var"
}

// MangleFileName makes sure a file name gets a safe name.
func (l *Options) MangleFileName(name string) string {
	if l.fileNameFunc != nil {
		return l.fileNameFunc(name)
	}

	return l.Mangler.FileName(name)
}

// ManglePackageName makes sure a package gets a safe name.
// In case of a file system path (e.g. name contains "/" or "\" on Windows), this return only the last element.
func (l *Options) ManglePackageName(name, suffix string) string {
	if name == "" {
		return suffix
	}
	if l.dirNameFunc != nil {
		name = l.dirNameFunc(name)
	}
	pth := filepath.ToSlash(filepath.Clean(name)) // preserve path
	pkg := importAlias(pth)                       // drop path
	return l.MangleName(l.Mangler.PackageName(pkg), suffix)
}

// ManglePackagePath makes sure a full package path gets a safe name.
// Only the last part of the path is altered.
func (l *Options) ManglePackagePath(name string, suffix string) string {
	if name == "" {
		return suffix
	}
	target := filepath.ToSlash(filepath.Clean(name)) // preserve path
	parts := strings.Split(target, "/")
	parts[len(parts)-1] = l.ManglePackageName(parts[len(parts)-1], suffix)

	return strings.Join(parts, "/")
}

// FormatContent formats a file with a language specific formatter.
func (l *Options) FormatContent(name string, content []byte, opts ...FormatOption) ([]byte, error) {
	if l.formatFunc != nil {
		return l.formatFunc(name, content, opts...)
	}

	// unformatted content
	return content, nil
}

// BaseImport figures out the base path to generate import statements.
func (l *Options) BaseImport(tgt string) (string, error) {
	if l.BaseImportFunc != nil {
		return l.BaseImportFunc(tgt)
	}

	return "", nil
}

// importAlias extracts the last path component from a package import path.
func importAlias(pkg string) string {
	_, k := path.Split(pkg)
	return k
}
