// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package validate

import (
	"slices"
	"strings"

	"github.com/go-openapi/jsonpointer"
	"github.com/go-openapi/spec"
)

// maxAncestryDepth caps the number of $refs on a path of the allOf ancestry of a definition.
//
// Without a cap, the cost of walking a chain of n definitions grows with n*n.
const maxAncestryDepth = maxCompositionDepth

// maxAncestryPathDisplay caps the number of $refs printed for a path in an error message.
const maxAncestryPathDisplay = 8

// refResolver resolves a $ref to a schema. Callers must not alter the schema.
type refResolver func(*spec.Ref) (*spec.Schema, error)

// cachedRefResolver returns a resolver that resolves each distinct $ref once.
//
// Definitions share their ancestors: without a cache, a chain of n definitions resolves n*n/2 $refs.
func (s *SpecValidator) cachedRefResolver() refResolver {
	type resolution struct {
		schema *spec.Schema
		err    error
	}
	cache := make(map[string]resolution)

	return func(ref *spec.Ref) (*spec.Schema, error) {
		key := ref.String()
		r, found := cache[key]
		if !found {
			r.schema, r.err = s.resolveRef(ref)
			cache[key] = r
		}

		return r.schema, r.err
	}
}

// ancestor is a schema reached through a $ref in the allOf ancestry of a definition.
type ancestor struct {
	ref    string
	parent *ancestor // the first path that led here, nil for the definition itself
	depth  int       // number of $refs on the path, 0 for the definition itself
	onPath bool      // true while the walk is below this ancestor
}

// path returns the $refs that lead from the definition to this ancestor, without the definition itself.
//
// The middle of a path longer than maxAncestryPathDisplay is elided.
func (a *ancestor) path() string {
	var refs []string
	for n := a; n.parent != nil; n = n.parent {
		refs = append(refs, n.ref)
	}
	slices.Reverse(refs)

	if len(refs) > maxAncestryPathDisplay {
		const half = maxAncestryPathDisplay / 2
		refs = slices.Concat(refs[:half], []string{"..."}, refs[len(refs)-half:])
	}

	return strings.Join(refs, " -> ")
}

// diamondAncestor is an ancestor that a definition reaches through two different allOf paths.
type diamondAncestor struct {
	Ancestor string
	Paths    [2]string
}

// ancestryWalk walks the allOf ancestry of a single definition, depth first.
//
// An ancestor found again on the current path closes a cycle.
// An ancestor found again on another path forms a diamond.
//
// The walk enters each ancestor once, so it terminates on any document.
// It stops at the first cycle, or at the first path longer than maxAncestryDepth.
// It keeps the first diamond only: the number of diamonds may grow with the square
// of the size of the document.
type ancestryWalk struct {
	resolve    refResolver
	definition string
	ancestors  map[string]*ancestor
	cycle      string // empty when there is no cycle
	tooDeep    bool   // a path is longer than maxAncestryDepth
	diamond    *diamondAncestor
	res        *Result
}

// walkAncestry walks the allOf ancestry of the definition with the given name.
//
// Any $ref that does not resolve is added as an error to the result of the walk.
func walkAncestry(name string, sch *spec.Schema, resolve refResolver) *ancestryWalk {
	self := &ancestor{ref: "#/" + swaggerDefinitions + "/" + jsonpointer.Escape(name), onPath: true}
	w := &ancestryWalk{
		resolve:    resolve,
		definition: name,
		ancestors:  map[string]*ancestor{self.ref: self},
		res:        validatorPools.results.Borrow(),
	}
	w.walk(sch, self)

	return w
}

func (w *ancestryWalk) walk(sch *spec.Schema, parent *ancestor) {
	if w.cycle != "" || w.tooDeep {
		return
	}

	if sch.Ref.String() == "" {
		for i := range sch.AllOf {
			w.walk(&sch.AllOf[i], parent)
		}

		return
	}

	current := &ancestor{ref: ancestorKey(&sch.Ref), parent: parent, depth: parent.depth + 1}
	if first, seen := w.ancestors[current.ref]; seen {
		switch {
		case first.onPath:
			w.cycle = current.ref
		case w.diamond == nil:
			w.diamond = &diamondAncestor{Ancestor: current.ref, Paths: [2]string{first.path(), current.path()}}
		}

		return
	}

	if current.depth > maxAncestryDepth {
		w.tooDeep = true

		return
	}

	resolved, err := w.resolve(&sch.Ref)
	if err != nil {
		from := w.definition
		if parent.parent != nil {
			from = parent.ref
		}
		errorHelp.addPointerError(w.res, err, sch.Ref.String(), from)

		return
	}

	w.ancestors[current.ref] = current
	current.onPath = true
	w.walk(resolved, current)
	current.onPath = false
}

// fault returns the error to report on the ancestry of the definition, or nil.
//
// A cycle or a path that is too deep stops the walk, so either one hides any diamond.
func (w *ancestryWalk) fault() error {
	switch {
	case w.cycle != "":
		return circularAncestryDefinitionMsg(w.definition, []string{w.cycle})
	case w.tooDeep:
		return tooDeepAncestryDefinitionMsg(w.definition, maxAncestryDepth)
	case w.diamond != nil:
		return diamondAncestryDefinitionMsg(w.definition, *w.diamond)
	default:
		return nil
	}
}

// ancestorKey returns the same key for all spellings of a local $ref, percent-encoded or not.
func ancestorKey(ref *spec.Ref) string {
	if ref.HasFragmentOnly {
		return "#" + ref.GetPointer().String()
	}

	return ref.String()
}
