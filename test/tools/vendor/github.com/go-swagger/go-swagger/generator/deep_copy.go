// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"slices"
	"strings"
)

// Kinds of deep copy in a [DeepCopyPlan], for the template serializers/deep-copy.gotmpl.
const (
	deepCopyNone            = ""                 // assignment copies the value
	deepCopyPolymorphic     = "polymorphic"      // a base type: deepCopy<Base>, a type switch over its subtypes
	deepCopyJSON            = "json"             // an untyped value: a JSON round trip with jsonutils.FromDynamicJSON
	deepCopyStruct          = "struct"           // an inline struct: copy its fields
	deepCopyPointerMethod   = "pointer-method"   // a pointer to a model or a strfmt type: its DeepCopy method
	deepCopyPointerValue    = "pointer-value"    // a pointer to a value: a new pointer to a copy
	deepCopyPointerItems    = "pointer-items"    // a pointer to a slice or a map: a new pointer to a deep copy
	deepCopyPointerExternal = "pointer-external" // a pointer to an external type: its DeepCopyInto or DeepCopy, if any
	deepCopySlice           = "slice"            // a slice: a new slice, each element copied
	deepCopyMap             = "map"              // a map: a new map, each value copied
	deepCopyMethod          = "method"           // a model, a named slice or map, strfmt.Binary or Base64: its DeepCopyInto method
	deepCopyExternal        = "external"         // an external type: its DeepCopyInto or DeepCopy, if any

	strfmtPackagePrefix = "strfmt."
	slicePrefix         = "[]"
	mapPrefix           = "map[string]"
)

// DeepCopyPlan tells the template serializers/deep-copy.gotmpl how DeepCopyInto copies a value, once the value has
// been assigned.
type DeepCopyPlan struct {
	Kind string // one of the deepCopy* kinds; "" when the assignment is a deep copy already
	Type string // the Go type of the value
	Base string // the Go type of the value, or of the value it points to

	Elem     *GenSchema // the element of a slice or a map, if known
	ElemType string     // the Go type of the element
	ElemKind string     // the kind of copy of the element
}

// DeepCopyType returns the Go type of a field of this schema, as the template schemaType renders it, or "" for an
// inline struct.
func (g GenSchema) DeepCopyType() string {
	if (len(g.AllOf) > 0 || g.IsAnonymous) && !g.IsMap {
		return ""
	}

	if !g.IsMap && g.IsNullable && !g.IsSuperAlias && !g.IsInterface && !g.HasDiscriminator {
		return "*" + g.GoType
	}

	return g.GoType
}

// DeepCopyPlan returns how DeepCopyInto copies a value of this schema and of the Go type goType.
//
// goType comes from the field or from the container of the value: the schema of an element does not always tell
// whether the element is a pointer. With an empty goType, the plan uses [GenSchema.DeepCopyType].
func (g GenSchema) DeepCopyPlan(goType string) DeepCopyPlan {
	if goType == "" {
		goType = g.DeepCopyType()
	}
	plan := DeepCopyPlan{Type: goType}

	base, isPointer := strings.CutPrefix(goType, "*")
	plan.Base = base
	if g.aliasedGoType != "" && base == g.GoType {
		base = g.aliasedGoType // an alias is copied like its target: it may name an external type
	}
	isStrfmt := strings.HasPrefix(base, strfmtPackagePrefix)
	isExternal := strings.Contains(base, ".") && !isStrfmt
	isModel := !isExternal && !isStrfmt && (g.IsComplexObject || g.IsTuple || g.IsAdditionalProperties)
	isNamedContainer := g.IsArray || g.IsMap || g.isBytes()

	switch {
	case g.IsStream:
		// a stream cannot be copied
	case goType == "":
		plan.Kind = deepCopyStruct
	case isUntyped(base), g.IsInterface && !isExternal && !isContainer(base):
		plan.Kind = deepCopyJSON
	case g.IsInterface:
		// an interface from another package: its value cannot be built here
	case g.HasDiscriminator && !isContainer(base):
		if !isExternal {
			plan.Kind = deepCopyPolymorphic
			if g.aliasedGoType != "" {
				plan.Base = g.aliasedGoType // an alias has no deepCopy function of its own
			}
		}
	case isPointer && isExternal:
		plan.Kind = deepCopyPointerExternal
	case isPointer && (isModel || isStrfmt):
		plan.Kind = deepCopyPointerMethod
	case isPointer && (isContainer(base) || isNamedContainer):
		plan.Kind = deepCopyPointerItems
	case isPointer:
		plan.Kind = deepCopyPointerValue
	case strings.HasPrefix(base, slicePrefix):
		plan.Kind = deepCopySlice
		plan.ElemType = strings.TrimPrefix(base, slicePrefix)
		plan.Elem = g.Items
	case strings.HasPrefix(base, mapPrefix):
		plan.Kind = deepCopyMap
		plan.ElemType = strings.TrimPrefix(base, mapPrefix)
		plan.Elem = g.AdditionalProperties
	case isExternal:
		plan.Kind = deepCopyExternal
	case isModel, isNamedContainer:
		// a model, a named slice or map, strfmt.Binary or strfmt.Base64
		plan.Kind = deepCopyMethod
	}

	if plan.Kind == deepCopySlice || plan.Kind == deepCopyMap {
		switch {
		case plan.Elem != nil:
			plan.ElemKind = plan.Elem.DeepCopyPlan(plan.ElemType).Kind
		case isUntyped(plan.ElemType):
			plan.ElemKind = deepCopyJSON
		}
	}

	return plan
}

