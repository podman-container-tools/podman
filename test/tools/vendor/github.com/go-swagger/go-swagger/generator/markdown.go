// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"text/template"
)

var docFormat = map[string]string{
	binary: "binary (byte stream)",
	b64:    "byte (base64 string)",
}

// GenerateMarkdown builds a markdown documentation from a swagger specification.
//
// At this moment, the whole spec generates a single target document.
func GenerateMarkdown(modelNames, operationIDs []string, opts *GenOpts) error {
	// sanitize folder vs filename inputs
	if opts.MarkdownOutput == "" {
		opts.MarkdownOutput = "markdown.md"
	}

	// a relative output is relative to the target, an absolute one stands alone
	if !filepath.IsAbs(opts.MarkdownOutput) && filepath.Clean(opts.Target) != "." {
		opts.MarkdownOutput = filepath.Join(opts.Target, opts.MarkdownOutput)
	}

	opts.Target = filepath.Dir(opts.MarkdownOutput)

	if err := opts.Prepare(); err != nil {
		return err
	}

	generator, err := newAppGenerator("", modelNames, operationIDs, opts)
	if err != nil {
		return err
	}

	return opts.summarize(generator.GenerateMarkdown())
}

func (a *appGenerator) GenerateMarkdown() error {
	app, err := a.makeCodegenApp()
	if err != nil {
		return err
	}

	if a.DumpData {
		return dumpData(os.Stdout, app)
	}

	return newRenderer(a.GenOpts).renderApplication(&app)
}

// markdownFuncMap defines additional funcmap for markdown documentation templates.
func markdownFuncMap() template.FuncMap {
	return template.FuncMap{
		"paramDocType": func(param GenParameter) string {
			return param.DocType(param.SwaggerType, param.SwaggerFormat)
		},
		"headerDocType": func(header GenHeader) string {
			return header.DocType(header.SwaggerType, header.SwaggerFormat)
		},
		"schemaDocType": resolvedDocAnyType,
		"schemaDocMapType": func(schema GenSchema) string {
			return schema.DocElemType("object", schema.SwaggerFormat)
		},
		"docCollectionFormat": func(cf string, child *GenItems) string {
			return child.DocCollectionFormat(cf)
		},
		// for generate markdown site
		"hugoText": hugoText,
		"hugoCell": hugoCell,
		"pageRef": func(string, string) (*PageTarget, error) {
			return nil, errors.New("pageRef works only with generate markdown site")
		},
	}
}

func resolvedDocAnyType(in any) string {
	if in == nil {
		return ""
	}

	switch schema := in.(type) {
	case GenSchema:
		return schema.Items.DocType(schema.SwaggerType, schema.SwaggerFormat)
	case *GenSchema:
		if schema == nil {
			return ""
		}
		return schema.Items.DocType(schema.SwaggerType, schema.SwaggerFormat)

	case GenDefinition:
		return schema.Items.DocType(schema.SwaggerType, schema.SwaggerFormat)
	case *GenDefinition:
		if schema == nil {
			return ""
		}
		return schema.Items.DocType(schema.SwaggerType, schema.SwaggerFormat)
	default:
		panic("dev error: schemaDocType should be called with GenSchema or GenDefinition")
	}
}

// additional generation model to support markdown documentation templates.

func (g *GenSchema) DocType(tn, ft string) string {
	if tn == array {
		if g == nil {
			return "[]any"
		}
		return "[]" + g.Items.DocType(g.SwaggerType, g.SwaggerFormat)
	}

	if tn == object {
		if g == nil || g.ElemType == nil {
			return "map of any"
		}
		if g.IsMap {
			return "map of " + g.DocElemType(g.SwaggerType, g.SwaggerFormat)
		}

		return g.GoType
	}

	if ft != "" {
		if doc, ok := docFormat[ft]; ok {
			return doc
		}
		return fmt.Sprintf("%s (formatted %s)", ft, tn)
	}

	return tn
}

func (g GenParameter) DocType(_, _ string) string {
	return g.Child.DocType(g.SwaggerType, g.SwaggerFormat)
}

func (h GenHeader) DocType(_, _ string) string {
	return h.Child.DocType(h.SwaggerType, h.SwaggerFormat)
}

func (g *GenItems) DocCollectionFormat(cf string) string {
	if g == nil {
		return cf
	}

	ccf := cf
	if ccf == "" {
		ccf = "csv"
	}

	rcf := g.Child.DocCollectionFormat(g.CollectionFormat)
	if rcf == "" {
		return ccf
	}

	return ccf + "|" + rcf
}

func (g *GenItems) DocType(tn, ft string) string {
	if tn == array {
		if g == nil {
			return "[]any"
		}

		return "[]" + g.Child.DocType(g.SwaggerType, g.SwaggerFormat)
	}

	if ft != "" {
		if doc, ok := docFormat[ft]; ok {
			return doc
		}
		return fmt.Sprintf("%s (formatted %s)", ft, tn)
	}

	return tn
}

func (rt *resolvedType) DocElemType(tn, ft string) string {
	if rt == nil {
		return ""
	}

	if rt.IsMap {
		if rt.ElemType == nil {
			return "map of any"
		}

		return "map of " + rt.ElemType.DocElemType(rt.ElemType.SwaggerType, rt.ElemType.SwaggerFormat)
	}

	if rt.IsArray {
		if rt.ElemType == nil {
			return "[]any"
		}

		return "[]" + rt.ElemType.DocElemType(rt.ElemType.SwaggerType, rt.ElemType.SwaggerFormat)
	}

	if ft != "" {
		if doc, ok := docFormat[ft]; ok {
			return doc
		}
		return fmt.Sprintf("%s (formatted %s)", ft, tn)
	}

	return tn
}
