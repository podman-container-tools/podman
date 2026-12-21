// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package analysis

import (
	"fmt"
	"strings"

	"github.com/go-openapi/jsonpointer"
)

// Severity of a [Diagnostic], lowest first: hint < info < warning < error.
type Severity int

const (
	// SeverityHint marks a harmless decision that a spec author may not expect, such as a renamed definition.
	SeverityHint Severity = iota
	// SeverityInfo marks a fact about the result.
	SeverityInfo
	// SeverityWarning marks a result that a spec author probably does not want.
	SeverityWarning
	// SeverityError marks a part of the spec that could not be handled. No function of this package uses it yet.
	SeverityError
)

// String returns the name of the severity: hint, info, warning or error.
func (s Severity) String() string {
	switch s {
	case SeverityHint:
		return "hint"
	case SeverityInfo:
		return "info"
	case SeverityWarning:
		return "warning"
	case SeverityError:
		return "error"
	default:
		return fmt.Sprintf("severity(%d)", int(s))
	}
}

// Code identifies the kind of a [Diagnostic].
type Code string

// Codes of the diagnostics of [Flatten].
const (
	// CodeFlattenGeneratedName marks a definition left with a generated "OAIGen" name, because the other names are taken.
	//
	// This is a warning, or a hint when the schema has an x-go-name extension: go-swagger uses this name instead.
	CodeFlattenGeneratedName Code = "flatten.generated-name"
	// CodeFlattenNameConflict marks a schema that lost its name to another definition, at the hint level: [Flatten] inlined
	// this schema, or named it after the place that uses it.
	CodeFlattenNameConflict Code = "flatten.name-conflict"
	// CodeFlattenRefNotSchema marks a $ref to something else than a schema, such as a response, used as a schema.
	CodeFlattenRefNotSchema Code = "flatten.ref-not-schema"
	// CodeFlattenUnusedRemoved marks a definition removed by the RemoveUnused option (warning).
	CodeFlattenUnusedRemoved Code = "flatten.unused-removed"
)

// Codes of the diagnostics of [MixinWithOptions].
const (
	// CodeMixinConflict marks a value of a mixin dropped in favor of a different one, from the primary spec or from a
	// previous mixin.
	//
	// This is a warning, or a hint in the info section, e.g. for the title and the version.
	CodeMixinConflict Code = "mixin.conflict"
	// CodeMixinDuplicate marks a value of a mixin dropped because the merged spec already has the same one (hint).
	CodeMixinDuplicate Code = "mixin.duplicate"
	// CodeMixinOperationRenamed marks an operation renamed because another one has the same operationId (warning).
	CodeMixinOperationRenamed Code = "mixin.operation-renamed"
)

// Diagnostic is an observation about a valid spec, or about the changes made to it.
//
// Errors are returned, not reported as diagnostics.
type Diagnostic struct {
	Severity Severity
	Code     Code
	Message  string

	// Location is a JSON pointer such as "/definitions/Pet/properties/name", or empty when there is no such place.
	//
	// For [Flatten], it points into the flattened spec, save for [CodeFlattenUnusedRemoved]: the definition is gone.
	//
	// For [MixinWithOptions], it points into the merged spec: to the value kept, or to the renamed operation.
	Location string
}

// String formats the diagnostic as "location: severity: message [code]".
func (d Diagnostic) String() string {
	location := d.Location
	if location == "" {
		location = "-"
	}

	return fmt.Sprintf("%s: %s: %s [%s]", location, d.Severity, d.Message, d.Code)
}

// pointerTo returns the JSON pointer made of tokens, such as /paths/~1pets/get for "paths", "/pets", "get".
func pointerTo(tokens ...string) string {
	var b strings.Builder
	for _, token := range tokens {
		b.WriteByte('/')
		b.WriteString(jsonpointer.Escape(token))
	}

	return b.String()
}
