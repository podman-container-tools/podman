// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"maps"
	"reflect"
	"slices"
	"sort"
	"strconv"

	"github.com/go-openapi/spec"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
)

// allOfMemberKind classifies a member of an allOf by what it adds to the composed schema.
type allOfMemberKind uint8

const (
	// allOfMemberRef is a $ref to a definition.
	allOfMemberRef allOfMemberKind = iota + 1
	// allOfMemberExternal is a type set by x-go-type.
	allOfMemberExternal
	// allOfMemberNested is a nested allOf.
	allOfMemberNested
	// allOfMemberObject is an inline object: properties, additionalProperties, a discriminator or x-go-map.
	allOfMemberObject
	// allOfMemberTyped is any other inline type: a primitive, an array, a format, anyOf, oneOf or not.
	allOfMemberTyped
	// allOfMemberAnnotation has only annotations and extensions. It is inlined into the composed schema.
	allOfMemberAnnotation
	// allOfMemberValidation has validations, and no type. It is inlined into the composed schema.
	allOfMemberValidation
)

// IsInlined tells if the member is merged into the composed schema, instead of being a part of the composed type.
func (k allOfMemberKind) IsInlined() bool {
	return k == allOfMemberAnnotation || k == allOfMemberValidation
}

// classifyAllOfMember returns the kind of an allOf member.
//
// "type: object" alone does not make a member an object: in a composition, every member describes the same object.
// The member is an object when it renders as a map, as the type resolver decides with objectAsMap
// (--with-object-as-map): see [wantsMap].
func classifyAllOfMember(member *spec.Schema, objectAsMap bool) allOfMemberKind {
	switch {
	case member.Ref.String() != "":
		return allOfMemberRef
	case hasExtension(member, extensions.GoType):
		return allOfMemberExternal
	case len(member.AllOf) > 0:
		return allOfMemberNested
	case len(member.Properties) > 0 || member.AdditionalProperties != nil || len(member.PatternProperties) > 0 ||
		member.Discriminator != "" || wantsMap(member, objectAsMap):
		return allOfMemberObject
	case (len(member.Type) > 0 && !isObjectType(member.Type)) || member.Format != "" || member.Items != nil ||
		member.AdditionalItems != nil || len(member.AnyOf) > 0 || len(member.OneOf) > 0 || member.Not != nil:
		return allOfMemberTyped
	case hasAllOfValidations(member):
		return allOfMemberValidation
	default:
		return allOfMemberAnnotation
	}
}

// builtAllOfMembers returns the index in schema.AllOf of each member that buildAllOf builds, in order. The GenSchema
// of the composed type has one allOf member for each.
func builtAllOfMembers(schema *spec.Schema, objectAsMap bool) []int {
	indices := make([]int, 0, len(schema.AllOf))
	for i := range schema.AllOf {
		if !classifyAllOfMember(&schema.AllOf[i], objectAsMap).IsInlined() {
			indices = append(indices, i)
		}
	}

	return indices
}

func hasExtension(schema *spec.Schema, name string) bool {
	_, ok := schema.Extensions[name]

	return ok
}

func isObjectType(types spec.StringOrArray) bool {
	return len(types) == 1 && types[0] == object
}

func hasAllOfValidations(schema *spec.Schema) bool {
	v := schema.Validations()

	return len(schema.Required) > 0 || v.HasNumberValidations() || v.HasStringValidations() ||
		v.HasArrayValidations() || v.HasEnum() || v.HasObjectValidations()
}

// hasOwnShape tells if a composed schema declares a structure next to its allOf. Such a schema keeps its allOf:
// lifting a member would drop the structure.
func hasOwnShape(schema *spec.Schema) bool {
	return len(schema.Properties) > 0 || len(schema.PatternProperties) > 0 || schema.Items != nil ||
		(schema.AdditionalProperties != nil && (schema.AdditionalProperties.Allows || schema.AdditionalProperties.Schema != nil))
}

// inlineAllOfMembers merges the annotation and validation members of an allOf into the composed schema.
//
// The merged members stay in the allOf, so the other members keep their index and their name. The steps that build
// the members skip them.
//
// The composed schema keeps its own values: a member value that differs is ignored, with a warning for a validation
// or an extension. A required name
// goes to the schema that declares the property: the composed schema itself, or an inline object member. The
// generated code cannot enforce a name declared elsewhere, such as in a $ref member: this emits a warning.
//
// The schema is shared with the spec: inlineAllOfMembers copies the maps and slices it changes.
func (sg *schemaGenContext) inlineAllOfMembers() {
	if len(sg.Schema.AllOf) == 0 {
		return
	}

	name := sg.Container
	if name == "" {
		name = sg.Name
	}

	var cloned bool
	for i := range sg.Schema.AllOf {
		member := sg.Schema.AllOf[i]
		if !classifyAllOfMember(&member, sg.TypeResolver.objectAsMap).IsInlined() {
			continue
		}

		for _, key := range fillAnnotations(&sg.Schema, &member) {
			sg.diagnostics.reportf(SeverityWarning, CodeAllOfConflict, "",
				"allOf[%d] in %q sets %s, which the composed schema sets to another value: the composed value is kept",
				i, name, key)
		}

		for _, required := range member.Required {
			if !cloned {
				sg.Schema.AllOf = slices.Clone(sg.Schema.AllOf)
				cloned = true
			}
			if !routeRequired(&sg.Schema, required) {
				sg.diagnostics.reportf(SeverityWarning, CodeAllOfRequired, "",
					"allOf[%d] in %q requires %q, which neither the composed schema nor an inline member declares: "+
						"the generated code does not enforce it", i, name, required)
			}
		}
	}
}

