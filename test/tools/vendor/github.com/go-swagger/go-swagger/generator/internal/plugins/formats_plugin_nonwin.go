// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package plugins

import (
	"fmt"
	"plugin"

	"github.com/go-openapi/strfmt"
)

func applyFormatsPlugin(pluginPath string, registry strfmt.ExtendedRegistry) (bool, error) {
	loaded, err := plugin.Open(pluginPath)
	if err != nil {
		return false, fmt.Errorf("could not open the plugin %q: %w", pluginPath, err)
	}

	register, err := lookupRegisterFormats(pluginPath, loaded)
	if err != nil || register == nil {
		return false, err
	}

	if err := register(registry); err != nil {
		return false, fmt.Errorf("the plugin %q could not register its formats: %w", pluginPath, err)
	}

	return true, nil
}

// lookupRegisterFormats returns the RegisterFormats function of a plugin, or nil if it exports none.
func lookupRegisterFormats(pluginPath string, loaded *plugin.Plugin) (func(strfmt.ExtendedRegistry) error, error) {
	symbol, err := loaded.Lookup("RegisterFormats")
	if err != nil {
		return nil, nil //nolint:nilerr,nilnil // RegisterFormats is optional: a plugin may only add functions
	}

	register, ok := symbol.(func(strfmt.ExtendedRegistry) error)
	if !ok {
		return nil, fmt.Errorf(
			"RegisterFormats of the plugin %q is a %T, want func(strfmt.ExtendedRegistry) error: %w",
			pluginPath, symbol, ErrInvalidPlugin,
		)
	}

	return register, nil
}
