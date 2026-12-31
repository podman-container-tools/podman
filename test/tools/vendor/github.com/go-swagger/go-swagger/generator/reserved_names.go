// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/go-openapi/spec"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/goident"
	"github.com/go-swagger/go-swagger/generator/internal/naming"
)

// ErrNameConflict is returned with [GenOpts.StopOnNameConflict] when a name from the spec takes the name of a method
// or a field that the templates generate on the same type.
var ErrNameConflict = errors.New("name conflict")

// Suffixes added to the Go name of a member that takes a reserved name, e.g. ValidateField.
const (
	propertySuffix  = "Field"
	parameterSuffix = "Param"
	headerSuffix    = "Header"
)

// reservedNames maps a Go name to the method or field that the templates generate with this name,
// e.g. "Validate" to "method Validate".
//
// IMPORTANT: the functions that fill these lists must change with the templates. When you add an exported method or
// field to a template, on a type that also holds fields generated from the spec (model, parameters, responses, URL
// builder), add its name to the matching function:
//
//   - [schemaGenContext.reservedPropertyNames] for models and inline structs;
//   - [parameterReservedNames] for client parameters, server parameters and URL builders;
//   - [headerReservedNames] for client and server responses.
//
// Otherwise a spec with a property, a parameter or a header of the same name generates code that does not compile.
type reservedNames map[string]string

func (r reservedNames) methods(names ...string) {
	for _, name := range names {
		r[name] = "method " + name
	}
}

func (r reservedNames) fields(names ...string) {
	for _, name := range names {
		r[name] = "field " + name
	}
}

// derivedName is a method name built from the Go name of a member, e.g. GetName for the property name.
type derivedName struct {
	prefix string
	suffix string
}

func (d derivedName) of(goName string) string {
	return d.prefix + goName + d.suffix
}

// memberNames deconflicts the Go names of the members of one generated type: the properties of a model, the parameters
// of an operation, the headers of a response.
type memberNames struct {
	suffix  string                   // added to a Go name that conflicts
	fixed   reservedNames            // names the templates generate for this kind of type
	derived []derivedName            // methods generated for each member, e.g. Get<Name>
	scoped  map[string]reservedNames // names reserved for some members only, by member

	// explicit holds the members named with x-go-name: they keep their name, and a conflict is only reported
	explicit map[string]bool

	// first is the member that keeps its name when other members have it too, unless one of them is explicit
	first string
	// describe returns a member as the messages show it, e.g. `property "my-key"`
	describe func(member string) string
	// numbered receives the members renamed because another member has the same Go name, when not nil
	numbered map[string]bool
}

// resolve returns the Go name of each member, keyed by its name in the spec, given their names before deconfliction.
//
// A member conflicts when its Go name is in the fixed list or is a method derived from another member, or when a method
// derived from it is in the fixed list (parameter defaults gives WithDefaults). It gets the suffix, then a number when
// the name with the suffix is taken too: ValidateField, ValidateField2, ...
//
// When members have the same Go name, such as my-key and my_key, one keeps it and the others get a number: MyKey2. The
// member named with x-go-name keeps the name, else the first one.
//
// The members are visited in the order of their spec names, so the result does not depend on map order.
//
// A member named with x-go-name keeps its name: the author chose it. If it conflicts, report receives it with
// to == from, and the code does not compile.
//
// report receives each rename, with the name that caused it. It returns an error to stop.
func (m memberNames) resolve(goNames map[string]string, report func(member, from, to, reason string) error) (map[string]string, error) {
	members := make([]string, 0, len(goNames))
	for member := range goNames {
		members = append(members, member)
	}
	slices.Sort(members)

	resolved := maps.Clone(goNames)

	// a rename changes the derived names: loop until no member changes. Each pass renames at least one member, and a
	// renamed member never conflicts again with the same name, so this ends. A member may be renamed twice: for a
	// reserved name, then for the name of another member.
	for range 2*len(members) + 1 {
		reserved := m.reserved(resolved)
		changed := false

		for _, member := range members {
			if m.explicit[member] {
				continue
			}

			goName := resolved[member]
			reason, conflicts := m.conflict(member, goName, reserved)
			if !conflicts {
				continue
			}

			renamed := m.rename(goName, member, resolved, reserved)
			if err := report(member, goName, renamed, reason); err != nil {
				return nil, err
			}
			resolved[member] = renamed
			changed = true

			break // recompute the derived names
		}

		if !changed {
			var err error
			if changed, err = m.renameNamesake(members, resolved, reserved, report); err != nil {
				return nil, err
			}
		}

		if !changed {
			break
		}
	}

	reserved := m.reserved(resolved)
	owners := m.owners(members, resolved)
	for _, member := range members {
		if !m.explicit[member] {
			continue
		}

		goName := resolved[member]
		reason, conflicts := m.conflict(member, goName, reserved)
		if owner := owners[goName]; !conflicts && owner != member {
			reason, conflicts = m.namesake(goName, owner), true
		}
		if conflicts {
			if err := report(member, goName, goName, reason); err != nil {
				return nil, err
			}
		}
	}

	return resolved, nil
}

