// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package pkgnames

import (
	"regexp"
	"strings"
)

var ifaceRex = regexp.MustCompile(`^interface\s\{\s*\}$`)

// PrincipalIsNullable indicates whether the principal type used for authentication
// may be used as a pointer.
//
// It depends only on the configured principal type and whether the user provided
// a custom (non-nullable) interface.
func PrincipalIsNullable(principal string, customIface bool) bool {
	return principal != "any" && !customIface
}

// PrincipalAlias returns an aliased type to the principal.
func PrincipalAlias(principal string) string {
	_, alias, _ := ResolvePrincipal(principal)
	return alias
}

// ResolvePrincipal splits a configured principal type into its (alias, type, package) parts.
func ResolvePrincipal(principal string) (string, string, string) {
	if ifaceRex.MatchString(principal) {
		return "", "any", ""
	}

	dotLocation := strings.LastIndex(principal, ".")
	if dotLocation < 0 {
		return "", principal, ""
	}

	// handle possible conflicts with injected principal package
	// NOTE(fred): we do not check here for conflicts with packages created from operation tags, only standard imports
	alias := deconflictPrincipal(ImportAlias(principal[:dotLocation]))
	return alias, alias + principal[dotLocation:], principal[:dotLocation]
}
