// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package analysis

import (
	"encoding/json"

	"github.com/go-openapi/spec"
	"github.com/go-openapi/swag/loading"
	"github.com/go-openapi/swag/mangling"
)

// FlattenOpts configuration for flattening a swagger specification.
//
// The BasePath parameter is used to locate remote relative $ref found in the specification.
// This path is a file: it points to the location of the root document and may be either a local
// file path or a URL.
//
// If none specified, relative references (e.g. "$ref": "folder/schema.yaml#/definitions/...")
// found in the spec are searched from the current working directory.
type FlattenOpts struct {
	Spec           *Spec    // The analyzed spec to work with
	flattenContext *context // Internal context to track flattening activity

	BasePath string // The location of the root document for this spec to resolve relative $ref

	// Flattening options
	Expand          bool              // When true, skip flattening the spec and expand it instead (if Minimal is false)
	Minimal         bool              // When true, do not decompose complex structures such as allOf
	Verbose         bool              // enable some reporting on possible name conflicts detected
	RemoveUnused    bool              // When true, remove the parameters, responses and definitions that no operation uses. See [Flatten] about subtypes
	ContinueOnError bool              // Continue when spec expansion issues are found
	KeepNames       bool              // Do not attempt to jsonify names from references when flattening
	ManglerOpts     []mangling.Option `json:"-"` // Options for the name mangler used to jsonify names

	// PathLoaderWithOptions injects the document loader used to resolve remote and relative $ref
	// while flattening or expanding the specification. It matches the option-aware loader signature
	// of github.com/go-openapi/swag/loading (and go-openapi/loads).
	//
	// Security: when flattening a specification obtained from an untrusted source, set this to a
	// confined loader — for example one built with loading.WithRoot (to confine local reads) and
	// loading.WithHTTPClient (to restrict remote fetches), or a restricted loader from
	// go-openapi/loads. Left nil, the spec package default (unsandboxed) loader is used.
	PathLoaderWithOptions func(string, ...loading.Option) (json.RawMessage, error) `json:"-"`

	// OnDiagnostic, when set, receives the diagnostics about the flattened spec: see [Diagnostic] and the CodeFlatten codes.
	//
	// [Flatten] calls it when done, in a stable order, and only when it succeeds. Verbose is not required, and no longer logs.
	OnDiagnostic func(Diagnostic) `json:"-"`

	/* Extra keys */
	_ struct{} // require keys
}

// ExpandOpts creates a spec.[spec.ExpandOptions] to configure expanding a specification document.
func (f *FlattenOpts) ExpandOpts(skipSchemas bool) *spec.ExpandOptions {
	return &spec.ExpandOptions{
		RelativeBase:          f.BasePath,
		SkipSchemas:           skipSchemas,
		ContinueOnError:       f.ContinueOnError,
		PathLoaderWithOptions: f.PathLoaderWithOptions,
	}
}

// Swagger gets the swagger specification for this flatten operation.
func (f *FlattenOpts) Swagger() *spec.Swagger {
	return f.Spec.spec
}
