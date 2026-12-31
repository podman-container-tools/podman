// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/go-openapi/analysis"
	"github.com/go-openapi/spec"
	"github.com/go-swagger/go-swagger/generator/internal/extensions"
)

// GenCommon contains common properties needed across definitions, app and operations.
//
// TargetImportPath may be used by templates to import other (possibly generated) packages in the generation path
// (e.g. relative to GOPATH).
//
// TargetImportPath is NOT used by standard templates.
type GenCommon struct {
	Copyright        string
	TargetImportPath string
	RootedErrorPath  bool // wants array and map types to have a path corresponding to their type in reported errors
}

// GenDefinition contains all the properties to generate a definition from a swagger spec.
type GenDefinition struct {
	GenCommon
	GenSchema

	Package        string
	CliPackage     string
	Imports        map[string]string
	DefaultImports map[string]string
	ExtraSchemas   GenSchemaList
	DependsOn      []string
	External       bool
}

// GenDefinitions represents a list of operations to generate.
//
// It supports sorting by definition name.
type GenDefinitions []GenDefinition

func (g GenDefinitions) Len() int           { return len(g) }
func (g GenDefinitions) Less(i, j int) bool { return g[i].Name < g[j].Name }
func (g GenDefinitions) Swap(i, j int)      { g[i], g[j] = g[j], g[i] }

// GenSchemaList is a list of schemas for generation.
//
// It can be sorted by name to get a stable struct layout for
// version control and such.
type GenSchemaList []GenSchema

// GenSchema contains all the information needed to generate the code
// for a schema.
type GenSchema struct {
	resolvedType
	sharedValidations

	Example                    string // OriginalName is the wire/JSON property key from the spec.
	OriginalName               string // Name is the resolved logical name (may come from x-go-name via goName()).
	GoName                     string // GoName is the final exported Go identifier used in generated code.
	Name                       string
	Suffix                     string
	Path                       string
	ValueExpression            string
	IndexVar                   string
	KeyVar                     string
	Title                      string
	Description                string
	Location                   string
	ReceiverName               string
	Items                      *GenSchema
	AllowsAdditionalItems      bool
	HasAdditionalItems         bool
	AdditionalItems            *GenSchema
	Object                     *GenSchema
	XMLName                    string
	CustomTag                  string
	Properties                 GenSchemaList
	AllOf                      GenSchemaList
	HasAdditionalProperties    bool
	IsAdditionalProperties     bool
	AdditionalProperties       *GenSchema
	// MapField is the Go name of the struct field that holds the additional properties, e.g. Shape for the
	// definition Shape. An unexported struct adds the suffix Field. See [schemaGenContext.mapFieldName].
	MapField                   string
	StrictAdditionalProperties bool
	ReadOnly                   bool
	IsVirtual                  bool
	IsBaseType                 bool
	HasBaseType                bool
	IsSubType                  bool
	IsExported                 bool
	IsElem                     bool // IsElem gives some context when the schema is part of an array or a map
	IsProperty                 bool // IsProperty gives some context when the schema is a property of an object
	// DiscriminatorField is the discriminator that the factory of a base type switches on, or that selects a subtype.
	DiscriminatorField string
	// DiscriminatorFields are all the discriminators of a type of a hierarchy, root first: more than one when an
	// intermediate type declares a discriminator of its own. Each holds DiscriminatorValue.
	DiscriminatorFields []string
	DiscriminatorValue  string
	// DiscriminatorUndeclared marks a type of a hierarchy whose discriminator is not a property, in an invalid spec read
	// with --skip-validation: no field holds it, so MarshalJSON writes DiscriminatorValue itself.
	DiscriminatorUndeclared bool
	// UndeclaredDiscriminators are the discriminators that MarshalJSON writes itself, when DiscriminatorUndeclared.
	UndeclaredDiscriminators []string
	Discriminates              map[string]string
	Parents                    []string
	IncludeValidator           bool
	IncludeModel               bool
	Default                    any
	WantsMarshalBinary         bool // do we generate MarshalBinary interface?
	WantsStringer              bool // do we generate the fmt.Stringer String() method?
	WantsGetters               bool // do we generate a Get<Field> method for each field?
	WantsDeepCopy              bool // do we generate the DeepCopy and DeepCopyInto methods?
	StructTags                 []string
	ExtraImports               map[string]string // non-standard imports detected when using external types
	ExternalDocs               *spec.ExternalDocumentation
	WantsRootedErrorPath       bool

	// Extensions holds the vendor extensions of this schema, as written in the spec.
	// It shadows resolvedType.Extensions, which the type resolver fills for its own needs.
	// A $ref schema holds its sibling extensions only, not those of the definition it refers to.
	Extensions spec.Extensions

	// GenEnum holds the generated names for the Enum of this schema. It is nil when the schema has no enum, or when the
	// rendered type has no validators.
	GenEnum *GenEnum
	// ItemsGenEnum holds the generated names for ItemsEnum. It is the GenEnum of ItemsEnumSchema.
	ItemsGenEnum *GenEnum
	// NestedEnums lists the enums of the schemas rendered inline below the properties of the type, such as an inline allOf:
	// the type declares them. [planEnums] sets it on the top schema only.
	NestedEnums []*GenEnum
	// UntypedEnumValidator is the function that checks a value of this schema, a $ref to a definition that is an
	// interface (any) with an enum, such as ValidateAnything: see [untypedEnumValidator]. An interface type has no
	// Validate method.
	UntypedEnumValidator string

	// enums lists the enums declared with the rendered type: [planEnums] sets it on the top schema only.
	enums []*GenEnum
	// validationConstants lists the constants declared with the rendered type: [planValidationConstants] sets it on the
	// top schema only.
	validationConstants []ValidationConstant
	// enumConstPrefix is the prefix of the constants of the enum of a type hoisted from an inline enum, when the type
	// has another name (x-go-enum-type): the constants keep the names of the inline enum. Empty means GoType.
	enumConstPrefix string

	// Owner is the Go type the schema belongs to. Lab: set alongside IsBaseType, IsSubType and HasBaseType, read by no
	// template yet.
	Owner GenOwner
	// PolyKind tells if the schema holds a polymorphic value. Lab: read by no template yet.
	PolyKind polyKind
	// PolyOrigin tells how the schema relates to its owner: own, inherited, discriminator. Lab: read by no template yet.
	PolyOrigin polyOrigin
	// PolyRole is the role of a definition in its hierarchy; plain for any other schema.
	PolyRole polyRole
	// PolyFactory is the function that decodes a polymorphic value, e.g. UnmarshalPet or models.UnmarshalPet.
	PolyFactory string
	// PolyCases are the cases of the factory of a root or an intermediate type, ordered by their first value.
	PolyCases []GenPolyCase
	// PolyStructs are the structs of the values of a root or an intermediate type: its unexported struct and the
	// struct of each of its descendants, at any depth. Two interfaces of a hierarchy may have the same methods, so a
	// type switch on them picks the wrong one: deepCopy<Type> switches on these structs instead.
	PolyStructs []string
	// IsFlatMember marks an allOf member of a root or an intermediate type that is not embedded in its interface: the
	// impl struct holds its properties as private fields, with accessors.
	IsFlatMember bool
	// IsYAMLInline marks an embedded allOf member that needs the tag yaml:",inline".
	IsYAMLInline bool
	// CapturesKeys marks an allOf member that keeps the JSON keys it does not declare, in a map. The composed type
	// hands it only the keys outside SiblingKeys, or only OwnKeys.
	CapturesKeys bool
	// SiblingKeys are the JSON names that the composed schema and the other allOf members declare, and this member does
	// not. Set on the first member that captures keys: it keeps the keys that no member declares. Also set on a
	// polymorphic member (IsBaseType) under --strict-additional-properties: the factory of its base type receives the
	// other keys, and rejects those that the subtype does not declare.
	SiblingKeys []string
	// OwnKeysOnly marks a member that receives only OwnKeys, the JSON names it declares: a member that captures keys
	// after the first one, so that a key is held by one member; or a member that decodes strictly, with
	// --strict-additional-properties.
	OwnKeysOnly bool
	// OwnKeys are the JSON names that this member declares. Set when OwnKeysOnly is true.
	OwnKeys []string
	// IsStrictExternal marks the external type that a struct embeds, when its definition is only a $ref to this type:
	// it decodes with DisallowUnknownFields, with --strict-additional-properties.
	IsStrictExternal bool
	// ChainProperties are the properties of a root or an intermediate type along its ancestor chain, root first:
	// its impl struct holds them, with accessors, and a leaf child inherits them all.
	ChainProperties GenSchemaList
	// UndeclaredKeys tells what the decoder of a composed type or a subtype does with the JSON keys that no type of
	// the composition declares. Nil when it drops them, or when a member of a composed type keeps them
	// (CapturesKeys).
	UndeclaredKeys *GenUndeclaredKeys
}