// owners returns the member that keeps each Go name: one named with x-go-name, else m.first, else the first of members.
func (m memberNames) owners(members []string, goNames map[string]string) map[string]string {
	owners := make(map[string]string, len(members))
	for _, member := range members {
		goName := goNames[member]
		owner, taken := owners[goName]
		if !taken || !m.explicit[owner] && (m.explicit[member] || member == m.first) {
			owners[goName] = member
		}
	}

	return owners
}

// renameNamesake gives a number to the first of members whose Go name belongs to another member. It returns false when
// there is none.
func (m memberNames) renameNamesake(
	members []string, resolved map[string]string, reserved map[string]reservedFor, report func(member, from, to, reason string) error,
) (bool, error) {
	owners := m.owners(members, resolved)
	for _, member := range members {
		goName := resolved[member]
		owner := owners[goName]
		if owner == member || m.explicit[member] {
			continue
		}

		renamed := numberedName(goName, func(name string) bool { return m.taken(name, member, resolved, reserved) })
		if err := report(member, goName, renamed, m.namesake(goName, owner)); err != nil {
			return false, err
		}
		resolved[member] = renamed
		if m.numbered != nil {
			m.numbered[member] = true
		}

		return true, nil
	}

	return false, nil
}

// namesake is the reason of a conflict with owner, a member that has the same Go name.
func (m memberNames) namesake(goName, owner string) string {
	if m.describe != nil {
		owner = m.describe(owner)
	}

	return fmt.Sprintf("field %s for %s", goName, owner)
}

type reservedFor struct {
	text   string
	member string // the member the name is derived from, if any
}

// conflict returns the name that goName, the Go name of member, conflicts with.
func (m memberNames) conflict(member, goName string, reserved map[string]reservedFor) (string, bool) {
	if r, ok := reserved[goName]; ok && r.member != member {
		return r.text, true
	}

	if text, ok := m.scoped[member][goName]; ok {
		return text, true
	}

	for _, d := range m.derived {
		if r, ok := reserved[d.of(goName)]; ok && r.member == "" {
			return r.text, true
		}
	}

	return "", false
}

// reserved returns the fixed names and the names derived from the members.
func (m memberNames) reserved(goNames map[string]string) map[string]reservedFor {
	reserved := make(map[string]reservedFor, len(m.fixed)+len(m.derived)*len(goNames))
	for name, text := range m.fixed {
		reserved[name] = reservedFor{text: text}
	}

	for member, goName := range goNames {
		for _, d := range m.derived {
			name := d.of(goName)
			if _, isFixed := reserved[name]; isFixed {
				continue
			}
			reserved[name] = reservedFor{text: "method " + name, member: member}
		}
	}

	return reserved
}

