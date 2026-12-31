// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package commands

import flags "github.com/jessevdk/go-flags"

// validatePlugin exposes the plugin that registers formats. Go plugins are not supported on windows.
type validatePlugin struct {
	Plugin flags.Filename `description:"a Go plugin that registers formats" long:"template-plugin" short:"p"`
}

func (p validatePlugin) pluginPath() string {
	return string(p.Plugin)
}