// GenUndeclaredKeys tells what the decoder of a composed type or a subtype does with the JSON keys that neither the
// type, nor its allOf members, nor its base types declare: a map keeps them, or, with --strict-additional-properties,
// the decoder rejects them.
//
// In a subtype, one map owns these keys: the map of the subtype, else the map of one of its inline allOf members,
// else the map of its base type. Another map of the hierarchy stays empty.
type GenUndeclaredKeys struct {
	// Declared are the JSON names that the type, its allOf members and its base types declare.
	Declared []string
	// Reject tells the decoder to return an error for a key outside Declared.
	Reject bool
	// Field is the name of the map field that keeps the keys outside Declared. Empty when Reject is true.
	Field string
	// Value is the schema of the values of the map. Nil when Reject is true.
	Value *GenSchema
}

// IsDiscriminator tells if the property name is a discriminator of the type g: its getter returns
// DiscriminatorValue, and no field holds it.
func (g GenSchema) IsDiscriminator(name string) bool {
	return name != "" && slices.Contains(discriminatorsOf(&g), name)
}

// discriminatorsOf returns the discriminators of g, a type of a hierarchy.
func discriminatorsOf(g *GenSchema) []string {
	if len(g.DiscriminatorFields) > 0 {
		return g.DiscriminatorFields
	}
	if g.DiscriminatorField != "" {
		return []string{g.DiscriminatorField}
	}

	return nil
}

// UndeclaredKeysMap returns the UndeclaredKeys of g when a map keeps them, and nil when the decoder drops or rejects
// them.
func (g GenSchema) UndeclaredKeysMap() *GenUndeclaredKeys {
	if g.UndeclaredKeys == nil || g.UndeclaredKeys.Field == "" {
		return nil
	}

	return g.UndeclaredKeys
}

