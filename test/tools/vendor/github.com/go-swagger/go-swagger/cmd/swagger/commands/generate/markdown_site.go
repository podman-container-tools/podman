// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generate

import (
	"errors"

	"github.com/go-swagger/go-swagger/generator"
)

// defaultMarkdownOutput is the default of [Markdown.Output].
const defaultMarkdownOutput = "markdown.md"

// MarkdownSite generates a folder of markdown pages for Hugo.
//
// It is a subcommand of [Markdown], and takes the options of its parent.
type MarkdownSite struct {
	parent *Markdown
}

// NewMarkdownSite returns the command "generate markdown site", a subcommand of parent.
func NewMarkdownSite(parent *Markdown) *MarkdownSite {
	return &MarkdownSite{parent: parent}
}

// Usage documents the spec argument in the help message.
func (m MarkdownSite) Usage() string {
	return "[spec]"
}

// Execute runs this command.
func (m *MarkdownSite) Execute(args []string) error {
	if output := m.parent.Output; output != "" && output != defaultMarkdownOutput {
		return errors.New("generate markdown site writes several files: use --target to set their folder, not --output")
	}

	return createSwagger(&markdownSiteRun{Markdown: m.parent}, args)
}

// markdownSiteRun runs the markdown command with other templates.
type markdownSiteRun struct {
	*Markdown
}

func (m *markdownSiteRun) initOptions(opts ...generator.Option) *generator.GenOpts {
	opts = append(opts, generator.ForMarkdownSite())

	return generator.NewGenOpts(opts...)
}

func (m *markdownSiteRun) generate(opts *generator.GenOpts) error {
	return generator.GenerateMarkdownSite(m.Models.Models, m.Operations.Operations, opts)
}