// routeRequired adds name to the required list of the schema that declares it: the composed schema, or an inline
// object member. It returns false when none declares it.
//
// The caller has cloned composed.AllOf.
func routeRequired(composed *spec.Schema, name string) bool {
	if _, ok := composed.Properties[name]; ok {
		composed.Required = appendRequired(composed.Required, name)

		return true
	}

	for j := range composed.AllOf {
		member := &composed.AllOf[j]
		if member.Ref.String() != "" {
			continue
		}
		if _, ok := member.Properties[name]; ok {
			member.Required = appendRequired(member.Required, name)

			return true
		}
	}

	return false
}

// appendRequired returns a new slice with name added, unless required already has it.
func appendRequired(required []string, name string) []string {
	if slices.Contains(required, name) {
		return required
	}

	return append(slices.Clip(required), name)
}

// fillAnnotations copies into composed the annotations, validations and extensions of member that composed does not
// set. It returns the keys that both set to different values. It does not copy required.
func fillAnnotations(composed, member *spec.Schema) []string {
	var conflicts []string
	fill := func(key string, isSet, differs bool, set func()) {
		switch {
		case !isSet:
			set()
		case differs:
			conflicts = append(conflicts, key)
		}
	}

	// the composed schema keeps its own documentation without a warning: no generated code depends on it
	if composed.Description == "" {
		composed.Description = member.Description
	}
	if composed.Title == "" {
		composed.Title = member.Title
	}
	fill("default", composed.Default != nil, member.Default != nil && !reflect.DeepEqual(composed.Default, member.Default),
		func() { composed.Default = member.Default })
	fill("example", composed.Example != nil, member.Example != nil && !reflect.DeepEqual(composed.Example, member.Example),
		func() { composed.Example = member.Example })
	if member.ExternalDocs != nil && composed.ExternalDocs == nil {
		composed.ExternalDocs = member.ExternalDocs
	}
	if member.XML != nil && composed.XML == nil {
		composed.XML = member.XML
	}
	composed.ReadOnly = composed.ReadOnly || member.ReadOnly

	conflicts = append(conflicts, fillValidations(composed, member)...)

	for _, key := range slices.Sorted(maps.Keys(member.Extensions)) {
		value := member.Extensions[key]
		existing, isSet := composed.Extensions[key]
		fill(key, isSet, !reflect.DeepEqual(existing, value), func() {
			composed.Extensions = maps.Clone(composed.Extensions)
			if composed.Extensions == nil {
				composed.Extensions = make(spec.Extensions, len(member.Extensions))
			}
			composed.Extensions[key] = value
		})
	}

	return conflicts
}

// fillValidations copies into composed the validations of member that composed does not set. It returns the
// validations that both set to different values.
func fillValidations(composed, member *spec.Schema) []string {
	have := composed.Validations()
	add := member.Validations()
	var conflicts []string

	fillPtr := func(key string, dst **float64, src *float64) {
		switch {
		case src == nil:
		case *dst == nil:
			*dst = src
		case **dst != *src:
			conflicts = append(conflicts, key)
		}
	}
	fillInt := func(key string, dst **int64, src *int64) {
		switch {
		case src == nil:
		case *dst == nil:
			*dst = src
		case **dst != *src:
			conflicts = append(conflicts, key)
		}
	}

	if add.Maximum != nil && have.Maximum == nil {
		have.ExclusiveMaximum = add.ExclusiveMaximum
	}
	fillPtr("maximum", &have.Maximum, add.Maximum)
	if add.Minimum != nil && have.Minimum == nil {
		have.ExclusiveMinimum = add.ExclusiveMinimum
	}
	fillPtr("minimum", &have.Minimum, add.Minimum)
	fillPtr("multipleOf", &have.MultipleOf, add.MultipleOf)
	fillInt("maxLength", &have.MaxLength, add.MaxLength)
	fillInt("minLength", &have.MinLength, add.MinLength)
	fillInt("maxItems", &have.MaxItems, add.MaxItems)
	fillInt("minItems", &have.MinItems, add.MinItems)
	fillInt("maxProperties", &have.MaxProperties, add.MaxProperties)
	fillInt("minProperties", &have.MinProperties, add.MinProperties)

	switch {
	case add.Pattern == "":
	case have.Pattern == "":
		have.Pattern = add.Pattern
	case have.Pattern != add.Pattern:
		conflicts = append(conflicts, "pattern")
	}
	switch {
	case len(add.Enum) == 0:
	case len(have.Enum) == 0:
		have.Enum = add.Enum
	case !reflect.DeepEqual(have.Enum, add.Enum):
		conflicts = append(conflicts, "enum")
	}
	have.UniqueItems = have.UniqueItems || add.UniqueItems

	composed.SetValidations(have)

	return conflicts
}