// rename returns goName with the suffix, then with a number, until the name is neither reserved nor the Go name of
// another member.
func (m memberNames) rename(goName, member string, goNames map[string]string, reserved map[string]reservedFor) string {
	taken := func(name string) bool { return m.taken(name, member, goNames, reserved) }
	if candidate := goName + m.suffix; !taken(candidate) {
		return candidate
	}

	return numberedName(goName+m.suffix, taken)
}

// taken reports whether name, a new name for member, is reserved or is the Go name of another member.
func (m memberNames) taken(name, member string, goNames map[string]string, reserved map[string]reservedFor) bool {
	if _, conflicts := m.conflict(member, name, reserved); conflicts {
		return true
	}
	for other, otherName := range goNames {
		if other != member && otherName == name {
			return true
		}
	}

	return false
}

// nameConflictReporter returns the report function for [memberNames.resolve]: it reports a warning at the location of
// the member, or returns an error when stop is set ([GenOpts.StopOnNameConflict]).
//
// describe returns the member as the message shows it, e.g. `property "validate"`.
func nameConflictReporter(stop bool, d *diagnostics, describe, locate func(member string) string) func(member, from, to, reason string) error {
	return func(member, from, to, reason string) error {
		location := locate(member)
		message := fmt.Sprintf("%s is named %s instead of %s: the generated type has a %s. Set x-go-name to choose the name",
			describe(member), to, from, reason)
		if to == from {
			message = fmt.Sprintf("%s keeps the name %s from x-go-name, but the generated type has a %s: the code does not compile",
				describe(member), from, reason)
		}
		if stop {
			return fmt.Errorf("%s: %s: %w", location, message, ErrNameConflict)
		}

		d.reportf(SeverityWarning, CodeNameConflict, location, "%s", message)

		return nil
	}
}

// ignoreConflict is a report function for [memberNames.resolve].
func ignoreConflict(_, _, _, _ string) error {
	return nil
}

// propertyNames returns the deconflicter of the properties of sg, an object rendered as a struct or, for a base type,
// as an interface. With composed, the inline members of its allOf have properties too.
//
// Keep in sync with the templates: schema.gotmpl, schemapolymorphic.gotmpl, schemavalidator.gotmpl,
// schemaembedded.gotmpl and serializers/*.gotmpl.
func (sg *schemaGenContext) propertyNames(composed bool) memberNames {
	m := memberNames{suffix: propertySuffix, fixed: sg.typeMethods(composed)}

	switch {
	case sg.isBaseType():
		// the base type is an interface with a getter and a setter for each property
		m.derived = append(m.derived, derivedName{prefix: "Set"})
	case sg.WantsGetters:
		m.derived = append(m.derived, derivedName{prefix: "Get"})
	}

	return m
}

// typeMethods returns the methods the templates generate on the type of sg, a named object or an object composed
// with allOf.
func (sg *schemaGenContext) typeMethods(composed bool) reservedNames {
	reserved := reservedNames{}

	if sg.isBaseType() {
		reserved.methods("Validate", "ContextValidate") // the interface embeds runtime.Validatable

		return reserved
	}

	if sg.IncludeValidator {
		reserved.methods("Validate", "ContextValidate")
	}
	// GenSchema.WantsMarshalBinary (model.go) is true for every struct with properties, except a base type
	reserved.methods("MarshalBinary", "UnmarshalBinary")
	if sg.WantsStringer {
		reserved.methods("String")
	}
	if sg.WantsDeepCopy {
		reserved.methods("DeepCopy", "DeepCopyInto")
	}

	parent, isSubType := sg.parentOf()
	if composed || isSubType || sg.Schema.AdditionalProperties != nil {
		reserved.methods("MarshalJSON", "UnmarshalJSON")
	}

	if isSubType {
		// a subtype implements the interface of its base type: a getter and a setter for each property of the base
		for _, goName := range sg.ancestorProperties(parent) {
			reserved[goName] = "method " + goName + " of the base type"
			reserved["Set"+goName] = "method Set" + goName + " of the base type"
		}
	}

	return reserved
}

