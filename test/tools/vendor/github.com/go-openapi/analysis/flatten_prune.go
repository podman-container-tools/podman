// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package analysis

import (
	"maps"
	"path"
	"strconv"
	"strings"

	"github.com/go-openapi/analysis/internal/flatten/normalize"
	"github.com/go-openapi/jsonpointer"
	"github.com/go-openapi/spec"
)

const (
	parametersPath = "#/parameters"
	responsesPath  = "#/responses"

	genLocationExtension = "x-go-gen-location"
)

// usage tells how a part of the spec is used.
type usage uint8

const (
	unused usage = iota
	// extended marks a definition used only as the base of another one, in an allOf.
	extended
	// asValue marks a schema that describes some data. This data may be of any subtype of a polymorphic definition.
	asValue
)

// link is a $ref found inside a component.
type link struct {
	target string // key of the component it points into
	usage  usage
	alias  bool // the $ref stands for the whole component, which passes its own usage on to the target
}

// pruner finds the components in use, starting from the operations.
//
// A component is a definition, a shared parameter or a shared response. Its key is a JSON pointer such as
// "#/definitions/Pet", with the name escaped.
type pruner struct {
	analyzed *Spec
	links    map[string][]link   // $refs by component. The ones outside of any component are under the empty key.
	subtypes map[string][]string // definitions that extend a definition, or are an alias for it
	used     map[string]usage

	// skipSubtypes is set for an expanded spec. Expansion leaves a $ref in an allOf only where it cuts a cycle:
	// following these would keep a few subtypes only, depending on the place of the cut.
	skipSubtypes bool
}

func newPruner(opts *FlattenOpts) *pruner {
	analyzed := opts.Spec
	size := len(analyzed.spec.Definitions)
	p := &pruner{
		analyzed: analyzed,
		links:    make(map[string][]link, size),
		subtypes: make(map[string][]string, size),
		used:     make(map[string]usage, size),

		skipSubtypes: opts.Expand,
	}

	for key, ref := range analyzed.references.allRefs {
		p.addLink(key, ref)
	}
	for key, ref := range analyzed.references.unmappedRefs {
		p.addLink(key, ref)
	}

	return p
}

func (p *pruner) addLink(key string, ref spec.Ref) {
	target := componentOf(normalize.UnescapePointer(ref.String()))
	if target == "" {
		return
	}

	source := componentOf(key)
	l := link{target: target, usage: asValue}

	// climb from the members of an allOf to the schema they compose
	place, alone := key, true
	for {
		parent, ok := p.allOfParent(place)
		if !ok {
			break
		}
		alone = alone && isOnlyRef(parent)
		place = path.Dir(path.Dir(place))
	}

	switch isDefinition := strings.HasPrefix(source, definitionsPath) && place == source; {
	case !alone:
		l.usage = extended
	case isDefinition:
		l.alias = true
	}

	p.links[source] = append(p.links[source], l)
	if place == source && strings.HasPrefix(source, definitionsPath) {
		p.subtypes[target] = append(p.subtypes[target], source)
	}
}

// allOfParent returns the schema with an allOf that has the schema at key as a member.
func (p *pruner) allOfParent(key string) (*spec.Schema, bool) {
	allOf, index := path.Split(key)
	if _, err := strconv.Atoi(index); err != nil {
		return nil, false
	}

	parentKey, ok := strings.CutSuffix(allOf, "/allOf/")
	if !ok {
		return nil, false
	}

	parent, ok := p.analyzed.allSchemas[parentKey]
	if !ok || len(parent.Schema.AllOf) == 0 {
		return nil, false
	}

	return parent.Schema, true
}

// markFromOperations marks every component that the operations reach.
func (p *pruner) markFromOperations() {
	p.follow("", asValue)
}

// markFromDefinitions marks every component that the operations or any definition reach.
func (p *pruner) markFromDefinitions() {
	p.markFromOperations()
	for name := range p.analyzed.spec.Definitions {
		p.mark(componentKey(definitionsPath, name), asValue)
	}
}

func (p *pruner) mark(component string, as usage) {
	if p.used[component] >= as {
		return
	}
	p.used[component] = as

	p.follow(component, as)

	if as == asValue && !p.skipSubtypes && p.isPolymorphic(component, make(map[string]struct{})) {
		p.markSubtypes(component, make(map[string]struct{}))
	}
}

