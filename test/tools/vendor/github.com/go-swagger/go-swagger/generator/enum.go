// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"go/types"
	"math"
	"strconv"
	"strings"

	"github.com/go-openapi/loads"
	"github.com/go-openapi/spec"
	"github.com/go-openapi/strfmt"
	"github.com/go-openapi/validate"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/funcmaps"
	"github.com/go-swagger/go-swagger/generator/internal/naming"
)

// checkEnum returns an error if a value of the enum of schema cannot be decoded into the Go type of schema.
//
// Generated models declare the values of a scalar enum as Go literals, which fail to build when out of range, and
// decode other enums with json.Unmarshal in an init function, which panics on failure.
//
// The check covers the JSON type of each value, integral values for integers, and the range of the
// Go type picked by the format, such as int8 or float. A null value is accepted: it decodes to the
// zero value. Schemas with several types, no type, or an x-go-type are not checked.
func checkEnum(formats goFormats, schema *spec.Schema) error {
	if len(schema.Enum) == 0 || len(schema.Type) != 1 {
		return nil
	}

	if _, isExternal := schema.Extensions[extensions.GoType]; isExternal {
		return nil
	}

	tpe := schema.Type[0]
	for i, value := range schema.Enum {
		if value == nil {
			continue
		}

		if err := checkEnumValue(formats, tpe, schema.Format, value); err != nil {
			return fmt.Errorf("enum value %s at index %d: %w", enumValueString(value), i, err)
		}
	}

	return nil
}

// warnInvalidValues reports, at the warning level, the enum values of schema and its default that do not validate
// against schema. JSON Schema allows such a value, but no value can match it.
//
// Generated models decode the values of an enum of arrays, objects or formats in an init function, which panics on a
// value it cannot decode. The check validates the whole schema, so it also reports values that decode fine but break
// another rule, such as required or maxLength. Schemas with an x-go-type are not checked.
func warnInvalidValues(d *diagnostics, doc *loads.Document, formats goFormats, name string, schema *spec.Schema) {
	if len(schema.Enum) == 0 || doc == nil {
		return
	}

	if _, isExternal := schema.Extensions[extensions.GoType]; isExternal {
		return
	}

	// the registry of the run validates the formats of the values, as it validates the defaults of the spec
	registry, ok := formats.registry.(strfmt.Registry)
	if !ok {
		registry = strfmt.Default
	}

	report := func(label, path string, value any) {
		if value == nil {
			return
		}

		// the root names the value in the messages of the validator, e.g. "Arr.enum.0.0 in body must be of type integer"
		res := validate.NewSchemaValidator(schema, doc.Spec(), name+"."+path, registry).Validate(value)
		if !res.HasErrors() {
			return
		}

		messages := make([]string, 0, len(res.Errors))
		for _, err := range res.Errors {
			messages = append(messages, err.Error())
		}

		d.reportf(SeverityWarning, CodeInvalidValue, "",
			"%s of %q does not match the schema: %s. The generated code might fail to initialize it",
			label, name, strings.Join(messages, "; "))
	}

	for i, value := range schema.Enum {
		report(fmt.Sprintf("enum value %s at index %d", enumValueString(value), i), "enum."+strconv.Itoa(i), value)
	}

	report("default "+enumValueString(schema.Default), "default", schema.Default)
}

func checkEnumValue(formats goFormats, tpe, format string, value any) error {
	mismatch := fmt.Errorf("does not match type %q", tpe)

	switch tpe {
	case str:
		if _, ok := value.(string); !ok {
			return mismatch
		}
	case boolean:
		if _, ok := value.(bool); !ok {
			return mismatch
		}
	case array:
		if _, ok := value.([]any); !ok {
			return mismatch
		}
	case object:
		if _, ok := value.(map[string]any); !ok {
			return mismatch
		}
	case integer:
		f, ok := enumNumber(value)
		if !ok {
			return mismatch
		}
		if f != math.Trunc(f) {
			return errors.New("is not an integer")
		}
		goType, described, ok := formats.resolve(integer, format)
		if described != nil {
			return nil // the range is unknown
		}
		if !ok {
			goType = typeMapping[integer]
		}
		if _, inRange := integerLiteral(f, goType); !inRange {
			if format == "" {
				return fmt.Errorf("overflows %s", goType)
			}

			return fmt.Errorf("overflows format %q", format)
		}
	case number:
		f, ok := enumNumber(value)
		if !ok {
			return mismatch
		}
		goType, _, _ := formats.resolve(number, format)
		if goType == "float32" && math.Abs(f) > math.MaxFloat32 {
			return fmt.Errorf("overflows format %q", format)
		}
	}

	return nil
}

func enumNumber(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()

		return f, err == nil
	default:
		return 0, false
	}
}

// The ranges of int64 and uint64 as float64: math.MaxInt64 and math.MaxUint64 round up to these powers of 2.
const (
	twoPow63 = 0x1p63
	twoPow64 = 0x1p64
)

// largestExactInteger is 2^53: a float64 holds every integer below it exactly. From 2^53 on, two integers can read
// as the same float64: 2^53+1 reads as 2^53.
const largestExactInteger = 1 << 53

// integerRange returns the range [lo, hi) of the Go integer type goType. ok is false when goType is not an integer
// type.
func integerRange(goType string) (lo, hi float64, ok bool) {
	switch goType {
	case "int8":
		return math.MinInt8, math.MaxInt8 + 1, true
	case "int16":
		return math.MinInt16, math.MaxInt16 + 1, true
	case "int32":
		return math.MinInt32, math.MaxInt32 + 1, true
	case "int", "int64":
		return -twoPow63, twoPow63, true
	case "uint8":
		return 0, math.MaxUint8 + 1, true
	case "uint16":
		return 0, math.MaxUint16 + 1, true
	case "uint32":
		return 0, math.MaxUint32 + 1, true
	case "uint", "uint64":
		return 0, twoPow64, true
	default:
		return 0, 0, false
	}
}