// ImplKeys returns the map that keeps the undeclared keys of the unexported struct behind a base or an intermediate
// type, or nil. A type with additionalProperties keeps them in its own map: the keys of its properties along the
// chain are declared. An intermediate type keeps them in the map of its base type: see [GenSchema.UndeclaredKeysMap].
func (g GenSchema) ImplKeys() *GenUndeclaredKeys {
	if !g.HasAdditionalProperties || g.AdditionalProperties == nil {
		return g.UndeclaredKeysMap()
	}

	field := g.MapField
	if !g.IsExported {
		field += "Field" // as schemaBody names it
	}
	properties := g.ChainProperties
	if len(properties) == 0 {
		properties = g.Properties
	}
	declared := make([]string, 0, len(properties)+1)
	for _, property := range properties {
		declared = append(declared, property.OriginalName)
	}
	for _, field := range discriminatorsOf(&g) {
		if !slices.Contains(declared, field) {
			declared = append(declared, field) // a discriminator that is not a property: MarshalJSON writes it
		}
	}

	return &GenUndeclaredKeys{Declared: declared, Field: field, Value: g.AdditionalProperties}
}

// GenEnum holds the names and constants that templates render for one enum.
//
// Names are set once per rendered type, after its data model is built: see [planEnums].
type GenEnum struct {
	// ConstType is the Go type of the constants.
	ConstType string
	// IsNamedType tells if ConstType is a defined type, which doc comments link to.
	IsNamedType bool
	// DeclaredType is the underlying type of ConstType, when the enum declares ConstType: the enum of a parameter or
	// a header with a defined type (--with-enum-types). Empty otherwise.
	DeclaredType string
	// Consts lists the values that get a constant, in the order of the spec. It is empty when the enum
	// has no constants.
	//
	// The names come from x-go-enum-varnames (or x-enum-varnames) when the spec sets it: a value with no name
	// in the list gets no constant.
	Consts []GenEnumConst
	// SwitchExpr is the expression ValidateFunc switches on: the value, or the value in lower case when IsCI is set.
	SwitchExpr string
	// Cases lists the cases of the switch in ValidateFunc: one per distinct value, the name of its constant or else
	// its literal. ValidateFunc returns errors.EnumFailT for any other value. It is empty when ValidateFunc calls
	// validate.EnumCase instead.
	Cases []string
	// SliceVar is the unexported variable that holds the values, typed as the values are.
	SliceVar string
	// Elements lists the Go expressions of Values, for a slice literal: the name of the constant of each value, or
	// else its literal. It is empty when a value has no literal: SliceVar is then decoded from the JSON of Values.
	Elements []string
	// ValidateFunc is the method that checks a value against the enum.
	ValidateFunc string
	// ValuesFunc is the exported function that returns a copy of the values.
	ValuesFunc string
	// IsScalar marks an enum whose values have a string, boolean or numeric underlying type.
	IsScalar bool
	// IsCI marks a case-insensitive string enum (x-go-enum-ci). Enums of other types are never case-insensitive.
	IsCI bool
	// Values lists every value of the enum, in the order of the spec. A value listed twice is kept once.
	Values []any
	// Receiver is the receiver of ValidateFunc, e.g. "m *Pet".
	Receiver string
	// ValuePointer tells if ValidateFunc takes a pointer to the value.
	ValuePointer bool
	// ValueSchema is the schema of one value: templates render its Go type. It is nil for the enum of a parameter
	// or a header.
	ValueSchema *GenSchema `json:"-"`

	valueType *resolvedType // valueType is the type of one value, for any holder of the enum
	owner     string        // owner names the schema of the enum in diagnostics, e.g. "Pet.status"
	location  string        // location is the JSON pointer of the schema of the enum, or empty
}

// GenEnumConst is one enum value with a constant.
type GenEnumConst struct {
	Name    string // Name is the Go identifier of the constant.
	Value   any    // Value is the enum value, as decoded from the spec.
	Literal string // Literal is the Go literal of the value.

	// Description documents the value, from x-enum-descriptions or x-go-enum-desc. It may be empty.
	Description string
}

// PrintTags takes care of rendering tags for a struct field.
func (g GenSchema) PrintTags() string {
	const sensibleDefaultTagsAlloc = 3
	tags := make(map[string]string, sensibleDefaultTagsAlloc)
	orderedTags := make([]string, 0, sensibleDefaultTagsAlloc)

	tags["json"] = g.renderMarshalTag(g.IsJSONString)
	if g.IsNumberFormat() && !g.IsNullable && !g.hasScalarFormat() {
		// encoding/json never omits a struct with omitempty, and would write 0 for an unset strfmt.BigInt
		tags["json"] = strings.Replace(tags["json"], ",omitempty", ",omitzero", 1)
	}
	orderedTags = append(orderedTags, "json")

	if len(g.XMLName) > 0 {
		if !g.Required && g.IsEmptyOmitted {
			tags["xml"] = g.XMLName + ",omitempty"
		} else {
			tags["xml"] = g.XMLName
		}
		orderedTags = append(orderedTags, "xml")
	}

	// Add extra struct tags, only if the tag hasn't already been set, i.e. example.
	//
	// Extra struct tags have the same value as the `json` tag, without the ",string" option
	// set by x-go-json-string: only encoding/json knows it, and yaml.v3 panics on it.
	extraTag := g.renderMarshalTag(false)
	for _, tag := range g.StructTags {
		if _, exists := tags[tag]; exists {
			// dedupe
			continue
		}

		switch {
		case tag == "example" && len(g.Example) > 0:
			// only add example tag if it's contained in the struct tags
			tags["example"] = g.Example // json representation of the example object
		case tag == "description" && len(g.Description) > 0:
			tags["description"] = g.Description
		default:
			tags[tag] = extraTag
		}

		orderedTags = append(orderedTags, tag)
	}

	// Assemble the tags in key value pairs with the value properly quoted.
	kvPairs := make([]string, 0, len(orderedTags)+1)
	for _, key := range orderedTags {
		kvPairs = append(kvPairs, fmt.Sprintf("%s:%s", key, strconv.Quote(tags[key])))
	}

	if len(g.CustomTag) > 0 {
		kvPairs = append(kvPairs, g.CustomTag)
	}

	// Join the key value pairs by a space.
	completeTag := strings.Join(kvPairs, " ")

	// If the values contain a backtick, we cannot render the tag using backticks because Go does not support
	// escaping backticks in raw string literals.
	valuesHaveBacktick := false
	for _, value := range tags {
		if !strconv.CanBackquote(value) {
			valuesHaveBacktick = true
			break
		}
	}

	// Input sanitization: g.CustomTag (the x-go-custom-tag extension) is appended raw and
	// may either generate scrambled code or worse, be attacker-controllable from an untrusted spec.
	//
	// A backtick in the custom tag could close the raw literal and inject arbitrary Go declarations
	// into the generated struct. strconv.Quote neutralises the breakout while leaving legitimate custom tags
	// rendered as before.
	if !valuesHaveBacktick && !strconv.CanBackquote(g.CustomTag) {
		valuesHaveBacktick = true
	}

	if !valuesHaveBacktick {
		return fmt.Sprintf("`%s`", completeTag)
	}

	// We have to escape the tag again to put it in a literal with double quotes as the tag format uses double quotes.
	return strconv.Quote(completeTag)
}