// withoutAllOf returns composed without its allOf, all of whose members are inlined. It takes "type: object" from
// the members when composed has no type.
func withoutAllOf(composed spec.Schema) spec.Schema {
	members := composed.AllOf
	composed.AllOf = nil
	if len(composed.Type) > 0 {
		return composed
	}
	for i := range members {
		if isObjectType(members[i].Type) {
			composed.Type = members[i].Type

			break
		}
	}

	return composed
}

// liftedAllOfMember returns the member that a composed schema reduces to, and true. This is the case when the
// composed schema has no structure of its own, and all members but one are inlined. The one left must be a named
// object or a primitive: lifting an inline object would render an inline struct.
//
// It returns false when a member is a discriminated base type: the composed schema is a subtype, and lifting the base
// would turn it into an interface.
func (sg *schemaGenContext) liftedAllOfMember() (spec.Schema, bool, error) {
	if hasOwnShape(&sg.Schema) {
		return spec.Schema{}, false, nil
	}

	var lifted *spec.Schema
	for i := range sg.Schema.AllOf {
		member := sg.Schema.AllOf[i]
		if classifyAllOfMember(&member, sg.TypeResolver.objectAsMap).IsInlined() {
			continue // merged into the composed schema: not resolved alone, and never a base type
		}
		tpe, err := sg.TypeResolver.ResolveSchema(&member, true, true)
		if err != nil {
			return spec.Schema{}, false, err
		}
		if tpe.IsBaseType {
			return spec.Schema{}, false, nil
		}
		if lifted != nil {
			return spec.Schema{}, false, nil // several members define the type: a real composition
		}
		if (tpe.IsAnonymous || !tpe.IsComplexObject) && !tpe.IsPrimitive {
			return spec.Schema{}, false, nil
		}
		lifted = &member
	}

	if lifted == nil {
		return spec.Schema{}, false, nil
	}

	return *lifted, true, nil
}

// allOfKeys holds the JSON names that the members of a composed type declare, and which members keep the keys they do
// not declare.
type allOfKeys struct {
	built    []int                 // index in the spec allOf of each built member
	declared []map[string]struct{} // JSON names declared by each built member
	captures []bool                // the built member keeps unknown keys: a map
	external []bool                // the built member is an external type: its JSON names are not known
	whole    []bool                // the built member is a polymorphic type: its factory decodes the whole object
}

// markMemberKeys tells each member of the composed type which keys it receives, and sets the strict check of the
// composed type under --strict-additional-properties.
//
// members are the allOf members as written in the spec, before buildAllOf replaces some of them by a $ref to a new
// type. The GenSchema of the composed type has one allOf member for each built member, in order.
func (sg *schemaGenContext) markMemberKeys(members []spec.Schema) {
	objectAsMap := sg.TypeResolver.objectAsMap
	built := builtAllOfMembers(&spec.Schema{SchemaProps: spec.SchemaProps{AllOf: members}}, objectAsMap)
	if len(built) != len(sg.GenSchema.AllOf) {
		return
	}

	root := sg.TypeResolver.Doc.Spec()
	keys := allOfKeys{
		built:    built,
		declared: make([]map[string]struct{}, len(built)),
		captures: make([]bool, len(built)),
		external: make([]bool, len(built)),
		whole:    make([]bool, len(built)),
	}
	for position, i := range built {
		keys.declared[position] = make(map[string]struct{})
		collectDeclaredKeys(root, &members[i], keys.declared[position], make(map[string]struct{}))
		keys.captures[position] = capturesKeys(root, &members[i], objectAsMap, make(map[string]struct{}))
		keys.external[position] = classifyAllOfMember(&members[i], objectAsMap) == allOfMemberExternal
		keys.whole[position] = sg.GenSchema.AllOf[position].IsBaseType
	}

	ownMap := hasOwnMap(&sg.Schema)
	if ownMap {
		// the map of the composed type keeps the keys that no member declares: makeGenSchema names the field
		sg.GenSchema.UndeclaredKeys = &GenUndeclaredKeys{Declared: slices.Sorted(maps.Keys(sg.declaredKeys(keys, -1)))}
	}
	sg.markCapturingMembers(keys, ownMap)
	sg.markYAMLInline(built, members)
	if sg.StrictAdditionalProperties {
		sg.markStrictMembers(keys, members, ownMap)
	}
}

// hasOwnMap tells if schema keeps the keys it does not declare in a map of its own: additionalProperties is true or a
// schema.
func hasOwnMap(schema *spec.Schema) bool {
	additional := schema.AdditionalProperties

	return additional != nil && (additional.Allows || additional.Schema != nil)
}

