// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generate

import (
	flags "github.com/jessevdk/go-flags"

	"github.com/go-swagger/go-swagger/cmd/swagger/internal/diag"
	"github.com/go-swagger/go-swagger/generator"
)

// Markdown generates a markdown representation of the spec.
//
// This command documents the API as it is generated, but generates no go code: it only exposes
// the options that bear on the markdown it produces. The options that shape go source, such as
// --struct-tags or --strict-responders, are left out.
type Markdown struct {
	Shared      markdownSharedOptions `group:"Options for reading the spec and writing the documentation"`
	Diagnostics diag.Options          `group:"Diagnostics"`

	onDiagnostic func(generator.Diagnostic)
	Models       modelOptionsCommon     `group:"Options for selecting the documented models"`
	Operations   operationOptionsCommon `group:"Options for selecting the documented operations"`

	Output flags.Filename `default:"markdown.md" description:"the file to write the generated markdown." long:"output" short:""`

	// Anchors has no default here, so that a `markdown: {anchors: ...}` configuration applies when the flag is not set.
	Anchors string `choice:"github" choice:"attributes" description:"how headings declare link targets: github (ids from the heading text) or attributes ({#id}). Defaults to github, and to attributes for site" long:"markdown-anchors"`
}

// Usage documents the spec argument in the help message.
func (m Markdown) Usage() string {
	return usageWithSpec("markdown")
}

// Execute runs this command.
func (m *Markdown) Execute(args []string) error {
	return createSwagger(m, args)
}

// SetOnDiagnostic sends the diagnostics of the command to fn instead of logging them.
func (m *Markdown) SetOnDiagnostic(fn func(generator.Diagnostic)) {
	m.onDiagnostic = fn
}

func (m Markdown) getConfigFile() string {
	return string(m.Shared.ConfigFile)
}

func (m Markdown) diagnosticOptions() diag.Options {
	return m.Diagnostics
}

func (m Markdown) diagnosticHandler() func(generator.Diagnostic) {
	return m.onDiagnostic
}

func (m *Markdown) initOptions(opts ...generator.Option) *generator.GenOpts {
	opts = append(opts, generator.ForMarkdown())

	return generator.NewGenOpts(opts...)
}

// apply options.
func (m *Markdown) apply(opts *generator.GenOpts) {
	m.Shared.apply(opts)
	m.Models.apply(opts)
	m.Operations.apply(opts)
	opts.MarkdownOutput = string(m.Output) // GenerateMarkdown resolves it against the target
	opts.MarkdownAnchors = m.Anchors
}

func (m *Markdown) generate(opts *generator.GenOpts) error {
	return generator.GenerateMarkdown(m.Models.Models, m.Operations.Operations, opts)
}

func (m Markdown) log(_ *generator.GenOpts) {
}
