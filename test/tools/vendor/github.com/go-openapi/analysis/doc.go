// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package analysis provides methods to work with a Swagger specification document from
// package go-openapi/spec.
//
// # Analyzing a specification
//
// An analysed specification object (type Spec) provides methods to work with swagger definition.
//
// # Flattening or expanding a specification
//
// Flattening a specification bundles all remote $ref in the main spec document.
// Depending on flattening options, additional preprocessing may take place:
//
//   - full flattening: replacing all inline complex constructs by a named entry in #/definitions
//   - expand: replace all $ref's in the document by their expanded content
//
// # Merging several specifications
//
// [Mixin] several specifications merges all Swagger constructs, and warns about found conflicts.
//
// # Reporting diagnostics
//
// A [Diagnostic] tells about a valid spec, or about the changes made to it: its severity, its code, a message and a JSON
// pointer.
//
//   - set OnDiagnostic in [FlattenOpts] to know about name conflicts, above all the definitions left with an "OAIGen" name
//   - use [WithMixinDiagnostics] with [MixinWithOptions] to know about dropped values and renamed operations
//   - call Diagnostics on the result of a comparison by package diff to know about breaking changes
//
// # Fixing a specification
//
// Unmarshalling a specification with golang [json] unmarshalling may lead to
// some unwanted result on present but empty fields.
//
// # Analyzing a Swagger schema
//
// Swagger schemas are analyzed to determine their complexity and qualify their content.
package analysis