// UnderlyingType tells the go type or the aliased go type.
func (g GenSchema) UnderlyingType() string {
	if g.IsAliased {
		return g.AliasedType
	}
	return g.GoType
}

// ToString returns a string conversion expression for the schema.
func (g GenSchema) ToString() string {
	return g.resolvedType.ToString(g.ValueExpression)
}

// ErrPath returns a quoted error location.
func (g GenSchema) ErrPath() string {
	pth := g.Path

	if pth == "" {
		if g.WantsRootedErrorPath && (g.IsArray || g.IsMap) {
			return strconv.Quote("[" + g.Name + "]")
		}

		return `""`
	}

	return pth
}

// renderMarshalTag renders the value of the json tag, and of the extra tags copied from it.
//
// withJSONString adds the ",string" option.
func (g GenSchema) renderMarshalTag(withJSONString bool) string {
	if g.HasBaseType {
		return "-"
	}

	var result strings.Builder

	result.WriteString(g.OriginalName)

	if !g.Required && g.IsEmptyOmitted {
		result.WriteString(",omitempty")
	}

	if withJSONString {
		result.WriteString(",string")
	}

	return result.String()
}

func (g GenSchemaList) Len() int      { return len(g) }
func (g GenSchemaList) Swap(i, j int) { g[i], g[j] = g[j], g[i] }
func (g GenSchemaList) Less(i, j int) bool {
	a, okA := g[i].Extensions[extensions.Order].(float64)
	b, okB := g[j].Extensions[extensions.Order].(float64)

	// If both properties have x-order defined, then the one with lower x-order is smaller
	if okA && okB {
		return a < b
	}

	// If only the first property has x-order defined, then it is smaller
	if okA {
		return true
	}

	// If only the second property has x-order defined, then it is smaller
	if okB {
		return false
	}

	// If neither property has x-order defined, then the one with lower lexicographic name is smaller
	return g[i].Name < g[j].Name
}

type sharedValidations struct {
	spec.SchemaValidations
	validationConstantRefs

	HasValidations        bool
	HasContextValidations bool
	Required              bool
	HasSliceValidations   bool
	ItemsEnum             []any
	// ItemsEnumSchema is the items schema that carries ItemsEnum: the innermost items of nested arrays.
	ItemsEnumSchema *GenSchema

	// NOTE: "patternProperties" and "dependencies" not supported by Swagger 2.0
}

// validationConstantRefs names the constants that replace inlined validation
// literals when --validation-constants is set. An empty name means the template
// prints the literal.
type validationConstantRefs struct {
	MinLengthConst      string
	MaxLengthConst      string
	MinimumConst        string
	MaximumConst        string
	MultipleOfConst     string
	MinItemsConst       string
	MaxItemsConst       string
	MinPropertiesConst  string
	MaxPropertiesConst  string
	PatternConst        string
	ValidationConstants []ValidationConstant
}

// GenResponse represents a response object for code generation.
type GenResponse struct {
	Package       string
	ModelsPackage string
	ReceiverName  string
	Name          string
	Description   string

	IsSuccess bool

	Code               int
	Method             string
	Path               string
	Headers            GenHeaders
	Schema             *GenSchema
	AllowsForStreaming bool

	Imports        map[string]string
	DefaultImports map[string]string

	Extensions map[string]any

	StrictResponders bool
	OperationName    string
	Examples         GenResponseExamples
	ReturnErrors     bool
}

// DeclaredEnums returns the enums of the headers of this response, which the responses file declares.
func (g GenResponse) DeclaredEnums() []*GenEnum {
	var out []*GenEnum
	for i := range g.Headers {
		out = append(out, g.Headers[i].DeclaredEnums()...)
	}

	return out
}

// ErrPath returns a quoted error location.
func (g GenResponse) ErrPath() string {
	if g.Path == "" {
		return `""`
	}

	return g.Path
}

// GenResponseExamples is a sortable collection []GenResponseExample.
type GenResponseExamples []GenResponseExample

