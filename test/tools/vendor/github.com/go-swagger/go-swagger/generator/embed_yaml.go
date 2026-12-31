// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"cmp"
	"maps"
	"slices"
	"strconv"

	"github.com/go-openapi/spec"
)

const yamlTag = "yaml"

// EmbeddedTags returns the tags of an allOf member embedded in a struct, or an empty string.
//
// encoding/json inlines an embedded struct, but the YAML libraries need yaml:",inline".
func (g GenSchema) EmbeddedTags() string {
	if !g.IsYAMLInline {
		return ""
	}

	return "`" + yamlTag + `:",inline"` + "`"
}

// markYAMLInline marks the embedded members of the composed type that YAML writes inline, with --struct-tags yaml.
//
// yaml.v3 panics on ",inline" when the field is neither a struct nor a map, when two fields have the same key, or when
// a struct has two inline maps. It drops an inline map that belongs to an inline struct. In all these cases, the member
// keeps no tag: YAML writes it under its own key.
//
// members are the allOf members as written in the spec, and built the index of each member of the GenSchema.
func (sg *schemaGenContext) markYAMLInline(built []int, members []spec.Schema) {
	if !slices.Contains(sg.StructTags, yamlTag) {
		return
	}

	var hasMap bool
	root, objectAsMap := sg.TypeResolver.Doc.Spec(), sg.TypeResolver.objectAsMap
	composed := sg.Schema
	composed.Ref = spec.Ref{}
	composed.AllOf = nil
	taken := make(map[string]struct{}) // the keys of the fields of the composed type
	collectYAMLKeys(root, &composed, objectAsMap, taken, make(map[string]struct{}))
	for position, i := range built {
		addYAMLFieldKey(&members[i], i, objectAsMap, taken)
		if sg.GenSchema.AllOf[position].IsAnonymous {
			collectYAMLKeys(root, &members[i], objectAsMap, taken, make(map[string]struct{}))
		}
	}

	for position, i := range built {
		member := &sg.GenSchema.AllOf[position]
		isMap := member.IsMap && !member.IsInterface
		isStruct := member.IsComplexObject && !member.IsInterface && !member.IsBaseType &&
			!isArraySchema(root, &members[i])
		if member.IsAnonymous || (!isMap && !isStruct) {
			continue
		}

		keys := make(map[string]struct{})
		collectYAMLKeys(root, &members[i], objectAsMap, keys, make(map[string]struct{}))

		var reason string
		switch {
		case isMap && hasMap:
			reason = "another member is a map too"
		case isStruct && embedsMap(root, &members[i], objectAsMap, make(map[string]struct{})):
			reason = "it is composed with a map"
		case hasCommonKey(taken, keys):
			reason = "it has a field in common with the composed type or another member"
		}
		if reason != "" {
			sg.diagnostics.reportf(SeverityWarning, CodeAllOfConflict, "",
				"%s is not inlined in the YAML of %q, because %s: YAML writes it under its own key",
				member.GoType, cmp.Or(sg.Container, sg.Name), reason)

			continue
		}

		member.IsYAMLInline = true
		hasMap = hasMap || isMap
		maps.Copy(taken, keys)
	}
}

// collectYAMLKeys adds to keys the YAML keys of the struct generated for schema, following $ref and allOf: the names of
// its properties, and the fields that YAML names after the Go field (see [addYAMLFieldKey]).
func collectYAMLKeys(root *spec.Swagger, schema *spec.Schema, objectAsMap bool, keys, visited map[string]struct{}) {
	if target, ok := followRef(root, schema, visited); ok {
		collectYAMLKeys(root, target, objectAsMap, keys, visited)

		return
	}

	for name := range schema.Properties {
		keys[name] = struct{}{}
	}
	for i := range schema.AllOf {
		addYAMLFieldKey(&schema.AllOf[i], i, objectAsMap, keys)
		collectYAMLKeys(root, &schema.AllOf[i], objectAsMap, keys, visited)
	}
}

// addYAMLFieldKey adds to keys a stand-in for the key that YAML makes from the Go name of a field without a yaml tag:
// the embedded type for a $ref member, or the map of an inline member with additional properties, such as
// AO1AdditionalProperties, where 1 is the index of the member. Two types that have the same such field cannot be inlined
// in one struct.
func addYAMLFieldKey(member *spec.Schema, index int, objectAsMap bool, keys map[string]struct{}) {
	if ref := member.Ref.String(); ref != "" {
		keys["$ref "+ref] = struct{}{}

		return
	}

	additional := member.AdditionalProperties
	if wantsMap(member, objectAsMap) || (additional != nil && (additional.Allows || additional.Schema != nil)) {
		keys["AO"+strconv.Itoa(index)] = struct{}{}
	}
}

// isArraySchema tells if schema is an array, following $ref. The type of a tuple is a struct, written as an array.
func isArraySchema(root *spec.Swagger, schema *spec.Schema) bool {
	visited := make(map[string]struct{})
	for {
		target, ok := followRef(root, schema, visited)
		if !ok {
			return schema.Items != nil
		}
		schema = target
	}
}

func hasCommonKey(a, b map[string]struct{}) bool {
	for key := range b {
		if _, found := a[key]; found {
			return true
		}
	}

	return false
}

// embedsMap tells if the struct generated for schema embeds a map type, directly or through its allOf members.
func embedsMap(root *spec.Swagger, schema *spec.Schema, objectAsMap bool, visited map[string]struct{}) bool {
	if target, ok := followRef(root, schema, visited); ok {
		return embedsMap(root, target, objectAsMap, visited)
	}

	for i := range schema.AllOf {
		member := &schema.AllOf[i]
		kind := classifyAllOfMember(member, objectAsMap)
		if kind != allOfMemberRef && kind != allOfMemberNested {
			continue
		}

		declared := make(map[string]struct{})
		collectDeclaredKeys(root, member, declared, make(map[string]struct{}))
		if len(declared) == 0 && capturesKeys(root, member, objectAsMap, make(map[string]struct{})) {
			return true
		}
		if embedsMap(root, member, objectAsMap, visited) {
			return true
		}
	}

	return false
}
