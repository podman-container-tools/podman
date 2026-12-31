// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package plugins

import (
	"fmt"
	"plugin"
	"text/template"
)

func loadFuncMapPlugin(pluginPath string) (template.FuncMap, error) {
	loaded, err := plugin.Open(pluginPath)
	if err != nil {
		return nil, fmt.Errorf("could not open the template plugin %q: %w", pluginPath, err)
	}

	symbol, err := loaded.Lookup("AddFuncs")
	if err != nil {
		// a plugin may only register formats
		register, formatErr := lookupRegisterFormats(pluginPath, loaded)
		if formatErr != nil {
			return nil, formatErr
		}
		if register != nil {
			return template.FuncMap{}, nil
		}

		return nil, fmt.Errorf("the template plugin %q exports no AddFuncs: %w", pluginPath, err)
	}

	addFuncs, isFuncMapProvider := symbol.(func(template.FuncMap))
	if !isFuncMapProvider {
		return nil, fmt.Errorf(
			"AddFuncs of the template plugin %q is a %T, want func(template.FuncMap): %w",
			pluginPath, symbol, ErrInvalidPlugin,
		)
	}

	funcs := make(template.FuncMap)
	addFuncs(funcs)

	return funcs, nil
}
