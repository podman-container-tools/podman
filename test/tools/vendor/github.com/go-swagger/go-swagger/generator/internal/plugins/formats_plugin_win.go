// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package plugins

import (
	"fmt"

	"github.com/go-openapi/strfmt"
)

func applyFormatsPlugin(pluginPath string, _ strfmt.ExtendedRegistry) (bool, error) {
	return false, fmt.Errorf(
		"the plugin %q cannot be loaded: go plugins are not supported on windows: %w",
		pluginPath, ErrInvalidPlugin,
	)
}