func (g GenResponseExamples) Len() int           { return len(g) }
func (g GenResponseExamples) Swap(i, j int)      { g[i], g[j] = g[j], g[i] }
func (g GenResponseExamples) Less(i, j int) bool { return g[i].MediaType < g[j].MediaType }

// GenResponseExample captures an example provided for a response for some mime type.
type GenResponseExample struct {
	MediaType string
	Example   any
}

// GenHeader represents a header on a response for code generation.
type GenHeader struct {
	resolvedType
	sharedValidations

	Package      string
	ReceiverName string
	IndexVar     string

	ID              string
	GoName          string // GoName is the exported Go identifier used in generated code.
	Name            string
	Path            string
	ValueExpression string

	Title       string
	Description string
	Default     any
	HasDefault  bool

	CollectionFormat string

	Child  *GenItems
	Parent *GenItems

	Converter string
	Formatter string

	ZeroValue string

	// Extensions holds the vendor extensions of this header, as written in the spec.
	Extensions spec.Extensions

	// GenEnum holds the constants of the enum of this header, or is nil. Copies of the header share it.
	GenEnum *GenEnum
}

// DeclaredEnums returns the enums of this header and of its nested array items, which the responses file declares.
func (h *GenHeader) DeclaredEnums() []*GenEnum {
	var out []*GenEnum
	if h.GenEnum != nil {
		out = append(out, h.GenEnum)
	}
	for child := h.Child; child != nil; child = child.Child {
		if child.GenEnum != nil {
			out = append(out, child.GenEnum)
		}
	}

	return out
}

// ItemsDepth returns a string "items.items..." with as many items as the level of nesting of the array.
// For a header objects it always returns "".
func (h *GenHeader) ItemsDepth() string {
	// NOTE: this is currently used by templates to generate explicit comments in nested structures
	return ""
}

// ToString returns a string conversion expression for the header.
func (h GenHeader) ToString() string {
	return h.resolvedType.ToString(h.ValueExpression)
}

// ErrPath returns a quoted error location.
func (h GenHeader) ErrPath() string {
	if h.Path == "" {
		return `""`
	}

	return h.Path
}

// GenHeaders is a sorted collection of headers for codegen.
type GenHeaders []GenHeader

func (g GenHeaders) Len() int           { return len(g) }
func (g GenHeaders) Swap(i, j int)      { g[i], g[j] = g[j], g[i] }
func (g GenHeaders) Less(i, j int) bool { return g[i].Name < g[j].Name }

// HasSomeDefaults returns true is at least one header has a default value set.
func (g GenHeaders) HasSomeDefaults() bool {
	// NOTE: this is currently used by templates to avoid empty constructs
	for _, header := range g {
		if header.HasDefault {
			return true
		}
	}
	return false
}

// GenParameter is used to represent
// a parameter or a header for code generation.
type GenParameter struct {
	resolvedType
	sharedValidations

	ID              string
	GoName          string // GoName is the exported Go identifier used in generated code.
	Name            string
	ModelsPackage   string
	Path            string
	ValueExpression string
	IndexVar        string
	KeyVar          string
	ReceiverName    string
	Location        string
	Title           string
	Description     string
	Converter       string
	Formatter       string

	Schema *GenSchema

	CollectionFormat string

	CustomTag string

	Child  *GenItems
	Parent *GenItems

	// Unused
	// BodyParam *GenParameter

	Default         any
	HasDefault      bool
	ZeroValue       string
	AllowEmptyValue bool

	// validation strategy for Body params, which may mix model and simple constructs.
	// Distinguish the following cases:
	// - HasSimpleBodyParams: body is an inline simple type
	// - HasModelBodyParams: body is a model objectd
	// - HasSimpleBodyItems: body is an inline array of simple type
	// - HasModelBodyItems: body is an array of model objects
	// - HasSimpleBodyMap: body is a map of simple objects (possibly arrays)
	// - HasModelBodyMap: body is a map of model objects
	HasSimpleBodyParams bool
	HasModelBodyParams  bool
	HasSimpleBodyItems  bool
	HasModelBodyItems   bool
	HasSimpleBodyMap    bool
	HasModelBodyMap     bool

	// GenEnum holds the constants and the slice variable of the enum of this parameter, when its values can be
	// constants: see [canHoldConsts]. It is nil otherwise, and for a body parameter.
	GenEnum *GenEnum

	Extensions map[string]any
}

// DeclaredEnums returns the enums of this parameter and of its nested array items, which the parameters file
// declares.
func (g *GenParameter) DeclaredEnums() []*GenEnum {
	var out []*GenEnum
	if g.GenEnum != nil {
		out = append(out, g.GenEnum)
	}
	if g.UntypedBodyEnum() != nil {
		out = append(out, g.UntypedBodyEnum())
	}
	for child := g.Child; child != nil; child = child.Child {
		if child.GenEnum != nil {
			out = append(out, child.GenEnum)
		}
	}

	return out
}

// UntypedBodyEnum returns the enum of an inline body parameter whose schema is an interface (any) with an enum, or
// nil. Its values are decoded from JSON: it has no constants.
func (g *GenParameter) UntypedBodyEnum() *GenEnum {
	if !g.IsBodyParam() || g.Schema == nil || !g.Schema.IsInterface {
		return nil
	}

	return g.Schema.GenEnum
}

// IsQueryParam returns true when this parameter is a query param.
func (g *GenParameter) IsQueryParam() bool {
	return g.Location == "query"
}

// IsPathParam returns true when this parameter is a path param.
func (g *GenParameter) IsPathParam() bool {
	return g.Location == "path"
}