// isBaseType reports whether sg is a named root or intermediate type, rendered as an interface.
func (sg *schemaGenContext) isBaseType() bool {
	if !sg.Named {
		return false
	}
	m := sg.polymorphismMember(sg.Name)

	return m != nil && m.Role.IsPolymorphic()
}

// parentOf returns the parent of sg when it is a named subtype.
func (sg *schemaGenContext) parentOf() (string, bool) {
	if !sg.Named {
		return "", false
	}
	m := sg.polymorphismMember(sg.Name)
	if m == nil || m.Parent == "" {
		return "", false
	}

	return m.Parent, true
}

// ancestorProperties returns the Go names of the properties of the base type name, and of its own base types.
func (sg *schemaGenContext) ancestorProperties(name string) []string {
	var names []string
	seen := make(map[string]bool)

	for name != "" && !seen[name] {
		seen[name] = true
		definition, ok := sg.TypeResolver.Doc.Spec().Definitions[name]
		if !ok {
			break
		}

		for _, schema := range append([]spec.Schema{definition}, definition.AllOf...) {
			goNames := make(map[string]string, len(schema.Properties))
			explicit := make(map[string]bool)
			for property, propertySchema := range schema.Properties {
				goNames[property] = goident.SchemaName(&propertySchema, property, sg.mangler)
				explicit[property] = hasGoName(propertySchema.Extensions, sg.mangler)
			}
			// number the properties with the same Go name, as the base type does. It has reported them
			numbered, err := memberNames{explicit: explicit, first: schema.Discriminator}.resolve(goNames, ignoreConflict)
			if err != nil {
				continue // never happens: ignoreConflict returns no error
			}
			names = slices.AppendSeq(names, maps.Values(numbered))
		}

		next := ""
		if m := sg.polymorphismMember(name); m != nil {
			next = m.Parent
		}
		name = next
	}

	return names
}

// structNames holds the Go names of the fields of a type, for its own properties and those of the inline members of its
// allOf. Members are keyed by [fieldKey].
type structNames struct {
	goNames  map[string]string
	numbered map[string]bool // see [memberNames.numbered]
}

// fieldKey identifies a property among the fields of a type. Two allOf members may declare the same property: they
// give one field, unless x-go-name gives them different names.
func fieldKey(name, goName string) string {
	return name + "\x00" + goName
}

// resolvePropertyNames sets the Go names of the properties of sg: sg.propertyGoNames, and sg.propertyNumbered for those
// that get a number.
//
// An inline member of allOf takes the names that the enclosing type resolved.
func (sg *schemaGenContext) resolvePropertyNames() error {
	if len(sg.Schema.Properties) == 0 {
		return nil
	}

	if sg.structNames == nil {
		if err := sg.resolveStructNames(); err != nil {
			return err
		}
	}

	sg.propertyGoNames = make(map[string]string, len(sg.Schema.Properties))
	sg.propertyNumbered = make(map[string]bool)
	for name, schema := range sg.Schema.Properties {
		key := fieldKey(name, goident.SchemaName(&schema, name, sg.mangler))
		sg.propertyGoNames[name] = sg.structNames.goNames[key]
		sg.propertyNumbered[name] = sg.structNames.numbered[key]
	}

	return nil
}