// markCapturingMembers marks the members that keep the keys they do not declare. Without it, such a member receives
// the properties of the other members: a map of integers fails to decode a string property, and a map of any writes
// the property twice.
//
// The first such member keeps the keys that no member declares (SiblingKeys). The next ones receive only the keys
// they declare (OwnKeysOnly), so that each key is held by one member. When the composed type has a map of its own
// (ownMap), its map keeps these keys, and every capturing member receives only the keys it declares.
//
// A polymorphic member is never filtered: its factory, Unmarshal<Base>, decodes the whole object.
func (sg *schemaGenContext) markCapturingMembers(keys allOfKeys, ownMap bool) {
	keeper := ownMap // a map already keeps the keys that no member declares
	for position := range keys.built {
		if !keys.captures[position] || keys.whole[position] {
			continue
		}

		member := &sg.GenSchema.AllOf[position]
		if keeper {
			if member.IsAnonymous && len(member.Properties) > 0 {
				continue // its struct ignores the keys it does not declare, and its map stays empty
			}
			member.CapturesKeys = true
			member.OwnKeysOnly = true
			member.OwnKeys = slices.Sorted(maps.Keys(keys.declared[position]))

			continue
		}
		keeper = true

		siblings := sg.declaredKeys(keys, position)
		for name := range keys.declared[position] {
			delete(siblings, name) // a property declared twice goes to both members
		}
		if len(siblings) == 0 {
			continue // no other member declares a key: the member decodes the whole object
		}
		member.CapturesKeys = true
		member.SiblingKeys = slices.Sorted(maps.Keys(siblings))
	}
}

// markStrictMembers sets the strict check of the composed type, under --strict-additional-properties.
//
// The composed type rejects the keys that neither it nor a member declares ([GenUndeclaredKeys.Reject]): the union of the members' properties, as
// unevaluatedProperties does in later JSON Schema drafts. A member decodes strictly too, so it receives only the keys
// it declares.
//
// The composed type does not check keys when it or a member keeps unknown keys in a map (ownMap), or when a member
// is an external type, whose JSON names are not known.
//
// Nor does it check keys when a member is polymorphic: the keys of each subtype are not known here. Such a member
// receives all keys but those that only the other members declare (SiblingKeys), and the factory of its base type
// rejects the keys that the subtype does not declare.
func (sg *schemaGenContext) markStrictMembers(keys allOfKeys, members []spec.Schema, ownMap bool) {
	strict := !ownMap && !slices.Contains(keys.captures, true) && !slices.Contains(keys.external, true) &&
		!slices.Contains(keys.whole, true)
	if strict {
		sg.GenSchema.UndeclaredKeys = &GenUndeclaredKeys{
			Declared: slices.Sorted(maps.Keys(sg.declaredKeys(keys, -1))),
			Reject:   true,
		}
		sg.warnStrictAllOf(members)
	}

	for position, i := range keys.built {
		member := &sg.GenSchema.AllOf[position]
		if keys.whole[position] {
			siblings := sg.declaredKeys(keys, position)
			for name := range keys.declared[position] {
				delete(siblings, name)
			}
			member.SiblingKeys = slices.Sorted(maps.Keys(siblings))

			continue
		}
		if member.CapturesKeys || keys.captures[position] {
			continue // the map takes the keys it receives
		}
		switch classifyAllOfMember(&members[i], sg.TypeResolver.objectAsMap) {
		case allOfMemberRef, allOfMemberNested:
			// a generated type, which decodes strictly
			member.OwnKeysOnly = true
			member.OwnKeys = slices.Sorted(maps.Keys(keys.declared[position]))
		default:
			// an inline object decodes into a struct that ignores unknown keys; other members are not objects
		}
	}
}

// declaredKeys returns the JSON names that the composed schema and its members declare, except the member at
// position. Use -1 for all members.
func (sg *schemaGenContext) declaredKeys(keys allOfKeys, position int) map[string]struct{} {
	union := make(map[string]struct{}, len(sg.Schema.Properties))
	for name := range sg.Schema.Properties {
		union[name] = struct{}{}
	}
	for other := range keys.built {
		if other != position {
			maps.Copy(union, keys.declared[other])
		}
	}

	return union
}

// warnStrictAllOf warns about additionalProperties: false on the composed schema or on a member. In JSON Schema
// draft 4, it rejects the properties that the other members declare: such a composition accepts no object with
// properties from two members. The generated code checks the union of the members' properties instead.
func (sg *schemaGenContext) warnStrictAllOf(members []spec.Schema) {
	name := sg.Container
	if name == "" {
		name = sg.Name
	}

	if forbidsAdditionalProperties(&sg.Schema) {
		sg.diagnostics.reportf(SeverityWarning, CodeAllOfAdditionalProperties, "",
			"%q has additionalProperties: false next to its allOf: in JSON Schema, it rejects the properties of the "+
				"allOf members; the generated code rejects only the keys that no member declares", name)
	}

	root := sg.TypeResolver.Doc.Spec()
	for i := range members {
		member := &members[i]
		if target, ok := followRef(root, member, make(map[string]struct{})); ok {
			member = target
		}
		if forbidsAdditionalProperties(member) {
			sg.diagnostics.reportf(SeverityWarning, CodeAllOfAdditionalProperties, "",
				"allOf[%d] in %q has additionalProperties: false: in JSON Schema, it rejects the properties of the "+
					"other members; the generated code rejects only the keys that no member declares", i, name)
		}
	}
}

