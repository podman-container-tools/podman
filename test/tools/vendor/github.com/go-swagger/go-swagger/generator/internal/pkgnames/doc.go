// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package pkgnames picks the package names and import aliases used in generated code.
//
// It renames a generated or imported package when its name clashes with a package or a variable that the generated
// code already uses, and it resolves the package of the configured principal type.
package pkgnames