// resolveStructNames sets sg.structNames, the names of all the fields of sg.
//
// A nested allOf member is not a part of sg: it becomes a new type.
func (sg *schemaGenContext) resolveStructNames() error {
	goNames := make(map[string]string, len(sg.Schema.Properties))
	locations := make(map[string]string, len(sg.Schema.Properties))
	explicit := make(map[string]bool)
	add := func(properties spec.SchemaProperties, location ...string) {
		for name, schema := range properties {
			goName := goident.SchemaName(&schema, name, sg.mangler)
			key := fieldKey(name, goName)
			if _, found := goNames[key]; found {
				continue
			}

			goNames[key] = goName
			explicit[key] = hasGoName(schema.Extensions, sg.mangler)
			locations[key] = pointerTo(append(location, "properties", name)...)
		}
	}

	definition := []string{"definitions", sg.TypeResolver.ModelName}
	add(sg.Schema.Properties, definition...)
	composed := false
	for i := range sg.Schema.AllOf {
		member := &sg.Schema.AllOf[i]
		if classifyAllOfMember(member, sg.TypeResolver.objectAsMap) != allOfMemberObject || len(member.Properties) == 0 {
			continue
		}

		composed = true
		add(member.Properties, append(slices.Clone(definition), "allOf", strconv.Itoa(i))...)
	}

	numbered := make(map[string]bool)
	names := sg.propertyNames(composed)
	names.explicit = explicit
	names.numbered = numbered
	names.first = fieldKey(sg.Schema.Discriminator, sg.mangler.ExportedName(sg.Schema.Discriminator))
	names.describe = func(key string) string {
		name, _, _ := strings.Cut(key, "\x00")

		return fmt.Sprintf("property %q", name)
	}
	locate := func(key string) string { return locations[key] }

	resolved, err := names.resolve(goNames, nameConflictReporter(sg.stopOnNameConflict, sg.diagnostics, names.describe, locate))
	if err != nil {
		return err
	}

	sg.structNames = &structNames{goNames: resolved, numbered: numbered}

	return nil
}

// mapSuffix is added to the Go name of the map of additional properties when a member of the struct takes it.
const mapSuffix = "AdditionalProperties"

// mapFieldName returns the Go name of the field that holds the additional properties of sg, given the name the field
// takes by default, usually the Go name of the type.
//
// The field keeps goName unless a property of sg, a method of its type or, for a base type, a property of one of its
// subtypes takes it: the subtypes inherit the field and its value expressions. The field then gets the suffix
// AdditionalProperties, then a number, and a [CodeNameConflict] warning. The properties keep their names.
func (sg *schemaGenContext) mapFieldName(goName string) string {
	taken := sg.memberGoNames()
	if _, clash := taken[goName]; !clash {
		return goName
	}

	name := goName + mapSuffix
	for n := 2; ; n++ {
		if _, clash := taken[name]; !clash {
			break
		}
		name = goName + mapSuffix + strconv.Itoa(n)
	}
	sg.diagnostics.reportf(SeverityWarning, CodeNameConflict, pointerTo("definitions", sg.TypeResolver.ModelName),
		"the map of the additional properties of %s has the name of another member of the struct: it is renamed %s",
		sg.TypeResolver.ModelName, name)

	return name
}

// memberGoNames returns the Go names of the fields and methods of the struct of sg: its properties as
// [schemaGenContext.resolvePropertyNames] names them, the methods of its type and, for a base type, the properties of
// the subtypes that inherit from it.
func (sg *schemaGenContext) memberGoNames() map[string]struct{} {
	composed := false // as resolveStructNames: an inline allOf member with properties
	for i := range sg.Schema.AllOf {
		member := &sg.Schema.AllOf[i]
		if classifyAllOfMember(member, sg.TypeResolver.objectAsMap) == allOfMemberObject && len(member.Properties) > 0 {
			composed = true

			break
		}
	}
	names := sg.propertyNames(composed)
	taken := make(map[string]struct{}, len(names.fixed)+len(sg.Schema.Properties))
	for goName := range names.fixed {
		taken[goName] = struct{}{}
	}

	goNames := make(map[string]string, len(sg.Schema.Properties))
	for name, schema := range sg.Schema.Properties {
		goNames[name] = goident.SchemaName(&schema, name, sg.mangler)
	}
	resolved, _ := names.resolve(goNames, func(_, _, _, _ string) error { return nil }) // resolvePropertyNames reports
	for _, goName := range resolved {
		taken[goName] = struct{}{}
	}

	if !sg.isBaseType() {
		return taken
	}

	definitions := sg.TypeResolver.Doc.Spec().Definitions
	for _, descendant := range sg.polymorphismMember(sg.Name).Descendants {
		definition, ok := definitions[descendant]
		if !ok {
			continue
		}
		for _, schema := range append([]spec.Schema{definition}, definition.AllOf...) {
			for property, propertySchema := range schema.Properties {
				taken[goident.SchemaName(&propertySchema, property, sg.mangler)] = struct{}{}
			}
		}
	}

	return taken
}

