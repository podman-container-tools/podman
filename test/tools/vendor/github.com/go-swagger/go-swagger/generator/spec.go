// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"github.com/go-openapi/analysis"
	"github.com/go-openapi/loads"
	"github.com/go-openapi/swag/yamlutils"

	"github.com/go-swagger/go-swagger/generator/internal/specs"
)

// newSpecAnalyzer builds a spec analyzer from the options of opts.
//
// The analyzer shares opts.FlattenOpts and sets its BasePath, Spec and PathLoaderWithOptions.
func newSpecAnalyzer(opts *GenOpts) *specs.Analyzer {
	return specs.NewAnalyzer(specs.Options{
		Spec:                  opts.Spec,
		FlattenOpts:           opts.FlattenOpts,
		AcceptDefinitionsOnly: opts.AcceptDefinitionsOnly,
		ValidateSpec:          opts.ValidateSpec,
		PropertiesSpecOrder:   opts.PropertiesSpecOrder,
		Rooted:                opts.Rooted,
		Restricted:            opts.Restricted,
		AllowDuplicateKeys:    opts.AllowDuplicateKeys,
		YAML11:                opts.YAML11,
	})
}

// analyzeSpec loads, validates, flattens and analyzes the spec of opts.
func analyzeSpec(opts *GenOpts) (*loads.Document, *analysis.Spec, error) {
	return newSpecAnalyzer(opts).Analyze()
}

// XOrderLoader returns a document loader that adds an x-order extension to every property schema of the YAML and JSON
// documents it loads, to the position of the property in the document.
//
// Pass it to [loads.Spec] with [loads.WithDocLoader]. Every document reached by a $ref goes through it too, when the
// spec is expanded or flattened with this loader.
//
// The options set how the documents are read. By default, a mapping that repeats a key is an error.
func XOrderLoader(opts ...yamlutils.Option) loads.DocLoader {
	return specs.DocLoader(true, opts)
}