// IsFormParam returns true when this parameter is a form param.
func (g *GenParameter) IsFormParam() bool {
	return g.Location == formData
}

// IsHeaderParam returns true when this parameter is a header param.
func (g *GenParameter) IsHeaderParam() bool {
	return g.Location == "header"
}

// IsBodyParam returns true when this parameter is a body param.
func (g *GenParameter) IsBodyParam() bool {
	return g.Location == body
}

// IsFileParam returns true when this parameter is a file param.
func (g *GenParameter) IsFileParam() bool {
	return g.SwaggerType == file
}

// ComparesJSONEnum tells if the enum of this array parameter compares decoded JSON: see [GenItems.ComparesJSONEnum].
func (g GenParameter) ComparesJSONEnum() bool {
	return g.Child != nil && g.Child.ComparesJSONEnum()
}

// ItemsDepth returns a string "items.items..." with as many items as the level of nesting of the array.
// For a parameter object, it always returns "".
func (g GenParameter) ItemsDepth() string {
	// NOTE: this is currently used by templates to generate explicit comments in nested structures
	return ""
}

// UnderlyingType tells the go type or the aliased go type.
func (g GenParameter) UnderlyingType() string {
	return g.GoType
}

// ToString returns a string conversion expression for the parameter.
func (g GenParameter) ToString() string {
	return g.resolvedType.ToString(g.ValueExpression)
}

// ErrPath returns a quoted error location.
func (g GenParameter) ErrPath() string {
	if g.Path == "" {
		return `""`
	}

	return g.Path
}

// GenParameters represents a sorted parameter collection.
type GenParameters []GenParameter

func (g GenParameters) Len() int { return len(g) }

// Less sorts parameters by name, then by location.
//
// Parameters may share a name in different locations (e.g. "path" in path and in query).
// The location breaks the tie, so the order does not depend on the order of the input.
func (g GenParameters) Less(i, j int) bool {
	if g[i].Name != g[j].Name {
		return g[i].Name < g[j].Name
	}

	return g[i].Location < g[j].Location
}

func (g GenParameters) Swap(i, j int) { g[i], g[j] = g[j], g[i] }

// HasSomeDefaults returns true is at least one parameter has a default value set.
func (g GenParameters) HasSomeDefaults() bool {
	// NOTE: this is currently used by templates to avoid empty constructs
	for _, param := range g {
		if param.HasDefault {
			return true
		}
	}
	return false
}

// GenItems represents the collection items for a collection parameter.
type GenItems struct {
	sharedValidations
	resolvedType

	Name             string
	Path             string
	ValueExpression  string
	CollectionFormat string
	Child            *GenItems
	Parent           *GenItems
	Converter        string
	Formatter        string

	Location string
	IndexVar string
	KeyVar   string

	// instructs generator to skip the splitting and parsing from CollectionFormat
	SkipParse bool
	// instructs generator that some nested structure needs an higher level loop index
	NeedsIndex bool

	// GenEnum holds the constants and the slice variable of the enum of these items, in a parameter: see
	// [GenParameter.GenEnum].
	GenEnum *GenEnum

	// Extensions holds the vendor extensions of these items, as written in the spec.
	Extensions spec.Extensions
}

// ComparesJSONEnum tells if an enum of arrays of these items compares decoded JSON, not Go values: the innermost items are
// interface values, of any type or of a polymorphic type.
//
// The enum in the spec cannot be decoded into a polymorphic type, and a number in a value of any may be a json.Number.
func (g *GenItems) ComparesJSONEnum() bool {
	inner := g
	for inner.Child != nil {
		inner = inner.Child
	}

	return inner.IsInterface || inner.IsBaseType
}

// ItemsDepth returns a string "items.items..." with as many items as the level of nesting of the array.
func (g *GenItems) ItemsDepth() string {
	// NOTE: this is currently used by templates to generate explicit comments in nested structures
	current := g
	i := 1
	for current.Parent != nil {
		i++
		current = current.Parent
	}
	return strings.Repeat("items.", i)
}

// UnderlyingType tells the go type or the aliased go type.
func (g GenItems) UnderlyingType() string {
	return g.GoType
}

// ToString returns a string conversion expression for the item.
func (g GenItems) ToString() string {
	return g.resolvedType.ToString(g.ValueExpression)
}

// ErrPath returns a quoted error location.
func (g GenItems) ErrPath() string {
	if g.Path == "" {
		return `""`
	}

	return g.Path
}

// GenOperationGroup represents a named (tagged) group of operations.
type GenOperationGroup struct {
	GenCommon

	Name       string
	Operations GenOperations

	Summary        string
	Description    string
	Imports        map[string]string
	DefaultImports map[string]string
	RootPackage    string
	GenOpts        *GenOpts
	PackageAlias   string

	ClientOptions *GenClientOptions

	// Extensions holds the vendor extensions of the spec tag that names this group, if any.
	Extensions map[string]any
}

// GenOperationGroups is a sorted collection of operation groups.
type GenOperationGroups []GenOperationGroup

func (g GenOperationGroups) Len() int           { return len(g) }
func (g GenOperationGroups) Swap(i, j int)      { g[i], g[j] = g[j], g[i] }
func (g GenOperationGroups) Less(i, j int) bool { return g[i].Name < g[j].Name }

// GenStatusCodeResponses a container for status code responses.
type GenStatusCodeResponses []GenResponse

