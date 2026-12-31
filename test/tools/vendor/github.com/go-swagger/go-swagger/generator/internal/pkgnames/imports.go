// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package pkgnames

import (
	"fmt"
	"maps"
	"path"
	"slices"
)

// ImportAlias returns the last element of an import path, as the default alias of that package.
func ImportAlias(pkg string) string {
	_, k := path.Split(pkg)
	return k
}

// EnsureDedupedImports removes from extraImports the imports that defaultImports holds under the same name.
//
// It returns an error if a name refers to one package in defaultImports and to another in extraImports.
//
// A package may be imported under several names: x-go-type lets a spec name the import of each type.
func EnsureDedupedImports(defaultImports, extraImports map[string]string) error {
	for _, alias := range slices.Sorted(maps.Keys(extraImports)) {
		pkg := extraImports[alias]
		defaultPkg, isDefault := defaultImports[alias]
		if !isDefault {
			continue
		}

		if pkg != defaultPkg {
			return fmt.Errorf(
				"import name %q refers to 2 packages: generated code imports %q, and the spec imports %q. Set another import alias in x-go-type",
				alias, defaultPkg, pkg,
			)
		}

		delete(extraImports, alias)
	}

	return nil
}