// integerLiteral returns f as a Go integer literal of type goType. ok is false when f is not an integer, or falls
// outside the range of goType.
//
// The literal is exact: strconv.FormatFloat would print the shortest decimal that parses back to f, padded with
// zeros, and -2^63 would print as -9223372036854776000, which overflows int64.
func integerLiteral(f float64, goType string) (literal string, ok bool) {
	lo, hi, isInteger := integerRange(goType)
	if !isInteger || math.Trunc(f) != f || f < lo || f >= hi {
		return "", false
	}

	if lo < 0 {
		return strconv.FormatInt(int64(f), 10), true
	}

	return strconv.FormatUint(uint64(f), 10), true
}

// enumValueString returns value for an error message: a string quoted, a whole number in full, anything else as JSON.
func enumValueString(value any) string {
	if s, ok := value.(string); ok {
		return strconv.Quote(s)
	}

	// json.Marshal writes 2^63 as 9223372036854776000
	if f, ok := value.(float64); ok && math.Trunc(f) == f && math.Abs(f) < 1e21 {
		return strconv.FormatFloat(f, 'f', 0, 64)
	}

	b, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}

	return string(b)
}

// planEnums sets the generated names of every enum declared for the rendered type top, and lists them in top.enums.
//
// It follows the declarations in schemavalidator.gotmpl, site by site: the enum of the type itself, of its items, of
// its additionalProperties and additionalItems, and those of its properties, including the properties of allOf
// members. The enums of the schemas rendered inline below those come last, in top.NestedEnums: see planNested.
// Names are built from the type (top) and the schema that holds the enum, as the templates did inline.
//
// location is the JSON pointer of top in the spec, or empty when top has none (an extra schema). The planner reports
// invalid names extensions at it.
//
// Nothing is planned when schema.gotmpl renders no validators for top: see [rendersValidators].
func planEnums(mangler naming.Mangler, d *diagnostics, location string, top *GenSchema) {
	if !rendersValidators(top) {
		return
	}

	p := &enumPlanner{mangler: mangler, diagnostics: d, location: location, top: top}
	p.planTop()

	for i := range top.Properties {
		prop := &top.Properties[i]
		if prop.Required || prop.HasValidations {
			p.planProperty(prop, p.locate("properties", prop.Name), true)
		}
	}

	for i := range top.AllOf {
		member := &top.AllOf[i]
		for j := range member.Properties {
			prop := &member.Properties[j]
			if !top.IsDiscriminator(prop.OriginalName) && (prop.Required || prop.HasValidations) {
				p.planProperty(prop, p.locate("allOf", strconv.Itoa(i), "properties", prop.Name), false)
			}
		}
	}

	p.planNested()

	for _, enum := range p.enums {
		enum.SwitchExpr, enum.Cases = switchCases(enum)
		enum.Elements = elements(enum)
	}

	top.enums = p.enums
}

// rendersValidators tells if schema.gotmpl renders the validators of top, which declare its enums. A discriminated
// base type, for instance, gets an empty Validate method and no enum declarations.
func rendersValidators(top *GenSchema) bool {
	if !top.IncludeValidator || top.IsSuperAlias || top.IsEmbedded {
		return false
	}

	if hasUntypedEnum(top) {
		return true
	}

	return !top.IsInterface && !top.IsStream && (top.Required || top.HasValidations || top.HasBaseType)
}

type enumPlanner struct {
	mangler     naming.Mangler
	diagnostics *diagnostics
	location    string
	top         *GenSchema
	enums       []*GenEnum
}

// locate returns the JSON pointer of a schema under top, or empty when top has no location.
func (p *enumPlanner) locate(tokens ...string) string {
	return locateUnder(p.location, tokens...)
}

// add records enum as declared for the schema that owner names, and returns it.
func (p *enumPlanner) add(enum *GenEnum, owner, location string) *GenEnum {
	enum.owner = owner
	enum.location = location
	p.enums = append(p.enums, enum)
	p.warnInexactIntegers(enum)

	return enum
}

// warnInexactIntegers reports the integer values of enum from 2^53 on. The spec loader reads numbers as float64,
// which holds every integer below 2^53 only: such a value may differ from the spec.
func (p *enumPlanner) warnInexactIntegers(enum *GenEnum) {
	if enum.valueType == nil || enum.valueType.SwaggerType != integer {
		return
	}

	for _, value := range enum.Values {
		if f, isNumber := enumNumber(value); isNumber && math.Abs(f) >= largestExactInteger {
			p.diagnostics.reportf(SeverityWarning, CodeInexactInteger, enum.location,
				"enum value %s of %s is 2^53 or more: the spec is read with float64 numbers, so the value may be rounded",
				enumValueString(value), enum.owner)
		}
	}
}

// variant returns the part of a constant name that comes from an enum value.
func (p *enumPlanner) variant(value string) string {
	return p.mangler.ExportedName(funcmaps.CleanupEnumVariant(value))
}

// enumHolder is the spec object that holds an enum: the type of its values, and its vendor extensions.
//
// A schema, a parameter, the items of a parameter and a header can hold one.
type enumHolder struct {
	valueType  *resolvedType
	extensions spec.Extensions
}

// schemaHolder returns schema as the holder of its enum.
func schemaHolder(schema *GenSchema) enumHolder {
	return enumHolder{valueType: &schema.resolvedType, extensions: schema.Extensions}
}

