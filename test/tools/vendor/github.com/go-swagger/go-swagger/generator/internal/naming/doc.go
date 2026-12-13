// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package naming turns names from a specification into go identifiers, file names and human-readable text.
//
// The generator calls a [Mangler]. [NewLegacy] builds one on github.com/go-openapi/swag/mangling, which go-swagger
// used up to v0.36.
package naming
