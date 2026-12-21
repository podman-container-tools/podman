// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package analysis

import (
	"fmt"
	"log"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-openapi/analysis/internal/flatten/normalize"
	"github.com/go-openapi/jsonpointer"
	"github.com/go-openapi/spec"
)

// nameConflict records a schema that could not get the name it should have.
type nameConflict struct {
	wanted    string // empty when no name could be built
	taken     string // name of the definition that conflicts with wanted
	generated string // OAIGen name
	origin    string // remote $ref to the schema, or empty for an inline schema
	location  string // JSON pointer to the schema, updated whenever it moves
}

// String describes the conflict, e.g. `"pet" (other.yaml#/definitions/pet) conflicts with "Pet"`.
func (c nameConflict) String() string {
	if c.wanted == "" {
		return "no name could be built for this schema"
	}

	name := fmt.Sprintf("%q", c.wanted)
	if c.origin != "" {
		name += fmt.Sprintf(" (%s)", c.origin)
	}

	if c.wanted == c.taken {
		return name + " is already taken"
	}

	return fmt.Sprintf("%s conflicts with %q", name, c.taken)
}

// addConflict records that the definition wanted gets a generated name.
//
// Call it before adding the new definition.
func (c *context) addConflict(definitions spec.Definitions, wanted, generated, origin string) {
	if c == nil {
		return
	}

	conflict := &nameConflict{
		wanted:    wanted,
		generated: generated,
		origin:    origin,
		location:  path.Join(definitionsPath, generated),
	}

	// several names may conflict: pick the same one at every run
	for name := range definitions {
		if strings.EqualFold(name, wanted) && (conflict.taken == "" || name < conflict.taken) {
			conflict.taken = name
		}
	}

	c.conflicts = append(c.conflicts, conflict)
}

// moveConflicts updates the location of the conflicts when a schema moves to another place of the spec.
func (c *context) moveConflicts(from, to string) {
	if c == nil {
		return
	}

	from, to = normalize.UnescapePointer(from), normalize.UnescapePointer(to)
	for _, conflict := range c.conflicts {
		if inner, found := strings.CutPrefix(conflict.location, from); found && (inner == "" || inner[0] == '/') {
			conflict.location = to + inner
		}
	}
}

// shortRef returns the part of a normalized remote $ref that is relative to the folder of the root document.
//
// It always uses "/", also on Windows.
func (f *FlattenOpts) shortRef(ref string) string {
	return strings.TrimPrefix(filepath.ToSlash(ref), filepath.ToSlash(filepath.Dir(f.BasePath))+"/")
}

// report sends diagnostics to OnDiagnostic, or logs them when there is no such callback and Verbose is enabled.
func (f *FlattenOpts) report() {
	if f.OnDiagnostic == nil {
		if f.Verbose {
			f.croak()
		}

		return
	}

	for _, diagnostic := range f.conflictDiagnostics() {
		f.OnDiagnostic(diagnostic)
	}

	for _, message := range f.flattenContext.uniqueWarnings() {
		f.OnDiagnostic(Diagnostic{Severity: SeverityWarning, Code: CodeFlattenRefNotSchema, Message: message})
	}

	for _, name := range f.flattenContext.sortedRemoved() {
		f.OnDiagnostic(Diagnostic{
			Severity: SeverityWarning,
			Code:     CodeFlattenUnusedRemoved,
			Message:  fmt.Sprintf("removed unused definition %q", name),
			Location: pointerTo("definitions", name),
		})
	}
}

// croak logs notifications and warnings about valid, but possibly unwanted constructs resulting
// from flattening a spec.
func (f *FlattenOpts) croak() {
	for _, name := range f.flattenContext.sortedRemoved() {
		log.Printf("info: removing unused definition: %s", name)
	}

	// warns about duplicate handling
	for _, diagnostic := range f.conflictDiagnostics() {
		if diagnostic.Code == CodeFlattenGeneratedName {
			log.Printf("warning: duplicate flattened definition name resolved as %s", path.Base(diagnostic.Location))
		}
	}

	// warns about possible type mismatches
	for _, message := range f.flattenContext.uniqueWarnings() {
		log.Printf("warning: %s", message)
	}
}

// conflictDiagnostics returns one diagnostic for each schema that lost its name, sorted by location.
//
// A schema may go through several conflicts: the message lists them all.
// Schemas removed since then are skipped, and so are the ones that got their name back.
func (f *FlattenOpts) conflictDiagnostics() []Diagnostic {
	byLocation := make(map[string][]*nameConflict, len(f.flattenContext.conflicts))
	for _, conflict := range f.flattenContext.conflicts {
		byLocation[conflict.location] = append(byLocation[conflict.location], conflict)
	}

	diagnostics := make([]Diagnostic, 0, len(byLocation))
	for _, location := range slices.Sorted(maps.Keys(byLocation)) {
		conflicts := byLocation[location]
		diagnostic := Diagnostic{
			Severity: SeverityHint,
			Code:     CodeFlattenNameConflict,
			Location: strings.TrimPrefix(location, "#"),
		}

		causes := make([]string, 0, len(conflicts))
		for _, conflict := range conflicts {
			if cause := conflict.String(); !slices.Contains(causes, cause) {
				causes = append(causes, cause)
			}
		}
		cause := strings.Join(causes, ", then ")

		name, schema, isDefinition := f.definitionAt(location)
		switch {
		case isDefinition && schema == nil:
			continue // removed
		case isDefinition && path.Dir(location) == definitionsPath &&
			!slices.ContainsFunc(conflicts, func(c *nameConflict) bool { return c.wanted != name }):
			continue // kept its name: this definition was only a $ref to the remote schema
		case !isDefinition || path.Dir(location) != definitionsPath:
			diagnostic.Message = "schema inlined: " + cause
		case !slices.ContainsFunc(conflicts, func(c *nameConflict) bool { return c.generated == name }):
			diagnostic.Message = fmt.Sprintf("schema renamed to %q: %s", name, cause)
		default:
			diagnostic.Code = CodeFlattenGeneratedName
			diagnostic.Message = fmt.Sprintf("definition has the generated name %q: %s", name, cause)
			if goName, ok := schema.Extensions.GetString("x-go-name"); ok && goName != "" {
				break
			}
			diagnostic.Severity = SeverityWarning
			diagnostic.Message += "; add x-go-name to this schema to choose the name of its Go type"
		}

		diagnostics = append(diagnostics, diagnostic)
	}

	return diagnostics
}

// definitionAt returns the definition that holds location, and false when location is not under definitions.
//
// The schema is nil when the spec has no such definition.
func (f *FlattenOpts) definitionAt(location string) (string, *spec.Schema, bool) {
	inner, found := strings.CutPrefix(location, definitionsPath+"/")
	if !found {
		return "", nil, false
	}

	token, _, _ := strings.Cut(inner, "/")
	name := jsonpointer.Unescape(token)
	schema, ok := f.Swagger().Definitions[name]
	if !ok {
		return name, nil, true
	}

	return name, &schema, true
}

// uniqueWarnings returns the sorted warnings, without repeats.
func (c *context) uniqueWarnings() []string {
	return slices.Compact(slices.Sorted(slices.Values(c.warnings)))
}

// sortedRemoved returns the sorted names of the unused definitions removed.
func (c *context) sortedRemoved() []string {
	return slices.Sorted(slices.Values(c.removed))
}
