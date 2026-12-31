// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"github.com/go-openapi/spec"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
)

// impliedAdditionalProperties returns the additionalProperties of schema, or "additionalProperties: {}" when an
// object without properties renders as map[string]any.
//
// JSON schema reads an object without additionalProperties as "additionalProperties: {}". The type resolver and the
// model builder both use this result, so that they agree on the map.
func impliedAdditionalProperties(schema *spec.Schema, objectAsMap bool) *spec.SchemaOrBool {
	if !wantsMap(schema, objectAsMap) {
		return schema.AdditionalProperties
	}

	return &spec.SchemaOrBool{Allows: true, Schema: &spec.Schema{}}
}

// wantsMap tells if an object renders as map[string]any. This is the case when it has no properties, no
// additionalProperties (or "additionalProperties: true"), no allOf and no $ref, and:
//   - its x-go-map extension is true;
//   - or it has no x-go-map extension and it has minProperties or maxProperties;
//   - or it has no x-go-map extension, objectAsMap is set (--with-object-as-map) and its type is object.
func wantsMap(schema *spec.Schema, objectAsMap bool) bool {
	if len(schema.Properties) > 0 || len(schema.AllOf) > 0 || schema.Ref.String() != "" {
		return false
	}

	if addp := schema.AdditionalProperties; addp != nil && (!addp.Allows || addp.Schema != nil) {
		// additionalProperties: false, or a schema for additional properties
		return false
	}

	if wants, ok := schema.Extensions.GetBool(extensions.GoMap); ok {
		return wants
	}

	if schema.MinProperties != nil || schema.MaxProperties != nil {
		return true
	}

	return objectAsMap && schema.Type.Contains(object)
}