func (p *pruner) follow(component string, as usage) {
	for _, l := range p.links[component] {
		if l.alias {
			p.mark(l.target, as)

			continue
		}
		p.mark(l.target, l.usage)
	}
}

// markSubtypes marks the definitions that extend a base.
//
// A definition that is only a $ref, or that full flattening created from an inline schema, is not a subtype by itself:
// markSubtypes looks for the subtypes behind it.
func (p *pruner) markSubtypes(base string, visited map[string]struct{}) {
	if _, ok := visited[base]; ok {
		return
	}
	visited[base] = struct{}{}

	for _, subtype := range p.subtypes[base] {
		schema := p.analyzed.allSchemas[subtype].Schema
		_, isGenerated := schema.Extensions[genLocationExtension]
		if isGenerated || schema.Ref.String() != "" {
			p.markSubtypes(subtype, visited)

			continue
		}
		p.mark(subtype, asValue)
	}
}

// isPolymorphic tells if a definition has a discriminator, or inherits one from the definitions it extends.
func (p *pruner) isPolymorphic(component string, visited map[string]struct{}) bool {
	if _, ok := visited[component]; ok {
		return false
	}
	visited[component] = struct{}{}

	definition, ok := p.analyzed.allSchemas[component]
	if !ok {
		return false
	}

	if hasDiscriminator(definition.Schema) {
		return true
	}

	for _, l := range p.links[component] {
		if (l.alias || l.usage == extended) && p.isPolymorphic(l.target, visited) {
			return true
		}
	}

	return false
}

// hasDiscriminator looks for a discriminator in a schema and in the inline members of its allOf.
func hasDiscriminator(schema *spec.Schema) bool {
	if schema.Discriminator != "" {
		return true
	}

	for i := range schema.AllOf {
		if hasDiscriminator(&schema.AllOf[i]) {
			return true
		}
	}

	return false
}

// isOnlyRef tells if a schema with an allOf adds no property to its single member.
//
// Authors use this form to add a description to a $ref.
func isOnlyRef(schema *spec.Schema) bool {
	return len(schema.AllOf) == 1 &&
		len(schema.Properties) == 0 && len(schema.PatternProperties) == 0 && schema.AdditionalProperties == nil
}

// componentOf returns the key of the component that holds a JSON pointer, or an empty string when there is none.
func componentOf(pointer string) string {
	for _, section := range []string{definitionsPath, parametersPath, responsesPath} {
		if inner, ok := strings.CutPrefix(pointer, section+"/"); ok {
			token, _, _ := strings.Cut(inner, "/")

			return section + "/" + token
		}
	}

	return ""
}

func componentKey(section, name string) string {
	return section + "/" + jsonpointer.Escape(name)
}

// removeUnusedShared removes the shared parameters and responses, which are already expanded.
//
// It keeps the ones that a $ref still points into, such as "#/parameters/body/schema": they are needed to resolve this
// pointer later on.
func removeUnusedShared(opts *FlattenOpts) {
	p := newPruner(opts)
	p.markFromDefinitions()
	p.sweepShared()

	opts.Spec.reload() // re-analyze
}

// removeUnused removes the definitions, shared parameters and shared responses that no operation uses.
func removeUnused(opts *FlattenOpts) {
	p := newPruner(opts)
	p.markFromOperations()
	p.sweepShared()

	maps.DeleteFunc(opts.Swagger().Definitions, func(name string, _ spec.Schema) bool {
		if p.used[componentKey(definitionsPath, name)] != unused {
			return false
		}
		opts.flattenContext.removed = append(opts.flattenContext.removed, name)

		return true
	})

	opts.Spec.reload() // re-analyze
}

func (p *pruner) sweepShared() {
	sp := p.analyzed.spec

	maps.DeleteFunc(sp.Parameters, func(name string, _ spec.Parameter) bool {
		return p.used[componentKey(parametersPath, name)] == unused
	})
	if len(sp.Parameters) == 0 {
		sp.Parameters = nil
	}

	maps.DeleteFunc(sp.Responses, func(name string, _ spec.Response) bool {
		return p.used[componentKey(responsesPath, name)] == unused
	})
	if len(sp.Responses) == 0 {
		sp.Responses = nil
	}
}