// parameterNames returns the deconflicter of the parameters of an operation. One Go name serves the client parameters,
// or the server parameters and the URL builder, so the list depends on the target of the run.
//
// Members are keyed by [parameterKey]. The client fields for the timeout and the context have their own rule, see
// [codeGenOpBuilder.paramMappings].
//
// Keep in sync with the templates: client/parameter.gotmpl, server/parameter.gotmpl and server/urlbuilder.gotmpl.
func parameterNames(opts *GenOpts, members []string) memberNames {
	m := memberNames{suffix: parameterSuffix, fixed: reservedNames{}}

	if opts.IsClient {
		m.fixed.fields("HTTPClient")
		m.fixed.methods("WithDefaults", "SetDefaults", "WithHTTPClient", "SetHTTPClient", "WriteToRequest")
		m.derived = append(m.derived, derivedName{prefix: "With"}, derivedName{prefix: "Set"})

		return m
	}

	if opts.IncludeParameters {
		m.fixed.fields("HTTPRequest")
		m.fixed.methods("BindRequest")
		if opts.WantsGetters {
			m.derived = append(m.derived, derivedName{prefix: "Get"})
		}
	}

	if opts.IncludeURLBuilder {
		// only the path and query parameters are fields of the URL builder
		urlBuilder := reservedNames{}
		urlBuilder.methods("WithBasePath", "SetBasePath", "Build", "Must", "String", "BuildFull", "StringFull")
		m.scoped = make(map[string]reservedNames)
		for _, member := range members {
			if in, _ := splitParameterKey(member); in == "path" || in == "query" {
				m.scoped[member] = urlBuilder
			}
		}
	}

	return m
}

// parameterKey identifies a parameter among the members of [parameterNames]: two parameters may have the same name in
// different locations.
func parameterKey(in, name string) string {
	return in + "\x00" + name
}

// responseHeaderKey identifies a response header among the members of [codeGenOpBuilder.numbered].
func responseHeaderKey(name string) string {
	return parameterKey("response", name)
}

func splitParameterKey(key string) (in, name string) {
	in, name, _ = strings.Cut(key, "\x00")

	return in, name
}

// headerNames returns the deconflicter of the headers of a response. One Go name serves the client or the server
// response, so the list depends on the target of the run.
//
// Keep in sync with the templates: client/response.gotmpl and server/responses.gotmpl.
func headerNames(opts *GenOpts, operationName string, hasPayload, isDefault bool) memberNames {
	m := memberNames{suffix: headerSuffix, fixed: reservedNames{}}

	if opts.IsClient {
		m.fixed.methods("Code", "IsCode", "IsSuccess", "IsRedirect", "IsClientError", "IsServerError", "Error", "String")
		if hasPayload {
			m.fixed.fields("Payload")
			m.fixed.methods("GetPayload")
		}

		return m
	}

	m.fixed.methods("WriteResponse", "Code")
	m.derived = append(m.derived, derivedName{prefix: "With"}, derivedName{prefix: "Set"})
	if hasPayload {
		m.fixed.fields("Payload")
		m.fixed.methods("WithPayload", "SetPayload", "WithPayloadValue", "SetPayloadValue")
	}
	if isDefault {
		m.fixed.methods("WithStatusCode", "SetStatusCode")
	}
	if opts.StrictResponders {
		m.fixed.methods(operationName + "Responder")
	}

	return m
}

