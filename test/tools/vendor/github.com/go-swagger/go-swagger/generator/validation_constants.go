// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"strconv"
	"strings"

	"github.com/go-swagger/go-swagger/generator/internal/funcmaps"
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

func (s *sharedValidations) applyValidationConstants(name constantNamer, goType string) {
	if name == nil {
		return
	}

	s.MinLengthConst = s.addIntConstant(name("min length"), s.MinLength)
	s.MaxLengthConst = s.addIntConstant(name("max length"), s.MaxLength)
	s.MinItemsConst = s.addIntConstant(name("min items"), s.MinItems)
	s.MaxItemsConst = s.addIntConstant(name("max items"), s.MaxItems)
	s.MinPropertiesConst = s.addIntConstant(name("min properties"), s.MinProperties)
	s.MaxPropertiesConst = s.addIntConstant(name("max properties"), s.MaxProperties)
	s.MinimumConst = s.addFloatConstant(name("minimum"), s.Minimum, goType, true)
	s.MaximumConst = s.addFloatConstant(name("maximum"), s.Maximum, goType, true)
	s.MultipleOfConst = s.addFloatConstant(name("multiple of"), s.MultipleOf, goType, false)
	s.PatternConst = s.addPatternConstant(name("pattern"), s.Pattern)
}

func (s *validationConstantRefs) addIntConstant(name string, value *int64) string {
	if value == nil || name == "" {
		return ""
	}

	return s.addConstant(name, strconv.FormatInt(*value, 10))
}

func (s *validationConstantRefs) addFloatConstant(name string, value *float64, goType string, integerBoundPath bool) string {
	literal := funcmaps.NumericLiteral(value, goType, integerBoundPath)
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

// stripValidationConstants drops generated constant names so a copy of these
// validations prints the original literals. The schema that owns the constants
// is left unchanged.
func (s *sharedValidations) stripValidationConstants() {
	s.validationConstantRefs = validationConstantRefs{}
}

func (g *GenSchema) applyValidationConstants(name constantNamer) {
	g.sharedValidations.applyValidationConstants(name, g.UnderlyingType())
}

func (sg *schemaGenContext) validationConstantName(kind string) string {
	if sg.mangler == nil {
		return ""
	}

	var words []string
	pushIdent := func(ident string) {
		if ident == "" {
			return
		}
		words = append(words, sg.mangler.HumanName(ident))
	}

	includeParent := sg.IsProperty || sg.IsElem || sg.constPlace != ""
	parent := sg.constParent
	if parent == "" {
		parent = sg.Container
	}
	if includeParent {
		pushIdent(parent)
	}

	ident := sg.GenSchema.GoName
	if ident == "" {
		ident = sg.GenSchema.Name
	}
	if ident != "" && (!includeParent || parent != ident) {
		pushIdent(ident)
	}

	switch sg.constPlace {
	case "value":
		words = append(words, "value")
	case "additional items":
		words = append(words, "additional items")
	default:
		if sg.IsElem {
			words = append(words, "item")
		}
	}
	words = append(words, kind)

	return sg.mangler.VarName(strings.Join(words, " "))
}

func (sg *schemaGenContext) assignOwnValidationConstants() {
	if !sg.ValidationConstants || len(sg.GenSchema.ValidationConstants) > 0 {
		return
	}
	sg.GenSchema.applyValidationConstants(sg.validationConstantName)
}

// DeclaredValidationConstants returns the constants this schema's generated
// file must declare: its own bounds, plus bounds inlined from primitive
// properties, array items, additionalProperties and additionalItems.
// Nested named types declare their own constants.
func (g GenSchema) DeclaredValidationConstants() []ValidationConstant {
	seen := make(map[string]struct{})
	var out []ValidationConstant
	addSchema := func(schema *GenSchema) {
		if schema == nil || schema.IsComplexObject || schema.IsTuple || schema.IsAliased {
			return
		}
		addValidationConstants(&out, seen, schema.ValidationConstants)
		if schema.Items != nil && !schema.Items.IsComplexObject && !schema.Items.IsAliased {
			addValidationConstants(&out, seen, schema.Items.ValidationConstants)
		}
		if schema.AdditionalProperties != nil && !schema.AdditionalProperties.IsComplexObject && !schema.AdditionalProperties.IsAliased {
			addValidationConstants(&out, seen, schema.AdditionalProperties.ValidationConstants)
		}
		if schema.AdditionalItems != nil && !schema.AdditionalItems.IsComplexObject && !schema.AdditionalItems.IsAliased {
			addValidationConstants(&out, seen, schema.AdditionalItems.ValidationConstants)
		}
	}

	addValidationConstants(&out, seen, g.ValidationConstants)
	for i := range g.Properties {
		addSchema(&g.Properties[i])
	}
	addSchema(g.Items)
	addSchema(g.AdditionalProperties)
	addSchema(g.AdditionalItems)

	return out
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

func addValidationConstants(out *[]ValidationConstant, seen map[string]struct{}, list []ValidationConstant) {
	for _, constant := range list {
		if constant.Name == "" {
			continue
		}
		if _, ok := seen[constant.Name]; ok {
			continue
		}
		seen[constant.Name] = struct{}{}
		*out = append(*out, constant)
	}
}

// unexportedConstant joins already-humanized words with kind and asks the
// mangler for the unexported identifier. Used by operation parameters.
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
