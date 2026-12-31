// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"strconv"
	"strings"

	"github.com/go-swagger/go-swagger/generator/internal/naming"
)

// ValidationConstant is one unexported constant generated for a validation parameter.
type ValidationConstant struct {
	Name  string // Name is the unexported Go identifier.
	Value string // Value is the Go literal templates would otherwise inline.
}

// constantNamer builds the unexported identifier for one validation kind
// ("min length", "pattern", ...). An empty result skips that constant.
type constantNamer func(kind string) string

func (s *sharedValidations) applyValidationConstants(name constantNamer, goType string, resolved resolvedType) {
	if name == nil {
		return
	}

	s.MinLengthConst = s.addIntConstant(name("min length"), s.MinLength)
	s.MaxLengthConst = s.addIntConstant(name("max length"), s.MaxLength)
	s.MinItemsConst = s.addIntConstant(name("min items"), s.MinItems)
	s.MaxItemsConst = s.addIntConstant(name("max items"), s.MaxItems)
	s.MinPropertiesConst = s.addIntConstant(name("min properties"), s.MinProperties)
	s.MaxPropertiesConst = s.addIntConstant(name("max properties"), s.MaxProperties)
	s.MinimumConst = s.addLiteralConstant(name("minimum"), resolved.minimumLiteral(s.Minimum, s.ExclusiveMinimum, goType))
	s.MaximumConst = s.addLiteralConstant(name("maximum"), resolved.maximumLiteral(s.Maximum, s.ExclusiveMaximum, goType))
	s.MultipleOfConst = s.addLiteralConstant(name("multiple of"), resolved.multipleOfLiteral(s.MultipleOf, goType))
	s.PatternConst = s.addPatternConstant(name("pattern"), s.Pattern)
}

func (s *validationConstantRefs) addIntConstant(name string, value *int64) string {
	if value == nil || name == "" {
		return ""
	}

	return s.addConstant(name, strconv.FormatInt(*value, 10))
}

func (s *validationConstantRefs) addLiteralConstant(name, literal string) string {
	if literal == "" || name == "" {
		return ""
	}

	return s.addConstant(name, literal)
}

func (s *validationConstantRefs) addPatternConstant(name, pattern string) string {
	if pattern == "" || name == "" {
		return ""
	}

	return s.addConstant(name, patternLiteral(pattern))
}

func (s *validationConstantRefs) addConstant(name, value string) string {
	s.ValidationConstants = append(s.ValidationConstants, ValidationConstant{Name: name, Value: value})

	return name
}

func patternLiteral(pattern string) string {
	if strings.Contains(pattern, "`") {
		return strconv.Quote(pattern)
	}

	return "`" + pattern + "`"
}

// planValidationConstants names the constants of every bound checked by the rendered type top, and lists them in
// top.validationConstants.
//
// The name of a constant is the path of its schema in the type, then the kind of bound, such as petTagsItemMinLength.
// It must run once the data model of the type is built, as [planEnums].
func planValidationConstants(mangler naming.Mangler, top *GenSchema) {
	p := &constantPlanner{mangler: mangler, used: make(map[string]bool)}
	p.plan(top, mangler.HumanName(exportedOrName(top)))
	top.validationConstants = p.constants
}

type constantPlanner struct {
	mangler   naming.Mangler
	used      map[string]bool // prefixes of the constants declared so far
	constants []ValidationConstant
}

// plan names the constants of a schema and of everything inlined in it.
func (p *constantPlanner) plan(schema *GenSchema, prefix string) {
	p.bind(schema, prefix)
	p.planProperties(schema, prefix)

	for i := range schema.AllOf {
		member := &schema.AllOf[i]
		if rendersOwnValidator(member) {
			continue
		}
		p.bind(member, prefix+" "+p.mangler.HumanName(member.GoName))
		p.planProperties(member, prefix) // they are properties of the composed type
	}

	p.planChild(schema.Items, prefix+" item")
	p.planChild(schema.AdditionalProperties, prefix+" value")
	p.planChild(schema.AdditionalItems, prefix+" additional items")
}

func (p *constantPlanner) planProperties(schema *GenSchema, prefix string) {
	for i := range schema.Properties {
		prop := &schema.Properties[i]
		p.planChild(prop, prefix+" "+p.mangler.HumanName(prop.GoName))
	}
}

func (p *constantPlanner) planChild(schema *GenSchema, prefix string) {
	if schema != nil && !rendersOwnValidator(schema) {
		p.plan(schema, prefix)
	}
}

// rendersOwnValidator returns true if a nested schema is a type with a Validate method, which declares its own constants.
func rendersOwnValidator(schema *GenSchema) bool {
	return schema.IsAliased || (schema.IsComplexObject || schema.IsTuple) && !schema.IsAnonymous
}

// bind names the constants of one schema. It adds a number to a prefix already used in the type: the items of a property
// "tag" and a property "tagItem" have the same one.
func (p *constantPlanner) bind(schema *GenSchema, prefix string) {
	unique := prefix
	for i := 2; p.used[unexportedConstant(p.mangler, unique, "")]; i++ {
		unique = prefix + " " + strconv.Itoa(i)
	}

	schema.validationConstantRefs = validationConstantRefs{}
	schema.applyValidationConstants(func(kind string) string {
		return unexportedConstant(p.mangler, unique, kind)
	}, schema.UnderlyingType(), schema.resolvedType)

	if len(schema.ValidationConstants) > 0 {
		p.used[unexportedConstant(p.mangler, unique, "")] = true
		p.constants = append(p.constants, schema.ValidationConstants...)
	}
}

// DeclaredValidationConstants returns the constants to declare with a rendered type: see [planValidationConstants].
func (g GenSchema) DeclaredValidationConstants() []ValidationConstant {
	return g.validationConstants
}

// DeclaredValidationConstants returns this parameter's constants and those of
// its nested array items. They are declared beside the parameters struct.
func (g GenParameter) DeclaredValidationConstants() []ValidationConstant {
	out := append([]ValidationConstant{}, g.ValidationConstants...)
	for child := g.Child; child != nil; child = child.Child {
		out = append(out, child.ValidationConstants...)
	}

	return out
}

// unexportedConstant joins already-humanized words with kind and asks the
// mangler for the unexported identifier.
func unexportedConstant(mangler naming.Mangler, prefix, kind string) string {
	if mangler == nil {
		return ""
	}
	phrase := strings.TrimSpace(prefix + " " + kind)
	if phrase == "" {
		return ""
	}

	return mangler.VarName(phrase)
}