// resolveParameterNames renames in idMapping the parameters that take the name of a generated method or field, see
// [parameterNames].
func (b *codeGenOpBuilder) resolveParameterNames(params map[string]spec.Parameter, idMapping map[string]map[string]string) error {
	goNames := make(map[string]string)
	for in, names := range idMapping {
		for name, goName := range names {
			goNames[parameterKey(in, name)] = goName
		}
	}

	explicit := make(map[string]bool)
	for _, p := range params {
		explicit[parameterKey(p.In, p.Name)] = hasGoName(p.Extensions, b.GenOpts.LanguageOpts.Mangler)
	}
	if len(goNames) == 0 {
		return nil
	}

	members := make([]string, 0, len(goNames))
	for member := range goNames {
		members = append(members, member)
	}

	describe := func(member string) string {
		in, name := splitParameterKey(member)

		return fmt.Sprintf("parameter %q in %s", name, in)
	}
	locate := func(string) string { return pointerTo("paths", b.Path, strings.ToLower(b.Method)) }
	report := nameConflictReporter(b.GenOpts.StopOnNameConflict, b.GenOpts.diagnostics, describe, locate)

	names := parameterNames(b.GenOpts, members)
	names.explicit = explicit
	names.describe = describe
	names.numbered = make(map[string]bool)
	resolved, err := names.resolve(goNames, report)
	if err != nil {
		return err
	}

	for member, goName := range resolved {
		in, name := splitParameterKey(member)
		idMapping[in][name] = goName
	}
	b.numbered = names.numbered

	return nil
}

// resolveHeaderNames returns the Go names of the headers of resp, with the headers that take the name of a generated
// method or field renamed, see [headerNames].
func (b *codeGenOpBuilder) resolveHeaderNames(resp spec.Response, code int) (map[string]string, error) {
	goNames := make(map[string]string, len(resp.Headers))
	explicit := make(map[string]bool)
	for name, header := range resp.Headers {
		goNames[name] = goident.ExtensionName(header.Extensions, name, b.GenOpts.LanguageOpts.Mangler)
		explicit[name] = hasGoName(header.Extensions, b.GenOpts.LanguageOpts.Mangler)
	}
	if len(goNames) == 0 {
		return goNames, nil
	}

	describe := func(member string) string { return fmt.Sprintf("header %q", member) }
	status := "default"
	if code > 0 {
		status = strconv.Itoa(code)
	}
	locate := func(member string) string {
		return pointerTo("paths", b.Path, strings.ToLower(b.Method), "responses", status, "headers", member)
	}
	report := nameConflictReporter(b.GenOpts.StopOnNameConflict, b.GenOpts.diagnostics, describe, locate)
	operationName := b.Name
	if pascalize, ok := b.GenOpts.funcMap["pascalize"].(func(string) string); ok {
		operationName = pascalize(b.Name) // as the template names the Responder method
	}

	names := headerNames(b.GenOpts, operationName, resp.Schema != nil, code == -1)
	names.explicit = explicit
	names.describe = describe
	names.numbered = make(map[string]bool)
	resolved, err := names.resolve(goNames, report)
	if err != nil {
		return nil, err
	}

	if b.numbered == nil {
		b.numbered = make(map[string]bool)
	}
	for name := range goNames {
		b.numbered[responseHeaderKey(name)] = names.numbered[name] // replaces the one of the previous response
	}

	return resolved, nil
}

// hasGoName reports whether ext holds a valid x-go-name: the author chose the Go name.
func hasGoName(ext spec.Extensions, mangler naming.Mangler) bool {
	if _, ok := ext[extensions.GoName]; !ok {
		return false
	}
	_, err := goident.ExtensionNameOrError(ext, "", mangler)

	return err == nil
}
