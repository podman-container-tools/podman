// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package pkgnames

import (
	"slices"
	"strings"

	"github.com/go-openapi/swag/stringutils"
)

// DeconflictTag ensures generated packages for operations based on tags do not conflict
// with other imports.
func DeconflictTag(seenTags []string, pkg string) string {
	return Deconflict(pkg, func(pkg string) string { return RenameOperation(seenTags, pkg) })
}

// DeconflictClientTag is [DeconflictTag] for client generation: it also renames tag packages
// named after a package that the generated client imports.
//
// With a CLI, the packages imported by the CLI are reserved too, as well as generatedPkgs:
// the names of the models, client and CLI packages.
func DeconflictClientTag(seenTags []string, pkg string, withCLI bool, generatedPkgs ...string) string {
	switch pkg {
	case "cli", "context", "cr", "io", "maps", "stderrors":
		return RenameOperation(seenTags, pkg)
	}

	if withCLI {
		switch pkg {
		case "bytes", "client", "cmd", "cobra", "codec", "debug", "filepath", "multipart", "os", "path", "slices", "strconv", "url", "viper":
			return RenameOperation(seenTags, pkg)
		}

		if slices.Contains(generatedPkgs, pkg) {
			return RenameOperation(seenTags, pkg)
		}
	}

	return DeconflictTag(seenTags, pkg)
}

// deconflictPrincipal ensures that whenever an external principal package is added, it doesn't conflict
// with standard imports.
func deconflictPrincipal(pkg string) string {
	switch pkg {
	case "principal":
		return renamePrincipalPackage(pkg)
	default:
		return Deconflict(pkg, renamePrincipalPackage)
	}
}

// Deconflict renames package names which conflict with standard imports.
func Deconflict(pkg string, renamer func(string) string) string {
	switch pkg {
	// package conflict with variables
	case "api", "httptransport", "formats", "server":
		fallthrough
	// package conflict with go-openapi imports
	case "conv", "errors", "runtime", "middleware", "security", "spec", "strfmt", "jsonutils", "loads", "netutils", "stringutils", "typeutils", "validate":
		fallthrough
	// package conflict with stdlib/other lib imports
	case "tls", "http", "fmt", "strings", "log", "flags", "pflag", "json", "time":
		return renamer(pkg)
	}

	return pkg
}

// RenameOperation returns pkg in lower case with an "ops" suffix. It appends "1" while seenTags contains the name,
// case-insensitively.
func RenameOperation(seenTags []string, pkg string) string {
	current := strings.ToLower(pkg) + "ops"
	if len(seenTags) == 0 {
		return current
	}
	for stringutils.ContainsStringsCI(seenTags, current) {
		current += "1"
	}
	return current
}

func renamePrincipalPackage(_ string) string {
	// favors readability over perfect deconfliction
	return "auth"
}

// RenameServer returns "swagger" + pkg + "srv".
func RenameServer(pkg string) string {
	// favors readability over perfect deconfliction
	return "swagger" + pkg + "srv"
}

// RenameAPI returns "swagger" + pkg.
func RenameAPI(pkg string) string {
	// favors readability over perfect deconfliction
	return "swagger" + pkg
}

// RenameImplementation returns "swagger" + pkg + "impl".
func RenameImplementation(pkg string) string {
	// favors readability over perfect deconfliction
	return "swagger" + pkg + "impl"
}