// forbidsAdditionalProperties tells if schema says additionalProperties: false.
func forbidsAdditionalProperties(schema *spec.Schema) bool {
	additional := schema.AdditionalProperties

	return additional != nil && !additional.Allows && additional.Schema == nil
}

// collectDeclaredKeys adds to keys the JSON names of the properties that schema declares, following $ref and allOf.
// visited holds the $ref already followed.
func collectDeclaredKeys(root *spec.Swagger, schema *spec.Schema, keys, visited map[string]struct{}) {
	if target, ok := followRef(root, schema, visited); ok {
		collectDeclaredKeys(root, target, keys, visited)

		return
	}

	for name := range schema.Properties {
		keys[name] = struct{}{}
	}
	if schema.Discriminator != "" {
		keys[schema.Discriminator] = struct{}{} // an invalid spec may name a discriminator that is not a property
	}
	for i := range schema.AllOf {
		collectDeclaredKeys(root, &schema.AllOf[i], keys, visited)
	}
}

// declaresProperty tells if schema, its allOf members or the definitions they refer to declare the property name.
func declaresProperty(root *spec.Swagger, schema *spec.Schema, name string, visited map[string]struct{}) bool {
	if target, ok := followRef(root, schema, visited); ok {
		return declaresProperty(root, target, name, visited)
	}
	if _, ok := schema.Properties[name]; ok {
		return true
	}
	for i := range schema.AllOf {
		if declaresProperty(root, &schema.AllOf[i], name, visited) {
			return true
		}
	}

	return false
}

// capturesKeys tells if schema keeps the JSON keys it does not declare: a map, or an allOf with a map member. An
// external type (x-go-type) is not known: it does not capture keys.
func capturesKeys(root *spec.Swagger, schema *spec.Schema, objectAsMap bool, visited map[string]struct{}) bool {
	if target, ok := followRef(root, schema, visited); ok {
		return capturesKeys(root, target, objectAsMap, visited)
	}
	if schema.Ref.String() != "" || hasExtension(schema, extensions.GoType) {
		return false
	}

	if additional := schema.AdditionalProperties; additional != nil && (additional.Allows || additional.Schema != nil) {
		return true
	}
	if wantsMap(schema, objectAsMap) {
		return true
	}
	for i := range schema.AllOf {
		member := &schema.AllOf[i]
		if !classifyAllOfMember(member, objectAsMap).IsInlined() && capturesKeys(root, member, objectAsMap, visited) {
			return true
		}
	}

	return false
}

// followRef returns the schema that the $ref of schema points to. It returns false when schema has no $ref, when the
// $ref does not resolve, or when it was already followed.
func followRef(root *spec.Swagger, schema *spec.Schema, visited map[string]struct{}) (*spec.Schema, bool) {
	ref := schema.Ref.String()
	if ref == "" {
		return nil, false
	}
	if _, seen := visited[ref]; seen {
		return nil, false
	}
	visited[ref] = struct{}{}

	target, err := spec.ResolveRef(root, &schema.Ref)
	if err != nil || target == nil {
		return nil, false
	}

	return target, true
}

// liftSpecialAllOf replaces an allOf by its member, when all other members are inlined (see
// [schemaGenContext.inlineAllOfMembers]). The typical case is a $ref with a description or x-nullable next to it.
//
// The schema keeps its own annotations, validations and extensions. It is nullable if a member is nullable.
func (sg *schemaGenContext) liftSpecialAllOf() error {
	if len(sg.Schema.AllOf) > 0 && len(builtAllOfMembers(&sg.Schema, sg.TypeResolver.objectAsMap)) == 0 {
		// every member is inlined: the schema renders as if it had no allOf
		sg.Schema = withoutAllOf(sg.Schema)

		return nil
	}

	const boundConsideredSingleBranch = 2
	if len(sg.Schema.AllOf) < boundConsideredSingleBranch {
		return nil
	}

	member, ok, err := sg.liftedAllOfMember()
	if err != nil || !ok {
		return err
	}

	var nullable bool
	for i := range sg.Schema.AllOf {
		if sg.TypeResolver.isNullable(&sg.Schema.AllOf[i]) {
			nullable = true
		}
	}

	lifted := sg.Schema
	lifted.AllOf = nil
	lifted.Ref = member.Ref
	lifted.Type = member.Type
	lifted.Format = member.Format
	_ = fillAnnotations(&lifted, &member) // the composed schema keeps its own values

	sg.Schema = lifted
	sg.GenSchema.IsNullable = nullable

	return nil
}

