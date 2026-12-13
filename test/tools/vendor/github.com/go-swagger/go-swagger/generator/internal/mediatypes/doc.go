// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package mediatypes maps the media types of a specification to the serializers of the go-openapi runtime.
//
// [Name] gives the short serializer name of a well-known media type, such as "json" for "application/json" or
// "application/vnd.api+json". [Consumer] and [Producer] give the Go code that builds the runtime consumer or producer
// for a serializer name, and [Import] gives the import that this code needs.
package mediatypes