// consts returns the constants of the enum of holder: see [canHoldConsts].
//
// When holder sets x-go-enum-varnames or x-enum-varnames, the listed names are used, one per value. Otherwise, when
// byDefault is set, each value gets a constant named prefix + variant.
//
// Each constant gets the description of its value, from x-enum-descriptions or x-go-enum-desc.
func (p *enumPlanner) consts(holder enumHolder, owner, location, prefix string, values []any, byDefault bool) []GenEnumConst {
	if !canHoldConsts(holder.valueType) {
		return nil
	}

	names, named := p.varNames(holder, owner, location, len(values))
	if !named && !byDefault {
		return nil
	}

	descriptions := p.descriptions(holder, owner, location, values)
	consts := make([]GenEnumConst, 0, len(values))
	seen := make(map[string]bool, len(values))
	for i, value := range values {
		literal, text, ok := enumLiteral(holder.valueType, value)
		if !ok || seen[literal] {
			continue
		}
		seen[literal] = true

		var name string
		switch {
		case !named:
			name = prefix + p.variant(text)
		case i < len(names) && names[i] != "":
			name = p.mangler.ExportedName(names[i])
		default:
			continue
		}

		consts = append(consts, GenEnumConst{
			Name:        name,
			Value:       value,
			Literal:     literal,
			Description: descriptions[i],
		})
	}

	return consts
}

// varNames returns the constant names that holder lists for its enum of count values, from x-go-enum-varnames, or
// else from x-enum-varnames. It reports a list that is not a list of strings, or whose length is not count.
//
// An entry that is not a string is skipped: its value gets no constant.
func (p *enumPlanner) varNames(holder enumHolder, owner, location string, count int) ([]string, bool) {
	key := extensions.GoEnumVarNames
	raw, ok := holder.extensions[key]
	if !ok {
		key = extensions.EnumVarNames
		if raw, ok = holder.extensions[key]; !ok {
			return nil, false
		}
	}

	list, ok := raw.([]any)
	if !ok {
		p.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, location,
			"%s of %s is not a list of names: skipped", key, owner)

		return nil, false
	}

	names := make([]string, len(list))
	for i, entry := range list {
		name, isString := entry.(string)
		if !isString {
			p.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, location,
				"%s of %s: entry %d is not a string: the value %s gets no constant", key, owner, i, enumValueString(entry))

			continue
		}
		names[i] = name
	}

	switch {
	case len(names) < count:
		p.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, location,
			"%s of %s lists %d names for %d values: the values without a name get no constant", key, owner, len(names), count)
	case len(names) > count:
		p.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, location,
			"%s of %s lists %d names for %d values: the extra names are skipped", key, owner, len(names), count)
	}

	return names, true
}

// descriptions returns the description of each value of the enum of holder, from x-enum-descriptions, or else from
// x-go-enum-desc. A value without a description gets an empty string. It reports an extension it cannot read.
//
// x-enum-descriptions is a list with one description per value, by position. x-go-enum-desc is either such a list, or
// the string codescan writes: see [goEnumDescLines].
func (p *enumPlanner) descriptions(holder enumHolder, owner, location string, values []any) []string {
	if raw, ok := holder.extensions[extensions.EnumDescriptions]; ok {
		return p.descriptionList(extensions.EnumDescriptions, raw, owner, location, values)
	}

	raw, ok := holder.extensions[extensions.GoEnumDesc]
	if !ok {
		return make([]string, len(values))
	}

	if desc, isString := raw.(string); isString {
		return p.goEnumDescLines(desc, owner, location, values)
	}

	return p.descriptionList(extensions.GoEnumDesc, raw, owner, location, values)
}

// descriptionList returns the descriptions that the extension key lists, one per value, by position.
func (p *enumPlanner) descriptionList(key string, raw any, owner, location string, values []any) []string {
	descriptions := make([]string, len(values))

	list, isList := raw.([]any)
	if !isList {
		p.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, location,
			"%s of %s is not a list of descriptions: skipped", key, owner)

		return descriptions
	}

	if len(list) != len(values) {
		p.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, location,
			"%s of %s lists %d descriptions for %d values", key, owner, len(list), len(values))
	}

	for i, entry := range list {
		if i >= len(values) {
			break
		}
		description, isString := entry.(string)
		if !isString {
			p.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, location,
				"%s of %s: entry %d is not a string: skipped", key, owner, i)

			continue
		}
		descriptions[i] = strings.TrimSpace(description)
	}

	return descriptions
}

// goEnumDescLines returns the descriptions in desc, an x-go-enum-desc string as codescan writes it.
//
// codescan writes one line per constant, and cannot tell the order of the values: each line starts with its value,
// and goes to the value it starts with, wherever it sits. When several values start a line ("a" and "a b"), the
// longest one wins. A line that starts with no value is reported and skipped.
func (p *enumPlanner) goEnumDescLines(desc, owner, location string, values []any) []string {
	descriptions := make([]string, len(values))

	for n, line := range strings.Split(desc, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}

		match, matchLen := -1, -1
		var description string
		for i, value := range values {
			text, found, ok := goEnumDescLine(line, value)
			if ok && len(text) > matchLen {
				match, matchLen, description = i, len(text), found
			}
		}

		if match < 0 {
			p.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, location,
				"%s of %s: line %d does not start with a value of the enum: skipped", extensions.GoEnumDesc, owner, n+1)

			continue
		}
		descriptions[match] = description
	}

	return descriptions
}

