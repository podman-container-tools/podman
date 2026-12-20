// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package tagrules

import (
	"go/types"

	"github.com/go-openapi/codescan/internal/builders/handlers"
	"github.com/go-openapi/codescan/internal/builders/resolvers"
	oaispec "github.com/go-openapi/spec"
)

// Annotated returns true when the declaration of a Go type carries an annotation that chose its
// format (`swagger:strfmt`, `swagger:type`). It locks the format of each level the type reaches.
type Annotated func(t types.Type) bool

// SchemaTarget is the Target for a schema property of Go type goType. After `dive`, it continues on
// items for a list and on additionalProperties for a map.
//
// locked is true when the field's own comment chose the format.
func SchemaTarget(ps *oaispec.Schema, goType types.Type, locked bool, annotated Annotated) Target {
	tgt := Target{
		Valid:        handlers.NewSchemaValidations(ps),
		Format:       ps.Format,
		Ref:          ps.Ref.String() != "",
		FormatLocked: locked || annotated(goType),
		SetFormat:    func(f string) { ps.Format = f },
	}
	if len(ps.Type) > 0 {
		tgt.Type = ps.Type[0]
	}

	_, elem := KindOf(goType)
	tgt.Elem = func() (Target, bool) {
		switch {
		case ps.Items != nil && ps.Items.Schema != nil:
			return SchemaTarget(ps.Items.Schema, elem, false, annotated), true
		case ps.AdditionalProperties != nil && ps.AdditionalProperties.Schema != nil:
			return SchemaTarget(ps.AdditionalProperties.Schema, elem, false, annotated), true
		default:
			return Target{}, false
		}
	}

	return tgt
}

// ParamTarget is the Target for a non-body parameter of Go type goType. After `dive`, it continues
// on items.
func ParamTarget(p *oaispec.Parameter, goType types.Type, locked bool, annotated Annotated) Target {
	_, elem := KindOf(goType)

	return Target{
		Valid:        handlers.NewParamValidations(p),
		Type:         p.Type,
		Format:       p.Format,
		Ref:          p.Ref.String() != "",
		FormatLocked: locked || annotated(goType),
		SetFormat:    func(f string) { p.Format = f },
		Elem:         itemsElem(p.Items, elem, annotated),
	}
}

// HeaderTarget is the Target for a response header of Go type goType. After `dive`, it continues on
// items.
func HeaderTarget(h *oaispec.Header, goType types.Type, locked bool, annotated Annotated) Target {
	_, elem := KindOf(goType)

	return Target{
		Valid:        handlers.NewHeaderValidations(h),
		Type:         h.Type,
		Format:       h.Format,
		FormatLocked: locked || annotated(goType),
		SetFormat:    func(f string) { h.Format = f },
		Elem:         itemsElem(h.Items, elem, annotated),
	}
}

func itemsElem(items *oaispec.Items, goType types.Type, annotated Annotated) func() (Target, bool) {
	return func() (Target, bool) {
		if items == nil {
			return Target{}, false
		}
		_, elem := KindOf(goType)

		return Target{
			Valid:        resolvers.NewItemsValidations(items),
			Type:         items.Type,
			Format:       items.Format,
			Ref:          items.Ref.String() != "",
			FormatLocked: annotated(goType),
			SetFormat:    func(f string) { items.Format = f },
			Elem:         itemsElem(items.Items, elem, annotated),
		}, true
	}
}