// DeepCopyUnderlying returns how the DeepCopyInto method of a named slice or map copies the receiver. The underlying
// type is the AliasedType, as the template typeSchemaType writes it, or else the GoType.
func (g GenSchema) DeepCopyUnderlying() DeepCopyPlan {
	underlying := g.GoType
	if g.AliasedType != "" {
		underlying = g.AliasedType
	}

	if g.isBytes() {
		// strfmt.Binary and strfmt.Base64 are slices of bytes, and a type defined from them has none of their methods
		return DeepCopyPlan{Kind: deepCopySlice, Type: "[]byte", Base: "[]byte", ElemType: "byte"}
	}

	plan := g.DeepCopyPlan(underlying)
	if plan.Kind == deepCopyMethod {
		return DeepCopyPlan{} // the method of the type itself: never call it from itself
	}

	return plan
}

// ElemPlan returns how DeepCopyInto copies an element of the slice or the map.
func (p DeepCopyPlan) ElemPlan() DeepCopyPlan {
	if p.Elem == nil {
		return DeepCopyPlan{Kind: p.ElemKind, Type: p.ElemType, Base: p.ElemType}
	}

	return p.Elem.DeepCopyPlan(p.ElemType)
}

// DeepCopyAdditionalProperties returns how DeepCopyInto copies the map of the additional properties of a struct.
func (g GenSchema) DeepCopyAdditionalProperties() DeepCopyPlan {
	return deepCopyContainer(mapPrefix, g.AdditionalProperties)
}

// DeepCopyAdditionalItems returns how DeepCopyInto copies the slice of the additional items of a tuple.
func (g GenSchema) DeepCopyAdditionalItems() DeepCopyPlan {
	return deepCopyContainer(slicePrefix, g.AdditionalItems)
}

// DiscriminatedTypes returns the Go types of the subtypes of a base type, sorted and without duplicates: the cases of
// the type switch in deepCopy<Base>.
func (g GenSchema) DiscriminatedTypes() []string {
	types := make([]string, 0, len(g.Discriminates))
	for _, goType := range g.Discriminates {
		types = append(types, goType)
	}
	slices.Sort(types)

	return slices.Compact(types)
}

// deepCopyContainer returns the plan for a map or a slice of elem, written prefix + the Go type of elem.
func deepCopyContainer(prefix string, elem *GenSchema) DeepCopyPlan {
	if elem == nil {
		return DeepCopyPlan{}
	}

	elemType := elem.DeepCopyType()
	if elemType == "" {
		return DeepCopyPlan{} // an inline struct: its Go type cannot be written here, so the copy is shallow
	}

	var container GenSchema
	container.GoType = prefix + elemType
	if prefix == mapPrefix {
		container.AdditionalProperties = elem
	} else {
		container.Items = elem
	}

	return container.DeepCopyPlan(container.GoType)
}

// isBytes tells whether the Go type is strfmt.Binary, strfmt.Base64, or a type defined from them.
//
// The format alone does not tell: "format": "byte" on an integer is an int64, and the configuration may map a format to
// a type from another package.
func (rt resolvedType) isBytes() bool {
	return (rt.IsBinary || rt.IsBase64) && rt.IsStrfmt()
}

// isContainer tells whether goType is written as a slice or a map, without a name.
func isContainer(goType string) bool {
	return strings.HasPrefix(goType, slicePrefix) || strings.HasPrefix(goType, mapPrefix)
}

func isUntyped(goType string) bool {
	return goType == "any" || goType == "interface{}"
}
