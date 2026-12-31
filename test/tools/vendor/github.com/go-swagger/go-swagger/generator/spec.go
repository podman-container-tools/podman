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
//
// With Verbose, the diagnostics of the flattener go to [GenOpts.OnDiagnostic], if any, instead of the standard logger.
func newSpecAnalyzer(opts *GenOpts) *specs.Analyzer {
	if opts.OnDiagnostic != nil && opts.FlattenOpts != nil && opts.FlattenOpts.Verbose && opts.FlattenOpts.OnDiagnostic == nil {
		opts.FlattenOpts.OnDiagnostic = func(d analysis.Diagnostic) {
			opts.diagnostics.report(fromAnalysis(d))
		}
	}

	return specs.NewAnalyzer(specs.Options{
		Spec:                  opts.Spec,
		FlattenOpts:           opts.FlattenOpts,
		AcceptDefinitionsOnly: opts.AcceptDefinitionsOnly,
		ValidateSpec:          opts.ValidateSpec,
		Formats:               opts.formatRegistry(),
		PropertiesSpecOrder:   opts.PropertiesSpecOrder,
		Rooted:                opts.Rooted,
		Restricted:            opts.Restricted,
		AllowDuplicateKeys:    opts.AllowDuplicateKeys,
		YAML11:                opts.YAML11,
	})
}

// fromAnalysis converts a diagnostic of the flattener. It keeps its code, e.g. "flatten.generated-name".
func fromAnalysis(d analysis.Diagnostic) Diagnostic {
	var severity Severity
	switch d.Severity {
	case analysis.SeverityError:
		severity = SeverityError
	case analysis.SeverityWarning:
		severity = SeverityWarning
	case analysis.SeverityInfo:
		severity = SeverityInfo
	default:
		severity = SeverityHint
	}

	return Diagnostic{Severity: severity, Code: Code(d.Code), Message: d.Message, Location: d.Location}
}

// analyzeSpec loads, validates, flattens and analyzes the spec of opts.
func analyzeSpec(opts *GenOpts) (*loads.Document, *analysis.Spec, error) {
	specDoc, analyzed, err := newSpecAnalyzer(opts).Analyze()
	if err != nil {
		return nil, nil, err
	}
	reportUnknownFormats(opts, specDoc.Spec(), analyzed)

	return specDoc, analyzed, nil
}

// prepareHierarchies makes intermediate types of the subtypes that other definitions extend ([inheritDiscriminators]),
// and analyzes the spec again when it changed. Call it after the flattened spec is marshaled for the server, and
// before the definitions are copied.
func prepareHierarchies(specDoc *loads.Document, analyzed *analysis.Spec, opts *GenOpts) *analysis.Spec {
	if inheritDiscriminators(specDoc.Spec(), opts) {
		return analysis.New(specDoc.Spec())
	}

	return analyzed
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