// liftSingleRefAllOfChildren replaces each child schema that is an allOf with a single $ref to a type that is not an
// object by the $ref itself. The children are the properties, the items, additionalProperties and additionalItems.
//
// Specs use this form to put siblings, such as a description or x-nullable, next to a $ref. Without the lift, the
// child becomes a struct embedding the type, which does not marshal as the type: a string enum is written as
// {"MyEnum":"value"}.
//
// The allOf may also have members that only set x-nullable. A nullable property becomes allOf: [$ref, {x-nullable:
// true}], which [schemaGenContext.liftSpecialAllOf] renders as a pointer. Other children keep x-nullable next to the
// $ref: a map value honors it, an array item does not.
//
// A property that refers to an object is lifted too: as an anonymous struct embedding the type, encoding/json before
// Go 1.27 would not call the UnmarshalJSON method of the type. The schema itself is not lifted: a top-level definition
// keeps its struct, and its generated JSON methods marshal it correctly.
//
// The children are shared with the spec: the lift copies the maps and pointers it changes.
func (sg *schemaGenContext) liftSingleRefAllOfChildren() error {
	if err := sg.liftSingleRefAllOfProperties(); err != nil {
		return err
	}
	if err := sg.liftSingleRefAllOfItems(); err != nil {
		return err
	}

	for _, child := range []**spec.SchemaOrBool{&sg.Schema.AdditionalProperties, &sg.Schema.AdditionalItems} {
		if *child == nil || (*child).Schema == nil {
			continue
		}
		lifted, ok, err := sg.liftedSingleRefAllOf((*child).Schema, false)
		if err != nil {
			return err
		}
		if ok {
			*child = &spec.SchemaOrBool{Allows: true, Schema: &lifted}
		}
	}

	return nil
}

func (sg *schemaGenContext) liftSingleRefAllOfProperties() error {
	var props spec.SchemaProperties
	for k, v := range sg.Schema.Properties {
		lifted, ok, err := sg.liftedSingleRefAllOf(&v, true)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if props == nil {
			props = maps.Clone(sg.Schema.Properties)
		}
		props[k] = lifted
	}
	if props != nil {
		sg.Schema.Properties = props
	}

	return nil
}

func (sg *schemaGenContext) liftSingleRefAllOfItems() error {
	items := sg.Schema.Items
	if items == nil {
		return nil
	}

	if items.Schema != nil {
		lifted, ok, err := sg.liftedSingleRefAllOf(items.Schema, false)
		if err != nil {
			return err
		}
		if ok {
			sg.Schema.Items = &spec.SchemaOrArray{Schema: &lifted}
		}

		return nil
	}

	var tuple []spec.Schema
	for i := range items.Schemas {
		lifted, ok, err := sg.liftedSingleRefAllOf(&items.Schemas[i], false)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if tuple == nil {
			tuple = slices.Clone(items.Schemas)
		}
		tuple[i] = lifted
	}
	if tuple != nil {
		sg.Schema.Items = &spec.SchemaOrArray{Schemas: tuple}
	}

	return nil
}

// liftedSingleRefAllOf returns the schema that replaces child. It returns false when child is not an allOf with a
// single $ref to a type that is not an object, or needs no change.
func (sg *schemaGenContext) liftedSingleRefAllOf(child *spec.Schema, isProperty bool) (spec.Schema, bool, error) {
	if isProperty {
		collapsed := collapsedAllOf(child)
		child = &collapsed
	}
	ref, nullable, ok := singleRefAllOf(sg.TypeResolver, child)
	if !ok {
		return spec.Schema{}, false, nil
	}

	target := spec.Schema{SchemaProps: spec.SchemaProps{Ref: ref}}
	tpe, err := sg.TypeResolver.ResolveSchema(&target, true, true)
	if err != nil {
		return spec.Schema{}, false, err
	}
	if !isProperty && (tpe.IsBaseType || (tpe.IsComplexObject && !tpe.IsMap)) {
		// an object item or value is hoisted to a named type, which has the JSON methods of an allOf
		return spec.Schema{}, false, nil
	}

	const nullableForm = 2 // the [$ref, {x-nullable: true}] form, which liftSpecialAllOf already renders
	if isProperty && nullable && len(child.AllOf) == nullableForm {
		return spec.Schema{}, false, nil
	}

	// keep the annotations and extensions of the child
	lifted := *child
	lifted.Extensions = maps.Clone(child.Extensions)
	delete(lifted.Extensions, extensions.Nullable)
	delete(lifted.Extensions, extensions.IsNullable)

	switch {
	case isProperty && nullable:
		lifted.AllOf = []spec.Schema{target, {VendorExtensible: spec.VendorExtensible{
			Extensions: spec.Extensions{extensions.Nullable: true},
		}}}
	case nullable:
		lifted.AllOf = nil
		lifted.Ref = ref
		lifted.AddExtension(extensions.Nullable, true)
	default:
		lifted.AllOf = nil
		lifted.Ref = ref
	}

	return lifted, true, nil
}

