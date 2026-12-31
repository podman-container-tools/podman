// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"fmt"
	"maps"

	"github.com/go-openapi/spec"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/naming"
)

// hoistedEnum marks a definition hoisted from an inline enum. Its value is the prefix of the constants of the enum,
// which tells the enum it was hoisted from: a definition built again keeps its name, another one is a clash.
const hoistedEnum = "x-go-enum-hoisted"

// fieldExtensions lists the extensions of an inline enum that describe the field, not the type: they stay on the
// schema that refers to the hoisted type. x-go-name on the definition would name the type.
var fieldExtensions = []string{
	extensions.GoName, extensions.OmitEmpty, extensions.Order, extensions.GoCustomTag, extensions.GoJSONString,
	extensions.GoEnumType,
}

// enumTypeName returns the name of the defined type that the inline enum schema gets, and true, when the spec or the
// options ask for one: see [requestedEnumType]. tpe is the resolved type of schema, and owner names it in diagnostics.
//
// A schema with x-go-type keeps its type: x-go-enum-type is then reported and skipped. A name taken by another
// definition is a [CodeNameConflict]: the enum keeps its bare type, or an error wrapping [ErrNameConflict] is
// returned with [GenOpts.StopOnNameConflict].
func (sg *schemaGenContext) enumTypeName(schema *spec.Schema, tpe *resolvedType, owner, inferred string) (string, bool, error) {
	if len(schema.Enum) == 0 || schema.Ref.String() != "" {
		return "", false, nil
	}

	if _, isExternal := schema.Extensions[extensions.GoType]; isExternal {
		if raw, explicit := schema.Extensions[extensions.GoEnumType]; explicit && raw != false {
			sg.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, "",
				"%s of %s is skipped: %s sets the type", extensions.GoEnumType, owner, extensions.GoType)
		}

		return "", false, nil
	}

	name, ok := requestedEnumType(sg.diagnostics, sg.mangler, sg.WantsEnumTypes, schema.Extensions, tpe, owner, inferred)
	if !ok {
		return "", false, nil
	}

	if taken, ok := sg.TypeResolver.Doc.Spec().Definitions[name]; ok && taken.Extensions[hoistedEnum] != inferred {
		message := fmt.Sprintf("the enum type %s of %s has the name of another definition: the enum keeps the type %s",
			name, owner, tpe.GoType)
		if sg.stopOnNameConflict {
			return "", false, fmt.Errorf("%s: %w", message, ErrNameConflict)
		}
		sg.diagnostics.reportf(SeverityWarning, CodeNameConflict, "", "%s", message)

		return "", false, nil
	}

	return name, true, nil
}

// requestedEnumType returns the name of the defined type that an enum of values of type tpe gets, with ok set, when
// the extensions ext of its holder or the option wants ask for one.
//
// x-go-enum-type asks for a type: a type name, or true for the name inferred, the prefix of the constants of the
// enum. false keeps the bare type. Without the extension, wants ([GenOpts.WantsEnumTypes]) asks for a type with the
// inferred name. An enum that cannot hold constants (see [canHoldConsts]) keeps its type: an explicit extension is
// then reported and skipped.
func requestedEnumType(d *diagnostics, mangler naming.Mangler, wants bool, ext spec.Extensions, tpe *resolvedType, owner, inferred string) (string, bool) {
	want, name := wants, inferred
	raw, explicit := ext[extensions.GoEnumType]
	if explicit {
		switch value := raw.(type) {
		case bool:
			want = value
		case string:
			if value == "" {
				d.reportf(SeverityWarning, CodeInvalidExtension, "",
					"%s of %s is empty: the name is inferred", extensions.GoEnumType, owner)
			} else {
				name = mangler.ExportedName(value)
			}
			want = true
		default:
			d.reportf(SeverityWarning, CodeInvalidExtension, "",
				"%s of %s is neither a type name nor a boolean: skipped", extensions.GoEnumType, owner)
			explicit = false
		}
	}

	if !want {
		return "", false
	}

	if !canHoldConsts(tpe) {
		if explicit {
			d.reportf(SeverityWarning, CodeInvalidExtension, "",
				"%s of %s is skipped: the values of a %s enum cannot be constants", extensions.GoEnumType, owner, tpe.GoType)
		}

		return "", false
	}

	return name, true
}

// makeNewEnumType hoists the inline enum schema into the definition name, like a schema behind a $ref, builds it,
// and returns the schema of the field that refers to it. Its constants keep the prefix of an inline enum,
// constPrefix, when name is not that prefix.
//
// The field keeps the description of the enum, and the extensions that describe the field: see [fieldExtensions].
func (sg *schemaGenContext) makeNewEnumType(name, constPrefix string, schema spec.Schema) (*spec.Schema, error) {
	field := spec.RefProperty("#/definitions/" + name)
	field.Description = schema.Description

	schema.Extensions = maps.Clone(schema.Extensions)
	for _, key := range fieldExtensions {
		if value, ok := schema.Extensions[key]; ok {
			field.AddExtension(key, value)
			delete(schema.Extensions, key)
		}
	}
	schema.AddExtension(hoistedEnum, constPrefix)

	pg := sg.makeNewType(name, schema)
	if err := pg.makeGenSchema(); err != nil {
		return nil, err
	}

	if name != constPrefix {
		pg.GenSchema.enumConstPrefix = constPrefix
	}
	sg.ExtraSchemas[pg.Name] = pg.GenSchema
	sg.MergeResult(pg, false)

	return field, nil
}
