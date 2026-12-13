// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package plugins

import "text/template"

// LoadFuncMap returns the functions a go plugin adds to the ones templates may call.
//
// The plugin has to export:
//
//	func AddFuncs(f template.FuncMap)
//
// which puts any number of functions in the map it is handed. A function named after one the
// generator provides replaces it.
//
// The plugin is handed a map of its own rather than the one the generator built, so that what it
// contributes is known, and merged deliberately.
func LoadFuncMap(pluginPath string) (template.FuncMap, error) {
	return loadFuncMapPlugin(pluginPath)
}