// singleRefAllOf returns the $ref of a schema that is only an allOf with a single $ref, and members that only set
// x-nullable. It tells whether the schema or one of these members is nullable.
func singleRefAllOf(resolver *typeResolver, schema *spec.Schema) (ref spec.Ref, nullable, ok bool) {
	if len(schema.AllOf) == 0 {
		return ref, false, false
	}
	// a shape or a validation next to the allOf composes with the $ref: keep the composition
	shape := *schema
	shape.AllOf = nil
	if !isShapeless(&shape) {
		return ref, false, false
	}

	nullable, _ = resolver.isNullableOverride(schema)
	for i := range schema.AllOf {
		member := &schema.AllOf[i]
		if member.Ref.String() != "" {
			if ref.String() != "" {
				return spec.Ref{}, false, false // several $ref: a real composition
			}
			ref = member.Ref

			continue
		}

		// any other member must only mark the $ref as nullable
		memberNullable, isMarker := resolver.isNullableOverride(member)
		if !isMarker || len(member.Extensions) != 1 || !isShapeless(member) {
			return spec.Ref{}, false, false
		}
		nullable = nullable || memberNullable
	}

	return ref, nullable, ref.String() != ""
}

// isShapeless reports whether a schema has no type, no $ref, no structure and no validation.
// collapsedAllOf returns a copy of schema without the wrappers around its allOf: type: object next to the allOf, and
// an allOf whose only member is a shapeless allOf, e.g. allOf: [{allOf: [$ref]}]. The members already make the schema
// an object, and the wrappers would otherwise render as anonymous structs embedding the members.
func collapsedAllOf(schema *spec.Schema) spec.Schema {
	collapsed := *schema
	if len(collapsed.AllOf) == 0 {
		return collapsed
	}
	if isObjectType(collapsed.Type) {
		collapsed.Type = nil
	}

	for len(collapsed.AllOf) == 1 && len(collapsed.AllOf[0].AllOf) > 0 {
		wrapper := collapsed.AllOf[0]
		members := wrapper.AllOf
		wrapper.AllOf = nil
		if isObjectType(wrapper.Type) {
			wrapper.Type = nil
		}
		if !isShapeless(&wrapper) || len(wrapper.Extensions) > 0 {
			break
		}
		collapsed.AllOf = members
	}

	return collapsed
}

func isShapeless(schema *spec.Schema) bool {
	v := schema.Validations()

	return len(schema.Type) == 0 && schema.Ref.String() == "" && len(schema.Properties) == 0 && len(schema.AllOf) == 0 &&
		len(schema.AnyOf) == 0 && len(schema.OneOf) == 0 && schema.Not == nil && schema.Items == nil &&
		schema.AdditionalProperties == nil && len(schema.PatternProperties) == 0 && schema.Discriminator == "" &&
		!v.HasNumberValidations() && !v.HasStringValidations() && !v.HasArrayValidations() && !v.HasEnum() &&
		!v.HasObjectValidations()
}

