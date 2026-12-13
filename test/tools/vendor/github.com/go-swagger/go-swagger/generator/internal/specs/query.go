// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package specs

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/go-openapi/analysis"
	"github.com/go-openapi/loads"
	"github.com/go-openapi/spec"
	"github.com/go-swagger/go-swagger/generator/internal/extensions"
)

// GatherModels returns the definitions of specDoc named in modelNames, or all of them when modelNames holds no
// name. It returns an error when a name is not a definition.
func GatherModels(specDoc *loads.Document, modelNames []string) (map[string]spec.Schema, error) {
	modelNames = slices.DeleteFunc(slices.Clone(modelNames), func(name string) bool { return name == "" })
	models, mnc := make(map[string]spec.Schema), len(modelNames)
	defs := specDoc.Spec().Definitions

	if mnc > 0 {
		var unknownModels []string
		for _, m := range modelNames {
			_, ok := defs[m]
			if !ok {
				unknownModels = append(unknownModels, m)
			}
		}
		if len(unknownModels) != 0 {
			return nil, fmt.Errorf("unknown models: %s", strings.Join(unknownModels, ", "))
		}
	}

	for k, v := range defs {
		if mnc == 0 {
			models[k] = v
		}
		for _, nm := range modelNames {
			if k == nm {
				models[k] = v
			}
		}
	}

	return models, nil
}

// SecurityRequirements just clones the original SecurityRequirements from either the spec
// or an operation, without any modification. This is used to generate documentation.
func SecurityRequirements(orig []map[string][]string) (result []analysis.SecurityRequirement) {
	for _, r := range orig {
		ordered := make([]analysis.SecurityRequirement, 0, len(r))
		for k, v := range r {
			ordered = append(ordered, analysis.SecurityRequirement{Name: k, Scopes: v})
		}
		sort.Slice(ordered, func(i, j int) bool {
			return ordered[i].Name < ordered[j].Name
		})
		result = slices.Grow(result, len(ordered))
		result = append(result, ordered...)
	}

	return result
}

// ExtraSchemes returns the x-schemes extension of ext.
func ExtraSchemes(ext spec.Extensions) []string {
	if ess, ok := ext.GetStringSlice(extensions.Schemes); ok {
		return ess
	}
	return nil
}

// URISchemes returns the sorted schemes of an operation, merged with those of the spec, then the sorted x-schemes
// of both.
func URISchemes(swsp *spec.Swagger, operation spec.Operation) ([]string, []string) {
	schemes := sortedUnion(swsp.Schemes, operation.Schemes)
	extraSchemes := sortedUnion(ExtraSchemes(swsp.Extensions), ExtraSchemes(operation.Extensions))

	return schemes, extraSchemes
}

// sortedUnion returns the sorted, deduplicated elements of a and b. It never returns nil.
func sortedUnion(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)
	slices.Sort(out)

	return slices.Compact(out)
}
