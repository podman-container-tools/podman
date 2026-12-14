// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package goident builds and checks the Go identifiers that the generator emits for names found in a specification.
//
// The x-go-name and x-go-type extensions let a spec author choose an identifier or a type reference. The generator
// writes these verbatim into the generated source, so this package rejects any value that is not a plain Go identifier
// or a (possibly qualified) type name.
package goident