// goEnumDescLine returns the description in one line of x-go-enum-desc, when the line starts with value, and the text
// of value it starts with.
//
// codescan writes the value, the name of its Go constant, then the doc comment of the constant, if any:
// "available StatusAvailable the pet is for sale". The constant name is dropped: the generated constant may have
// another name.
//
// codescan writes the value with %v of its Go value: an integer constant as 1000000, a float as 1e-07. The spec
// decodes every number as a float64, whose %v is 1e+06 for that integer: a number also matches its JSON text.
func goEnumDescLine(line string, value any) (text, description string, ok bool) {
	line = strings.TrimRight(line, " \t\r")
	for _, text := range enumDescTexts(value) {
		rest, found := strings.CutPrefix(line, text)
		if !found || (rest != "" && rest[0] != ' ') {
			continue
		}

		_, description, _ := strings.Cut(strings.TrimSpace(rest), " ")

		return text, strings.TrimSpace(description), true
	}

	return "", "", false
}

// enumDescTexts returns the texts that stand for value at the start of an x-go-enum-desc line.
func enumDescTexts(value any) []string {
	texts := []string{fmt.Sprint(value)}
	if _, isNumber := enumNumber(value); !isNumber {
		return texts
	}

	if raw, err := json.Marshal(value); err == nil && string(raw) != texts[0] {
		texts = append(texts, string(raw))
	}

	return texts
}

// memberReceiver returns the receiver of the validators declared for the properties of the type.
func (p *enumPlanner) memberReceiver(receiverName string) string {
	top := p.top
	if len(top.Discriminates) > 0 {
		return receiverName + " *" + p.mangler.CamelName(top.Name)
	}

	return receiverName + " *" + exportedOrName(top)
}

func exportedOrName(schema *GenSchema) string {
	if schema.IsExported {
		return schema.GoName
	}

	return schema.Name
}

// takesPointer tells if a validator takes a pointer to a value of schema.
func takesPointer(schema *GenSchema) bool {
	return schema.IsTuple || schema.IsComplexObject || schema.IsAdditionalProperties
}

// canHoldConsts tells if a Go constant can hold enum values of type t: a string, a strfmt type with a string
// underlying type such as strfmt.UUID, an integer, a number or a boolean.
//
// Formats with another underlying type get no constants: strfmt.Date and strfmt.DateTime (time.Time),
// strfmt.Duration (an integer written as a string), strfmt.ULID (a struct). Neither does a type from x-go-type.
func canHoldConsts(t *resolvedType) bool {
	if t.IsExternal {
		return false
	}

	switch t.SwaggerType {
	case str:
		return isStringKind(t)
	case integer, number, boolean:
		_, isPrimitive := primitives[underlyingGoType(t)]

		return isPrimitive
	default:
		return false
	}
}

// isStringKind tells if enum values of type t have a Go type whose underlying type is string: string, or one of
// the strfmt types with a string underlying type. A type from x-go-type is not one.
func isStringKind(t *resolvedType) bool {
	if t.IsExternal || t.SwaggerType != str {
		return false
	}

	goType := underlyingGoType(t)
	if goType == "string" {
		return true
	}

	return t.isFormatType(goType) && t.IsStringFormat()
}

// underlyingGoType returns the Go type t, or the type it aliases.
func underlyingGoType(t *resolvedType) string {
	if t.IsAliased && t.AliasedType != "" {
		return t.AliasedType
	}

	return t.GoType
}

// enumLiteral returns the Go literal of an enum value of type t, and the text its constant is named after.
//
// A string is quoted. An integer is written in full: "1000000", not "1e+06" as %v would write it. A number or a
// boolean is written as JSON text. A value of another JSON type, such as null, gets no literal, nor does a number
// that the Go type cannot hold: see [integerLiteral] and [fitsFloatType].
func enumLiteral(t *resolvedType, value any) (literal, text string, ok bool) {
	switch t.SwaggerType {
	case str:
		s, isString := value.(string)
		if !isString {
			return "", "", false
		}

		return fmt.Sprintf("%q", s), s, true
	case boolean:
		b, isBool := value.(bool)
		if !isBool {
			return "", "", false
		}

		text = strconv.FormatBool(b)

		return text, text, true
	case integer:
		f, isNumber := enumNumber(value)
		if !isNumber {
			return "", "", false
		}

		text, ok = integerLiteral(f, underlyingGoType(t))

		return text, text, ok
	case number:
		f, isNumber := enumNumber(value)
		if !isNumber || !fitsFloatType(f, underlyingGoType(t)) {
			return "", "", false
		}

		raw, err := json.Marshal(value)
		if err != nil {
			return "", "", false
		}
		text = string(raw)

		return text, text, true
	default:
		return "", "", false
	}
}

// fitsFloatType tells if a constant of type goType holds f: a float32 constant cannot exceed math.MaxFloat32, and
// Go would round a value too small for it to 0.
func fitsFloatType(f float64, goType string) bool {
	if goType != "float32" {
		return true
	}

	return math.Abs(f) <= math.MaxFloat32 && (f == 0 || float32(f) != 0)
}

// switchCases returns the expression and the cases of a switch that checks a value of enum. It returns no cases
// when a switch cannot do the check: ValidateFunc then calls validate.EnumCase.
//
// A switch needs a Go literal for every value, so it applies to the types of [canHoldConsts]. A value passed by
// pointer and a null value keep validate.EnumCase. Each case is the name of the constant of the value, or else its
// literal.
//
// A case-insensitive enum switches on the value in lower case: its cases are the values in lower case, computed
// here so they stay constant. Values that differ only by case get one case, since Go rejects duplicate cases.
func switchCases(enum *GenEnum) (expr string, cases []string) {
	if enum.ValuePointer || enum.valueType == nil || !canHoldConsts(enum.valueType) {
		return "", nil
	}

	expr = enum.SwitchOn("value")

	named := make(map[string]string, len(enum.Consts))
	if !enum.IsCI {
		for _, c := range enum.Consts {
			named[c.Literal] = c.Name
		}
	}

	cases = make([]string, 0, len(enum.Values))
	seen := make(map[string]bool, len(enum.Values))
	for _, value := range enum.Values {
		literal, text, ok := enumLiteral(enum.valueType, value)
		if !ok {
			return "", nil
		}
		if enum.IsCI {
			literal = fmt.Sprintf("%q", strings.ToLower(text))
		}
		if seen[literal] {
			continue
		}
		seen[literal] = true

		if name, isNamed := named[literal]; isNamed {
			cases = append(cases, name)

			continue
		}
		cases = append(cases, literal)
	}

	return expr, cases
}

