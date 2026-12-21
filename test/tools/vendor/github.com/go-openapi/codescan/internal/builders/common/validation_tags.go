// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package common

import (
	"go/ast"
	"go/types"
	"reflect"
	"strconv"

	"github.com/go-openapi/codescan/internal/builders/tagrules"
	"github.com/go-openapi/codescan/internal/parsers/grammar"
	"github.com/go-openapi/codescan/internal/parsers/validatetag"
)

// TagSpec is a parsed validation tag and the key it was read under (`binding`, `validate`).
type TagSpec struct {
	validatetag.Spec

	Key string
}

// ValidationTags parses the struct tags of afld named in Options.ValidationTags, one TagSpec per key
// present on the field, in the order the keys are listed.
//
// A malformed tag records a scan.invalid-validation-tag Warning and is skipped. Returns nil when the
// option is off or the field has no tag.
func (s *Builder) ValidationTags(afld *ast.Field) []TagSpec {
	keys := s.Ctx.ValidationTags()
	if len(keys) == 0 || afld == nil || afld.Tag == nil {
		return nil
	}

	raw, err := strconv.Unquote(afld.Tag.Value)
	if err != nil {
		return nil // ParseFieldTag reports an unreadable tag
	}
	tags := reflect.StructTag(raw)

	var specs []TagSpec
	for _, key := range keys {
		value, ok := tags.Lookup(key)
		if !ok {
			continue
		}

		spec, err := validatetag.Parse(value)
		if err != nil {
			s.RecordDiagnostic(grammar.Warnf(s.Ctx.PosOf(afld.Pos()), grammar.CodeInvalidValidationTag,
				"%s:%q is skipped: %v", key, value, err))

			continue
		}
		specs = append(specs, TagSpec{Key: key, Spec: spec})
	}

	return specs
}

// RequiredByTags returns true when one of specs carries a `required` rule on the value itself: not
// after `dive`, not inside a `|` disjunction.
func RequiredByTags(specs []TagSpec) bool {
	for _, spec := range specs {
		if spec.Has("required") {
			return true
		}
	}

	return false
}

// ApplyValidationTags writes the validations specs map to onto tgt, for a field of Go type goType at
// afld, in the order the keys are listed: a later key overwrites an earlier one.
//
// Call it before the field's comment block is applied, so an annotation overwrites a tag.
func (s *Builder) ApplyValidationTags(specs []TagSpec, afld *ast.Field, goType types.Type, tgt tagrules.Target) {
	for _, spec := range specs {
		tagrules.Apply(spec.Spec, spec.Key, goType, tgt, s.Ctx.PosOf(afld.Pos()), s.RecordDiagnostic)
	}
}

// FormatAnnotated returns true when the declaration of t (after peeling pointers) carries
// `swagger:strfmt` or `swagger:type`: the author chose the format, and a validation tag does not
// replace it.
func (s *Builder) FormatAnnotated(t types.Type) bool {
	for {
		ptr, ok := t.(*types.Pointer)
		if !ok {
			break
		}
		t = ptr.Elem()
	}

	switch t.(type) {
	case *types.Named, *types.Alias:
	default:
		return false
	}

	decl, ok := s.Ctx.DeclForType(t)
	if !ok {
		return false
	}
	if _, ok := s.FindAnnotationArg(decl.Comments(), grammar.AnnStrfmt); ok {
		return true
	}
	_, ok = s.FindAnnotationArg(decl.Comments(), grammar.AnnType)

	return ok
}
