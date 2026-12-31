// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-openapi/analysis"
	"github.com/go-openapi/jsonpointer"
	"github.com/go-openapi/spec"
	"github.com/go-openapi/strfmt"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
)

// reportUnknownFormats reports the formats of the spec that have no Go type, at the info level: the generator ignores them.
func reportUnknownFormats(opts *GenOpts, swagger *spec.Swagger, analyzed *analysis.Spec) {
	if opts.diagnostics == nil || opts.diagnostics.callback == nil {
		return
	}

	found := analyzed.AllFormats()
	reportUnusedFormats(opts, found)

	formats := goFormats{registry: opts.formatRegistry()}
	for _, pointer := range slices.Sorted(maps.Keys(found)) {
		declared := found[pointer]
		swaggerType := str // as in resolveFormat
		if len(declared.Type) > 0 {
			swaggerType = declared.Type[0]
		}
		if _, _, known := formats.resolve(swaggerType, declared.Format); known {
			continue
		}

		location := strings.TrimPrefix(pointer, "#")
		if schema := schemaAt(swagger, location); schema != nil {
			if _, isExternal := schema.Extensions[extensions.GoType]; isExternal {
				continue
			}
			if _, isTypeName := typeMapping[strings.ReplaceAll(declared.Format, "-", "")]; isTypeName {
				continue // resolveFormat accepts the name of a type, such as "integer"
			}
		}

		opts.diagnostics.report(Diagnostic{
			Severity: SeverityInfo,
			Code:     CodeUnknownFormat,
			Location: location,
			Message:  unknownFormatMessage(declared),
		})
	}
}

// reportUnusedFormats reports the entries of the configuration file that the spec does not use, by name or by alias.
func reportUnusedFormats(opts *GenOpts, found map[string]analysis.TypedFormat) {
	used := make(map[string]struct{}, len(found))
	for _, declared := range found {
		used[strfmt.DefaultNameNormalizer(declared.Format)] = struct{}{}
	}

	for _, entry := range opts.config.Formats {
		if slices.ContainsFunc(append([]string{entry.Format}, entry.Aliases...), func(name string) bool {
			_, ok := used[strfmt.DefaultNameNormalizer(name)]

			return ok
		}) {
			continue
		}

		opts.diagnostics.report(Diagnostic{
			Severity: SeverityInfo,
			Code:     CodeUnusedFormat,
			Message:  fmt.Sprintf("format %q of the configuration file is not used in the spec", entry.Format),
		})
	}
}

func unknownFormatMessage(declared analysis.TypedFormat) string {
	if len(declared.Type) == 0 {
		return fmt.Sprintf("format %q is not known: ignored", declared.Format)
	}

	swaggerType := declared.Type[0]
	message := fmt.Sprintf("format %q is not known for type %q: ignored", declared.Format, swaggerType)
	switch swaggerType {
	case str, integer, number, boolean:
		message += ", the Go type is " + typeMapping[swaggerType]
	}

	return message
}

// schemaAt returns the schema at a JSON pointer, or nil for a parameter, a header or their items.
func schemaAt(swagger *spec.Swagger, location string) *spec.Schema {
	pointer, err := jsonpointer.New(location)
	if err != nil {
		return nil
	}
	value, _, err := pointer.Get(swagger)
	if err != nil {
		return nil
	}

	switch schema := value.(type) {
	case spec.Schema:
		return &schema
	case *spec.Schema:
		return schema
	default:
		return nil
	}
}