// CmpFunc returns the Go function that compares a value with the ones of the enum: see [resolvedType.CmpFunc].
//
// It is empty when ValidateFunc compares them with validate.EnumCase.
func (e *GenEnum) CmpFunc() string {
	if e.ValuePointer || e.valueType == nil {
		return ""
	}

	return e.valueType.CmpFunc()
}

// SwitchOn returns the expression that a switch on value checks against the cases: value, or value in lower case
// when IsCI is set.
func (e *GenEnum) SwitchOn(value string) string {
	switch {
	case !e.IsCI:
		return value
	case e.ConstType != "string":
		return "strings.ToLower(string(" + value + "))"
	default:
		return "strings.ToLower(" + value + ")"
	}
}

// elements returns the Go expressions of the values of enum, for a slice literal: the name of the constant of each
// value, or else its literal. It returns nil when a value has no literal.
func elements(enum *GenEnum) []string {
	if enum.valueType == nil || !canHoldConsts(enum.valueType) {
		return nil
	}

	named := make(map[string]string, len(enum.Consts))
	for _, c := range enum.Consts {
		named[c.Literal] = c.Name
	}

	out := make([]string, 0, len(enum.Values))
	for _, value := range enum.Values {
		literal, _, ok := enumLiteral(enum.valueType, value)
		if !ok {
			return nil
		}
		if name, isNamed := named[literal]; isNamed {
			literal = name
		}
		out = append(out, literal)
	}

	return out
}

// uniqueValues returns values without the values listed again: two values are the same when their JSON text is.
func uniqueValues(values []any) []any {
	unique := make([]any, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		raw, err := json.Marshal(value)
		if err == nil {
			if seen[string(raw)] {
				continue
			}
			seen[string(raw)] = true
		}
		unique = append(unique, value)
	}

	return unique
}

// exactIntegers returns values with each integer as a json.Number written in full, when valueType is an integer
// type: the init function of a model decodes the JSON text of the values into the Go type, and json.Marshal writes
// -2^63 as -9223372036854776000, which overflows int64.
func exactIntegers(values []any, valueType *resolvedType) []any {
	if valueType.SwaggerType != integer {
		return values
	}

	goType := underlyingGoType(valueType)
	for i, value := range values {
		f, isNumber := enumNumber(value)
		if !isNumber {
			continue
		}
		if valueType.IsNumberFormat() {
			values[i] = json.Number(numberText(f))
		} else if literal, ok := integerLiteral(f, goType); ok {
			values[i] = json.Number(literal)
		}
	}

	return values
}

// newEnum returns the enum of values, whose type is that of valueSchema. A value listed twice is kept once.
//
// Only a string enum can be case-insensitive: isCI is ignored for other types.
func newEnum(values []any, valueSchema *GenSchema, isCI bool) *GenEnum {
	enum := newValueEnum(values, &valueSchema.resolvedType, isCI)
	enum.ValueSchema = valueSchema

	return enum
}

// newValueEnum returns the enum of values, whose type is valueType, with no schema: the enum of a parameter or a
// header.
func newValueEnum(values []any, valueType *resolvedType, isCI bool) *GenEnum {
	return &GenEnum{
		ConstType:   valueType.GoType,
		IsNamedType: isNamedType(valueType.GoType),
		Values:      exactIntegers(uniqueValues(values), valueType),
		IsScalar:    valueType.IsScalar,
		IsCI:        isCI && isStringKind(valueType),
		valueType:   valueType,
	}
}

// Holder names the schema, parameter or header that holds the enum, as in doc comments and diagnostics: for example
// "Pet.status", or "listPets parameter size" with its operation or response.
func (e *GenEnum) Holder() string {
	return e.owner
}

// isNamedType tells if goType is a defined type that a doc link can point to: an identifier, maybe qualified by a
// package, that is not predeclared. It is false for string, []int64 or map[string]any.
func isNamedType(goType string) bool {
	pkg, name, qualified := strings.Cut(goType, ".")
	if !qualified {
		return token.IsIdentifier(goType) && types.Universe.Lookup(goType) == nil
	}

	return token.IsIdentifier(pkg) && token.IsIdentifier(name)
}