// buildAllOf builds one GenSchema per allOf member that is not inlined, and merges its properties and validations
// into the composed type. A nested allOf member, or an inline member that is an array, a primitive or any, becomes a
// new type named <Name>AllOf<i>, and the member becomes a $ref to it.
//
// The composed type is nullable unless x-nullable or x-isnullable says otherwise.
//
//nolint:gocognit // maintainers: refactor
func (sg *schemaGenContext) buildAllOf() error {
	if len(sg.Schema.AllOf) == 0 {
		return nil
	}

	var hasArray, hasNonArray int

	sort.Sort(sg.GenSchema.AllOf)
	if sg.Container == "" {
		sg.Container = sg.Name
	}
	members := slices.Clone(sg.Schema.AllOf)
	// the loop replaces some members by a $ref to a new type: work on a copy, since the slice is shared with the spec
	sg.Schema.AllOf = slices.Clone(sg.Schema.AllOf)
	defer sg.markMemberKeys(members)
	// the properties of the inline members are fields of this type: name them all before the loop hoists members
	if err := sg.resolveStructNames(); err != nil {
		return err
	}
	for i, schema := range sg.Schema.AllOf {
		sch := schema
		if classifyAllOfMember(&sch, sg.TypeResolver.objectAsMap).IsInlined() {
			continue // merged into the composed schema
		}
		tpe, ert := sg.TypeResolver.ResolveSchema(&sch, sch.Ref.String() == "", false)
		if ert != nil {
			return ert
		}

		// check for multiple arrays in allOf branches.
		// Although a valid JSON-Schema construct, it is not suited for serialization.
		// This is the same if we attempt to serialize an array with another object.
		// We issue a generation warning on this.
		if tpe.IsArray {
			hasArray++
		} else {
			hasNonArray++
		}
		// a map without properties in an inline member of a base or intermediate type stays inline: the impl struct holds it
		flatMap := sch.Ref.String() == "" && sch.AdditionalProperties != nil && sg.Name == sg.TypeResolver.ModelName &&
			sg.polymorphism.Role(sg.TypeResolver.ModelName).IsPolymorphic()
		if (tpe.IsAnonymous && len(sch.AllOf) > 0) || (sch.Ref.String() == "" && !flatMap && !isExternal(sch) && !tpe.IsComplexObject && (tpe.IsArray || tpe.IsInterface || tpe.IsPrimitive)) {
			// cases where anonymous structures cause the creation of a new type:
			// - nested allOf: this one is itself a AllOf: build a new type for it
			// - anonymous simple types for edge cases: array, primitive, any
			// NOTE: when branches are aliased or anonymous, the nullable property in the branch type is lost.
			name := sg.mangler.VarName(goName(&sch, sg.makeRefName()+"AllOf"+strconv.Itoa(i)))
			ng := sg.makeNewStruct(name, sch)
			if err := ng.makeGenSchema(); err != nil {
				return err
			}

			newsch := spec.RefProperty("#/definitions/" + ng.Name)
			sg.Schema.AllOf[i] = *newsch

			pg := sg.NewCompositionBranch(*newsch, i)
			if err := pg.makeGenSchema(); err != nil {
				return err
			}

			// lift extra schemas & validations from new type
			pg.MergeResult(ng, true)

			// lift validations when complex or ref'ed:
			// - parent always calls its Validatable child
			// - child may or may not have validations
			//
			// Exception: child is not Validatable when interface or stream
			if !pg.GenSchema.IsInterface && !pg.GenSchema.IsStream {
				sg.GenSchema.HasValidations = true
			}

			// add the newly created type to the list of schemas to be rendered inline
			pg.ExtraSchemas[ng.Name] = ng.GenSchema

			sg.MergeResult(pg, true)

			sg.GenSchema.AllOf = append(sg.GenSchema.AllOf, pg.GenSchema)

			continue
		}

		comprop := sg.NewCompositionBranch(sch, i)
		if sch.Ref.String() == "" {
			// the properties of an inline member are fields of this type
			comprop.structNames = sg.structNames
		}
		if err := comprop.makeGenSchema(); err != nil {
			return err
		}
		if comprop.GenSchema.IsMap && comprop.GenSchema.HasAdditionalProperties && comprop.GenSchema.AdditionalProperties != nil && !comprop.GenSchema.IsInterface {
			// the anonymous branch is a map for AdditionalProperties: rewrite value expression
			comprop.GenSchema.ValueExpression = comprop.GenSchema.ValueExpression + "." + comprop.GenSchema.GoName
			comprop.GenSchema.AdditionalProperties.ValueExpression = comprop.GenSchema.ValueExpression + "[" + comprop.GenSchema.AdditionalProperties.KeyVar + "]"
		}

		// lift validations when complex or ref'ed, unless the external type disables validation
		if (comprop.GenSchema.IsComplexObject || comprop.Schema.Ref.String() != "") &&
			!comprop.GenSchema.IsInterface && !comprop.GenSchema.IsStream {
			comprop.GenSchema.HasValidations = true
		}
		if comprop.GenSchema.SkipExternalValidation {
			// neither a call to Validate nor a check of the format, e.g. for strfmt.DateTime
			comprop.GenSchema.HasValidations = false
			comprop.GenSchema.HasContextValidations = false
		}
		sg.MergeResult(comprop, true)
		sg.GenSchema.AllOf = append(sg.GenSchema.AllOf, comprop.GenSchema)
	}

	if hasArray > 1 || (hasArray > 0 && hasNonArray > 0) {
		sg.diagnostics.reportf(SeverityWarning, CodeAllOfConflict, "",
			"allOf in %q has conflicting array definitions: its JSON serialization is not supported", sg.Container)
	}

	// AllOf types are always considered nullable, except when an extension says otherwise
	if override, ok := sg.TypeResolver.isNullableOverride(&sg.Schema); ok {
		sg.GenSchema.IsNullable = override
	} else {
		sg.GenSchema.IsNullable = true
	}

	// prevent IsAliased to bubble up (e.g. when a single branch is itself aliased)
	const boundConsideredSingleBranch = 2
	sg.GenSchema.IsAliased = sg.GenSchema.IsAliased && len(sg.GenSchema.AllOf) < boundConsideredSingleBranch

	return nil
}

// embedsRefMember tells if the allOf of sch, or of one of its inline members, has a $ref member that the Go type
// of sch embeds.
//
// encoding/json before Go 1.27 does not call the UnmarshalJSON method that an anonymous struct promotes from an
// embedded type, and no Go version calls it when two members declare one: such a schema needs a named type, with the
// JSON methods of an allOf. A single $ref with inlined members is lifted to the $ref instead, see
// [schemaGenContext.liftSpecialAllOf].
func embedsRefMember(sch *spec.Schema, objectAsMap bool) bool {
	built := builtAllOfMembers(sch, objectAsMap)
	if len(built) == 1 && sch.AllOf[built[0]].Ref.String() != "" {
		return false
	}

	for _, i := range built {
		member := &sch.AllOf[i]
		if member.Ref.String() != "" || embedsRefMember(member, objectAsMap) {
			return true
		}
	}

	return false
}
