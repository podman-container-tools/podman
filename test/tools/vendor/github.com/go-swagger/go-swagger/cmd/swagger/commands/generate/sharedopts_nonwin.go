// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package generate

import (
	flags "github.com/jessevdk/go-flags"

	"github.com/go-swagger/go-swagger/generator"
)

// pluginOptions exposes the plugin, which relies on go plugins and is therefore
// not available on windows.
type pluginOptions struct {
	TemplatePlugin flags.Filename `description:"a Go plugin that adds template functions or registers formats" group:"shared" long:"template-plugin" short:"p"`
}

func (p pluginOptions) apply(opts *generator.GenOpts) {
	opts.TemplatePlugin = string(p.TemplatePlugin)
}