func (p *enumPlanner) planTop() {
	top := p.top
	camel := p.mangler.CamelName(top.Name)
	owner := top.Name

	if len(top.Enum) > 0 {
		enum := p.add(newEnum(top.Enum, top, top.IsEnumCI), owner, p.location)
		enum.SliceVar = camel + "Enum"
		enum.ValidateFunc = "validate" + top.GoName + "Enum"
		enum.ValuesFunc = top.GoName + "EnumValues"
		enum.ValuePointer = takesPointer(top)
		enum.Receiver = top.ReceiverName + " " + exportedOrName(top)
		switch {
		case top.IsInterface:
			// an interface type has no methods: its values are checked by an exported function, which the code that
			// uses the type calls.
			enum.ValidateFunc = untypedEnumValidator(top.GoName)
			enum.Receiver = ""
		case !top.IsPrimitive:
			enum.Receiver = top.ReceiverName + " *" + exportedOrName(top)
		}
		prefix := top.GoType
		if top.enumConstPrefix != "" {
			prefix = top.enumConstPrefix
		}
		enum.Consts = p.consts(schemaHolder(top), owner, p.location, prefix, top.Enum, true)
		top.GenEnum = enum
	}

	if items := top.ItemsEnumSchema; len(top.ItemsEnum) > 0 && items != nil {
		location := p.locate("items")
		enum := p.add(newEnum(top.ItemsEnum, items, top.IsEnumCI), owner+".items", location)
		enum.SliceVar = camel + "ItemsEnum"
		enum.ValidateFunc = "validate" + top.GoName + "ItemsEnum"
		enum.ValuesFunc = top.GoName + "ItemsEnumValues"
		enum.ValuePointer = takesPointer(top)
		enum.Receiver = top.ReceiverName + " *" + exportedOrName(top)
		enum.Consts = p.consts(schemaHolder(items), owner+".items", location, top.GoName+"Items", top.ItemsEnum, true)
		p.setItemsEnum(top, enum)
	}

	if ap := top.AdditionalProperties; ap != nil && len(ap.Enum) > 0 {
		location := p.locate("additionalProperties")
		enum := p.add(newEnum(ap.Enum, ap, ap.IsEnumCI), owner+".additionalProperties", location)
		enum.SliceVar = p.mangler.CamelName(ap.Name) + "ValueEnum"
		enum.ValidateFunc = "validate" + ap.GoName + "ValueEnum"
		enum.ValuesFunc = top.GoName + "ValueEnumValues"
		enum.ValuePointer = takesPointer(ap)
		enum.Receiver = ap.ReceiverName + " *" + exportedOrName(ap)
		enum.Consts = p.consts(schemaHolder(ap), enum.owner, location, "", ap.Enum, false)
		ap.GenEnum = enum
	}

	if ai := top.AdditionalItems; top.HasAdditionalItems && ai != nil && len(ai.Enum) > 0 {
		location := p.locate("additionalItems")
		enum := p.add(newEnum(ai.Enum, ai, top.IsEnumCI), owner+".additionalItems", location)
		enum.SliceVar = camel + "ItemsEnum"
		enum.ValidateFunc = "validate" + top.GoName + "ItemsEnum"
		enum.ValuesFunc = top.GoName + "AdditionalItemsEnumValues"
		enum.ValuePointer = takesPointer(ai)
		enum.Receiver = p.memberReceiver(top.ReceiverName)
		enum.Consts = p.consts(schemaHolder(ai), enum.owner, location, "", ai.Enum, false)
		ai.GenEnum = enum
	}
}

// planProperty sets the enum names of a property of the type, at location in the spec. Properties of allOf members
// get no constants for their own enum by default (withConsts false), as before: only names from the spec.
func (p *enumPlanner) planProperty(prop *GenSchema, location string, withConsts bool) {
	top := p.top
	camel := p.mangler.CamelName(top.Name)
	owner := top.Name + "." + prop.Name

	if len(prop.Enum) > 0 {
		enum := p.add(newEnum(prop.Enum, prop, prop.IsEnumCI), owner, location)
		enum.SliceVar = camel + "Type" + prop.GoName + "PropEnum"
		enum.ValidateFunc = "validate" + prop.GoName + "Enum"
		enum.ValuesFunc = top.GoName + prop.GoName + "EnumValues"
		enum.ValuePointer = takesPointer(prop)
		enum.Receiver = p.memberReceiver(prop.ReceiverName)
		enum.Consts = p.consts(schemaHolder(prop), owner, location, top.GoName+p.mangler.ExportedName(prop.Name), prop.Enum, withConsts)
		prop.GenEnum = enum
	}

	if items := prop.ItemsEnumSchema; len(prop.ItemsEnum) > 0 && items != nil {
		itemsLocation := locateUnder(location, "items")
		enum := p.add(newEnum(prop.ItemsEnum, items, prop.IsEnumCI), owner+".items", itemsLocation)
		enum.SliceVar = camel + prop.GoName + "ItemsEnum"
		enum.ValidateFunc = "validate" + prop.GoName + "ItemsEnum"
		enum.ValuesFunc = top.GoName + prop.GoName + "ItemsEnumValues"
		enum.ValuePointer = takesPointer(items)
		enum.Receiver = p.memberReceiver(prop.ReceiverName)
		enum.Consts = p.consts(schemaHolder(items), enum.owner, itemsLocation, top.GoName+prop.GoName+"Items", prop.ItemsEnum, true)
		p.setItemsEnum(prop, enum)
	}

	if ai := prop.AdditionalItems; ai != nil && len(ai.Enum) > 0 {
		aiLocation := locateUnder(location, "additionalItems")
		enum := p.add(newEnum(ai.Enum, ai, prop.IsEnumCI), owner+".additionalItems", aiLocation)
		enum.SliceVar = camel + "Type" + prop.GoName + "PropEnum"
		enum.ValidateFunc = "validate" + prop.GoName + "Enum"
		enum.ValuesFunc = top.GoName + prop.GoName + "AdditionalItemsEnumValues"
		enum.ValuePointer = takesPointer(ai)
		enum.Receiver = p.memberReceiver(prop.ReceiverName)
		enum.Consts = p.consts(schemaHolder(ai), enum.owner, aiLocation, "", ai.Enum, false)
		ai.GenEnum = enum
	}

	if ap := prop.AdditionalProperties; ap != nil && len(ap.Enum) > 0 {
		apLocation := locateUnder(location, "additionalProperties")
		enum := p.add(newEnum(ap.Enum, ap, ap.IsEnumCI), owner+".additionalProperties", apLocation)
		enum.SliceVar = camel + ap.GoName + "ValueEnum"
		enum.ValidateFunc = "validate" + ap.GoName + "ValueEnum"
		enum.ValuesFunc = top.GoName + ap.GoName + "ValueEnumValues"
		enum.ValuePointer = takesPointer(ap)
		enum.Receiver = p.memberReceiver(ap.ReceiverName)
		enum.Consts = p.consts(schemaHolder(ap), enum.owner, apLocation, "", ap.Enum, false)
		ap.GenEnum = enum
	}
}