func (g GenStatusCodeResponses) Len() int           { return len(g) }
func (g GenStatusCodeResponses) Swap(i, j int)      { g[i], g[j] = g[j], g[i] }
func (g GenStatusCodeResponses) Less(i, j int) bool { return g[i].Code < g[j].Code }

// MarshalJSON marshals these responses to json
//
// This is used by DumpData.
func (g GenStatusCodeResponses) MarshalJSON() ([]byte, error) {
	if g == nil {
		return nil, nil
	}
	responses := make(GenStatusCodeResponses, len(g))
	copy(responses, g)
	// order marshalled output
	sort.Sort(responses)

	var buf bytes.Buffer
	buf.WriteRune('{')
	for i, v := range responses {
		rb, err := json.Marshal(v) //nolint:musttag // OK: we leave json fields identical to go fields. Dumpdata is used for debug.
		if err != nil {
			return nil, err
		}
		if i > 0 {
			buf.WriteRune(',')
		}
		fmt.Fprintf(&buf, "%q:", strconv.Itoa(v.Code))
		buf.Write(rb)
	}
	buf.WriteRune('}')
	return buf.Bytes(), nil
}

// UnmarshalJSON unmarshals this GenStatusCodeResponses from json.
func (g *GenStatusCodeResponses) UnmarshalJSON(data []byte) error {
	var dd map[string]GenResponse
	if err := json.Unmarshal(data, &dd); err != nil { //nolint:musttag // OK: we leave json fields identical to go fields. Dumpdata is used for debug.
		return err
	}
	gg := make(GenStatusCodeResponses, 0, len(dd))
	for _, v := range dd {
		gg = append(gg, v)
	}
	sort.Sort(gg)
	*g = gg
	return nil
}

// GenOperation represents an operation for code generation.
type GenOperation struct {
	GenCommon

	Package      string
	ReceiverName string
	Name         string
	Summary      string
	Description  string
	Method       string
	Path         string
	BasePath     string
	Tags         []string
	UseTags      bool
	RootPackage  string

	Imports        map[string]string
	DefaultImports map[string]string
	ExtraSchemas   GenSchemaList
	PackageAlias   string

	Authorized           bool
	Security             []GenSecurityRequirements // resolved security requirements for the operation
	SecurityDefinitions  GenSecuritySchemes
	SecurityRequirements []analysis.SecurityRequirement // original security requirements as per the spec (for doc)
	Principal            string
	PrincipalIsNullable  bool

	SuccessResponse  *GenResponse
	SuccessResponses []GenResponse
	Responses        GenStatusCodeResponses
	DefaultResponse  *GenResponse

	Params               GenParameters
	ServerParams         GenParameters
	QueryParams          GenParameters
	PathParams           GenParameters
	HeaderParams         GenParameters
	FormParams           GenParameters
	HasQueryParams       bool
	HasPathParams        bool
	HasHeaderParams      bool
	HasFormParams        bool
	HasFormValueParams   bool
	HasFileParams        bool
	HasBodyParams        bool
	HasStreamingForm     bool
	HasStreamingResponse bool
	MultipartFormName    string

	Schemes              []string
	ExtraSchemes         []string
	SchemeOverrides      []string // original scheme overrides for operation, as per spec (for doc)
	ExtraSchemeOverrides []string // original extra scheme overrides for operation, as per spec (for doc)
	ProducesMediaTypes   []string
	ConsumesMediaTypes   []string
	TimeoutName          string
	ContextName          string

	Extensions     map[string]any
	PathExtensions map[string]any // vendor extensions of the path item that holds this operation

	StrictResponders bool
	ReturnErrors     bool
	WantsGetters     bool // generate a Get<Field> method for each parameter on the Params struct (--generate-getters)
	ExternalDocs     *spec.ExternalDocumentation
	Produces         []string // original produces for operation (for doc)
	Consumes         []string // original consumes for operation (for doc)
	GenOpts          *GenOpts

	specTag string // the spec tag that names the package of this operation, if any
}

// ErrPath returns a quoted error location.
func (g GenOperation) ErrPath() string {
	if g.Path == "" {
		return `""`
	}

	return g.Path
}

// GenOperations represents a list of operations to generate
// this implements a sort by operation id.
type GenOperations []GenOperation

func (g GenOperations) Len() int           { return len(g) }
func (g GenOperations) Less(i, j int) bool { return g[i].Name < g[j].Name }
func (g GenOperations) Swap(i, j int)      { g[i], g[j] = g[j], g[i] }

// GenApp represents all the meta data needed to generate an application
// from a swagger spec.
type GenApp struct {
	GenCommon

	APIPackage                 string
	ServerPackageAlias         string
	ImplementationPackageAlias string
	APIPackageAlias            string
	Package                    string
	ReceiverName               string
	Name                       string
	Principal                  string
	PrincipalIsNullable        bool
	DefaultConsumes            string
	DefaultProduces            string
	Host                       string
	BasePath                   string
	Info                       *spec.Info
	ExternalDocs               *spec.ExternalDocumentation
	Tags                       []spec.Tag
	Imports                    map[string]string
	DefaultImports             map[string]string
	Schemes                    []string
	ExtraSchemes               []string
	Consumes                   GenSerGroups
	Produces                   GenSerGroups
	SecurityDefinitions        GenSecuritySchemes
	SecurityRequirements       []analysis.SecurityRequirement // original security requirements as per the spec (for doc)
	Models                     []GenDefinition
	Operations                 GenOperations
	OperationGroups            GenOperationGroups
	// SwaggerJSON is the flattened spec as indented JSON, written to swagger.json in the server package.
	//
	// The generated server embeds it: the runtime routes on it and serves it. With --exclude-spec, the server
	// loads its spec at startup instead.
	SwaggerJSON string
	ExcludeSpec bool
	GenOpts     *GenOpts

	Extensions map[string]any // vendor extensions at the root of the spec
}

