// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package custombuild builds a swagger, or a Go plugin for the running swagger, with the formats and the template functions
// of other packages.
//
// [Builder.Build] writes a module in a temporary directory, with a main package that imports these packages, then runs go build
// in it.
//
// A new swagger imports the command line of go-swagger, which is internal. Go allows it because the path of the module starts
// with the path of cmd/swagger.
//
// A plugin only loads in a swagger built with the same toolchain, the same flags and the same version of every package they
// share. The build info of the running binary has them all. The module requires each dependency at the version found there,
// and excludes the newer versions that the user's module requires.
package custombuild