// planNested plans the enums that the validators of the type check inline, below its properties, items and additional
// properties: those of an anonymous struct, such as an inline allOf, and of the arrays and maps that hold one.
//
// These schemas have no Validate method, so the type declares their enums. It follows the calls to propertyvalidator in
// schemavalidator.gotmpl.
func (p *enumPlanner) planNested() {
	top := p.top
	declared := len(p.enums)

	p.planInlineProperties(top, "", p.location, func(prop *GenSchema, isMember bool) bool {
		return (prop.Required || prop.HasValidations) && (!isMember || !top.IsDiscriminator(prop.OriginalName))
	})
	if top.Items != nil {
		p.planInline(top.Items, "Items", p.locate("items"))
	}
	if top.AdditionalProperties != nil {
		p.planInline(top.AdditionalProperties, "Value", p.locate("additionalProperties"))
	}

	top.NestedEnums = p.enums[declared:]
}

// planInlineProperties calls planInline on the properties of schema and of its allOf members that validates accepts.
func (p *enumPlanner) planInlineProperties(schema *GenSchema, path, location string, validates func(prop *GenSchema, isMember bool) bool) {
	for i := range schema.AllOf {
		member := &schema.AllOf[i]
		for j := range member.Properties {
			prop := &member.Properties[j]
			if validates(prop, true) {
				p.planInline(prop, path+prop.GoName, locateUnder(location, "allOf", strconv.Itoa(i), "properties", prop.Name))
			}
		}
	}

	for i := range schema.Properties {
		prop := &schema.Properties[i]
		if validates(prop, false) {
			p.planInline(prop, path+prop.GoName, locateUnder(location, "properties", prop.Name))
		}
	}
}

// planInline plans the enum of schema, unless it has one planned, then those of the schemas rendered inline in it.
//
// path is the Go name of schema below the type: the names of the properties that lead to it, with "Items" for the items
// of an array and "Value" for the values of a map. The names of the enum are built from it, so two properties with the
// same name do not share a validator. Like those of allOf members, these enums get no constants by default.
func (p *enumPlanner) planInline(schema *GenSchema, path, location string) {
	if schema.IsAliased && !schema.IsAnonymous {
		return // a named type validates itself
	}

	if len(schema.Enum) > 0 && schema.GenEnum == nil {
		top := p.top
		enum := p.add(newEnum(schema.Enum, schema, schema.IsEnumCI), top.Name+"."+path, location)
		enum.SliceVar = p.mangler.CamelName(top.Name) + "Type" + path + "PropEnum"
		enum.ValidateFunc = "validate" + path + "Enum"
		enum.ValuesFunc = top.GoName + path + "EnumValues"
		enum.ValuePointer = takesPointer(schema)
		enum.Receiver = p.memberReceiver(schema.ReceiverName)
		enum.Consts = p.consts(schemaHolder(schema), enum.owner, location, "", schema.Enum, false)
		schema.GenEnum = enum
	}

	switch {
	case schema.IsArray && schema.Items != nil:
		p.planInline(schema.Items, path+"Items", locateUnder(location, "items"))
	case schema.IsMap && schema.AdditionalProperties != nil:
		p.planInline(schema.AdditionalProperties, path+"Value", locateUnder(location, "additionalProperties"))
	case schema.IsAnonymous:
		// objectvalidator renders all of them
		p.planInlineProperties(schema, path, location, func(*GenSchema, bool) bool { return true })
	}
}

// locateUnder returns the JSON pointer of a schema under location, or empty when location is empty.
func locateUnder(location string, tokens ...string) string {
	if location == "" {
		return ""
	}

	return location + pointerTo(tokens...)
}

// setItemsEnum sets the items enum on holder, and on the innermost items that carry it: the validators of every
// depth call the same method.
func (p *enumPlanner) setItemsEnum(holder *GenSchema, enum *GenEnum) {
	holder.ItemsGenEnum = enum
	for items := holder.Items; items != nil; items = items.Items {
		if len(items.Enum) > 0 {
			items.GenEnum = enum
		}
	}
}

// planParameterEnums sets the enums of param, a parameter other than a body parameter, and of its nested array items.
// opName is the name of the operation, location the JSON pointer of the operation in the spec.
//
// Constants are named <Op>Params<Param><Variant>, with one more "Items" per level of items: the Params type of the
// operation, then the field of the parameter. The slice variable is <op>Params<Param>Enum, likewise.
func planParameterEnums(mangler naming.Mangler, d *diagnostics, wantsTypes bool, opName, location string, param *GenParameter) {
	p := &enumPlanner{mangler: mangler, diagnostics: d, location: location}
	owner := opName + " parameter " + param.Name
	prefix := mangler.ExportedName(opName) + "Params" + param.GoName
	varPrefix := mangler.CamelName(opName) + "Params" + param.GoName

	param.GenEnum = p.valueEnum(param.Enum, &param.resolvedType, param.Extensions, param.IsEnumCI, owner, prefix, varPrefix)
	p.typeEnum(wantsTypes, param.Enum, param.GenEnum, &param.resolvedType, param.Extensions, owner, prefix)
	levels := []*resolvedType{&param.resolvedType}

	for child := param.Child; child != nil; child = child.Child {
		owner += ".items"
		prefix += "Items"
		varPrefix += "Items"
		child.GenEnum = p.valueEnum(child.Enum, &child.resolvedType, child.Extensions, child.IsEnumCI, owner, prefix, varPrefix)
		p.typeEnum(wantsTypes, child.Enum, child.GenEnum, &child.resolvedType, child.Extensions, owner, prefix)
		levels = append(levels, &child.resolvedType)
	}

	retypeArrays(levels)
}