// UseGoStructFlags returns true when no strategy is specified or it is set to "go-flags".
func (g *GenApp) UseGoStructFlags() bool {
	if g.GenOpts == nil {
		return true
	}
	return g.GenOpts.FlagStrategy == "" || g.GenOpts.FlagStrategy == "go-flags"
}

// UsePFlags returns true when the flag strategy is set to pflag.
func (g *GenApp) UsePFlags() bool {
	return g.GenOpts != nil && strings.HasPrefix(g.GenOpts.FlagStrategy, "pflag")
}

// UseFlags returns true when the flag strategy is set to flag.
func (g *GenApp) UseFlags() bool {
	return g.GenOpts != nil && strings.HasPrefix(g.GenOpts.FlagStrategy, "flag")
}

// UseIntermediateMode for https://wiki.mozilla.org/Security/Server_Side_TLS#Intermediate_compatibility_.28default.29
func (g *GenApp) UseIntermediateMode() bool {
	return g.GenOpts != nil && g.GenOpts.CompatibilityMode == "intermediate"
}

// UseModernMode for https://wiki.mozilla.org/Security/Server_Side_TLS#Modern_compatibility
func (g *GenApp) UseModernMode() bool {
	return g.GenOpts == nil || g.GenOpts.CompatibilityMode == "" || g.GenOpts.CompatibilityMode == "modern"
}

// GenSerGroups sorted representation of serializer groups.
type GenSerGroups []GenSerGroup

func (g GenSerGroups) Len() int      { return len(g) }
func (g GenSerGroups) Swap(i, j int) { g[i], g[j] = g[j], g[i] }
func (g GenSerGroups) Less(i, j int) bool {
	if g[i].Name == g[j].Name {
		return g[i].MediaType < g[j].MediaType
	}

	return g[i].Name < g[j].Name
}

// NumSerializers yields the total number of serializer entries in this group.
func (g GenSerGroups) NumSerializers() int {
	n := 0
	for _, group := range g {
		n += len(group.AllSerializers)
	}

	return n
}

// GenSerGroup represents a group of serializers: this links a serializer to a list of
// prioritized media types (mime).
type GenSerGroup struct {
	GenSerializer

	// All media types for this serializer. The redundant representation allows for easier use in templates
	AllSerializers GenSerializers
}

// GenSerializers sorted representation of serializers.
type GenSerializers []GenSerializer

func (g GenSerializers) Len() int           { return len(g) }
func (g GenSerializers) Swap(i, j int)      { g[i], g[j] = g[j], g[i] }
func (g GenSerializers) Less(i, j int) bool { return g[i].MediaType < g[j].MediaType }

// GenSerializer represents a single serializer for a particular media type.
type GenSerializer struct {
	AppName        string // Application name
	ReceiverName   string
	Name           string   // Name of the Producer/Consumer (e.g. json, yaml, txt, bin)
	MediaType      string   // mime
	Implementation string   // func implementing the Producer/Consumer
	Parameters     []string // parameters supported by this serializer
}

// GenSecurityScheme represents a security scheme for code generation.
type GenSecurityScheme struct {
	AppName             string
	ID                  string // name of the scheme in the spec
	GoName              string // unique among the schemes of the spec
	Name                string
	ReceiverName        string
	IsBasicAuth         bool
	IsAPIKeyAuth        bool
	IsOAuth2            bool
	IsClientCert        bool // TLS certificate of the client: IsAPIKeyAuth is false
	Scopes              []string
	Source              string
	Principal           string
	PrincipalIsNullable bool

	// from spec.SecurityScheme
	Description      string
	Type             string
	In               string
	Flow             string
	AuthorizationURL string
	TokenURL         string
	Extensions       map[string]any
	ScopesDesc       []GenSecurityScope
}

// GenSecuritySchemes sorted representation of serializers.
type GenSecuritySchemes []GenSecurityScheme

func (g GenSecuritySchemes) Len() int           { return len(g) }
func (g GenSecuritySchemes) Swap(i, j int)      { g[i], g[j] = g[j], g[i] }
func (g GenSecuritySchemes) Less(i, j int) bool { return g[i].ID < g[j].ID }

// GenSecurityRequirement represents a security requirement for an operation.
type GenSecurityRequirement struct {
	Name   string
	Scopes []string
}

// GenSecurityScope represents a scope descriptor for an OAuth2 security scheme.
type GenSecurityScope struct {
	Name        string
	Description string
}

// GenSecurityRequirements represents a compounded security requirement specification.
// In a []GenSecurityRequirements complete requirements specification,
// outer elements are interpreted as optional requirements (OR), and
// inner elements are interpreted as jointly required (AND).
type GenSecurityRequirements []GenSecurityRequirement

func (g GenSecurityRequirements) Len() int           { return len(g) }
func (g GenSecurityRequirements) Swap(i, j int)      { g[i], g[j] = g[j], g[i] }
func (g GenSecurityRequirements) Less(i, j int) bool { return g[i].Name < g[j].Name }

// GenClientOptions holds extra pieces of information
// to generate a client.
type GenClientOptions struct {
	ProducesMediaTypes []string // filled with all producers if any method as more than 1
	ConsumesMediaTypes []string // filled with all consumers if any method as more than 1
}