// planHeaderEnums plans the constants of the enums of a response header and of its nested array items, declared at
// location. They are named after the response type and the header, for example ListPetsOKXRateLimitHigh, with one
// "Items" per level of items. Response headers are not validated: the enums have no slice variable, and the function
// that returns the values builds a new slice.
func planHeaderEnums(mangler naming.Mangler, d *diagnostics, wantsTypes bool, responseName, location string, header *GenHeader) {
	p := &enumPlanner{mangler: mangler, diagnostics: d, location: location}
	owner := responseName + " header " + header.Name
	prefix := mangler.ExportedName(responseName) + header.GoName

	header.GenEnum = p.valueEnum(header.Enum, &header.resolvedType, header.Extensions, header.IsEnumCI, owner, prefix, "")
	p.typeEnum(wantsTypes, header.Enum, header.GenEnum, &header.resolvedType, header.Extensions, owner, prefix)
	levels := []*resolvedType{&header.resolvedType}

	for child := header.Child; child != nil; child = child.Child {
		owner += ".items"
		prefix += "Items"
		child.GenEnum = p.valueEnum(child.Enum, &child.resolvedType, child.Extensions, child.IsEnumCI, owner, prefix, "")
		p.typeEnum(wantsTypes, child.Enum, child.GenEnum, &child.resolvedType, child.Extensions, owner, prefix)
		levels = append(levels, &child.resolvedType)
	}

	retypeArrays(levels)
}

// planBodyEnum plans the enum of param, an inline body parameter whose schema is an interface (any) with an enum.
// The values are decoded from JSON, and checked by a method of the Params type of the operation opName: no constants.
func planBodyEnum(mangler naming.Mangler, d *diagnostics, opName, location string, param *GenParameter) {
	p := &enumPlanner{mangler: mangler, diagnostics: d, location: location}
	schema := param.Schema
	params := mangler.ExportedName(opName) + "Params"

	enum := p.add(newEnum(schema.Enum, schema, false), opName+" parameter "+param.Name, location)
	enum.SliceVar = mangler.CamelName(opName) + "Params" + param.ID + "Enum"
	enum.ValidateFunc = "validate" + param.ID + "Enum"
	enum.ValuesFunc = params + param.ID + "EnumValues"
	enum.Receiver = param.ReceiverName + " *" + params
	schema.GenEnum = enum
}

// typeEnum gives enum, of the values of type t, the defined type that the spec or the option wants ask for: see
// [requestedEnumType]. The constants then have that type, and t becomes it, with the type of the values as
// AliasedType. prefix is the prefix of the constants, and the name inferred.
func (p *enumPlanner) typeEnum(wants bool, values []any, enum *GenEnum, t *resolvedType, ext spec.Extensions, owner, prefix string) {
	if len(values) == 0 {
		return
	}

	name, ok := requestedEnumType(p.diagnostics, p.mangler, wants, ext, t, owner, prefix)
	if !ok || enum == nil {
		return
	}

	enum.DeclaredType = t.GoType
	enum.ConstType = name
	enum.IsNamedType = true

	t.AliasedType = t.GoType
	t.GoType = name
	t.IsAliased = true
	t.isEnumType = true
}

// retypeArrays sets the Go type of each array in levels, a parameter or a header and its nested items, from the type
// of its items, which may have become an enum type: []string becomes []ListPetsParamsTagsItems.
//
// Arrays above no enum type keep their type.
func retypeArrays(levels []*resolvedType) {
	typed := false
	for i := len(levels) - 1; i > 0; i-- {
		typed = typed || levels[i].isEnumType
		if typed && levels[i-1].IsArray {
			levels[i-1].GoType = "[]" + levels[i].GoType
		}
	}
}

// valueEnum returns the enum of values of type t, held by an object with the vendor extensions ext, or nil when
// there are no values or they cannot be constants: see [canHoldConsts]. Each value gets a constant named prefix +
// variant, unless ext names the constants. The slice variable is varPrefix + "Enum", or none when varPrefix is empty.
// The function that returns the values is prefix + "EnumValues".
func (p *enumPlanner) valueEnum(values []any, t *resolvedType, ext spec.Extensions, isCI bool, owner, prefix, varPrefix string) *GenEnum {
	if len(values) == 0 || !canHoldConsts(t) {
		return nil
	}

	enum := p.add(newValueEnum(values, t, isCI), owner, p.location)
	if varPrefix != "" {
		enum.SliceVar = varPrefix + "Enum"
	}
	enum.ValuesFunc = prefix + "EnumValues"
	enum.Consts = p.consts(enumHolder{valueType: t, extensions: ext}, owner, p.location, prefix, values, true)
	enum.SwitchExpr, enum.Cases = switchCases(enum)
	enum.Elements = elements(enum)

	return enum
}

// untypedEnumValidator returns the name of the function that checks the values of goType, an interface type (any)
// declared by a definition with an enum: Validate<Type>. goType may be qualified by its package, as in
// models.Anything, and so is the function: models.ValidateAnything.
func untypedEnumValidator(goType string) string {
	pkg, name, qualified := strings.Cut(goType, ".")
	if !qualified {
		return "Validate" + goType
	}

	return pkg + ".Validate" + name
}
