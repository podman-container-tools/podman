// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"fmt"
	"strings"

	"github.com/go-swagger/go-swagger/generator/internal/naming"
)

// packageNames indexes the package-level names of one target package: the types and the enum declarations that the
// data model holds. Names that only templates build, such as New{{ .GoName }}, are not indexed.
//
// The index detects two declarations with the same name. It never renames: the spec author picks other names with
// x-go-name or x-go-enum-varnames.
type packageNames struct {
	pkg     string
	byName  map[string]packageName
	clashed map[string]bool // clashed holds the type names already reported: their members are not reported again
	report  func(location, message string) error
}

const (
	kindEnumConst      = "enum constant"
	kindEnumType       = "enum type"
	kindParametersType = "parameters type"
	kindResponseType   = "response type"
)

// packageName is a declaration in the index.
type packageName struct {
	kind     string // kind is the kind of declaration, e.g. "type" or "enum constant"
	owner    string // owner names the schema that declares it
	location string // location is the JSON pointer of the schema, or empty
	typeName string // typeName is the Go name of the type that declares it
}

func (n packageName) String() string {
	return fmt.Sprintf("%s of %s", n.kind, n.owner)
}

// checkModelNames indexes the package-level names of models, in pkg. It reports each name that two declarations
// share as a [CodeNameConflict] warning, or returns an error wrapping [ErrNameConflict] with stop.
//
// models must be in a stable order, so the diagnostics are.
func checkModelNames(stop bool, d *diagnostics, pkg string, models []*GenDefinition) error {
	index := newPackageNames(stop, d, pkg)

	for _, model := range models {
		if model.External {
			continue
		}

		if err := index.addSchema(&model.GenSchema, pointerTo("definitions", model.Name)); err != nil {
			return err
		}

		for i := range model.ExtraSchemas {
			if err := index.addSchema(&model.ExtraSchemas[i], ""); err != nil {
				return err
			}
		}
	}

	return nil
}

// checkOperationNames indexes the package-level names of ops, which share package pkg: the Params type, the
// parameter enums, the response types and their header enums of each operation, and its extra schemas with their
// enums. It reports clashes as [checkModelNames] does.
//
// Extra schemas with the same name are declared once in the package: only the first one is indexed.
//
// ops must be in a stable order, so the diagnostics are.
func checkOperationNames(stop bool, d *diagnostics, mangler naming.Mangler, pkg string, ops []GenOperation) error {
	index := newPackageNames(stop, d, pkg)
	extraSchemas := make(map[string]bool)

	for i := range ops {
		op := &ops[i]
		location := pointerTo("paths", op.Path, strings.ToLower(op.Method))
		decl := packageName{kind: kindParametersType, owner: op.Name, location: location}
		if err := index.add(mangler.ExportedName(op.Name)+"Params", decl); err != nil {
			return err
		}

		for j := range op.Params {
			for _, enum := range op.Params[j].DeclaredEnums() {
				if err := index.addEnum(enum, ""); err != nil {
					return err
				}
			}
		}

		if err := index.addResponses(mangler, op, location); err != nil {
			return err
		}

		for j := range op.ExtraSchemas {
			schema := &op.ExtraSchemas[j]
			if extraSchemas[schema.Name] {
				continue
			}
			extraSchemas[schema.Name] = true

			if err := index.addSchema(schema, ""); err != nil {
				return err
			}
		}
	}

	return nil
}

// addResponses indexes the response types of op, declared at location, and the enums of their headers.
func (x *packageNames) addResponses(mangler naming.Mangler, op *GenOperation, location string) error {
	responses := make([]*GenResponse, 0, len(op.Responses)+1)
	for j := range op.Responses {
		responses = append(responses, &op.Responses[j])
	}
	if op.DefaultResponse != nil {
		responses = append(responses, op.DefaultResponse)
	}

	for _, response := range responses {
		code := responseCode(response.Code)
		decl := packageName{
			kind:     kindResponseType,
			owner:    op.Name + " response " + code,
			location: locateUnder(location, "responses", code),
		}
		if err := x.add(mangler.ExportedName(response.Name), decl); err != nil {
			return err
		}

		for _, enum := range response.DeclaredEnums() {
			if err := x.addEnum(enum, ""); err != nil {
				return err
			}
		}
	}

	return nil
}

func newPackageNames(stop bool, d *diagnostics, pkg string) *packageNames {
	return &packageNames{
		pkg:     pkg,
		byName:  make(map[string]packageName),
		clashed: make(map[string]bool),
		report: func(location, message string) error {
			if stop {
				if location != "" {
					return fmt.Errorf("%s: %s: %w", location, message, ErrNameConflict)
				}

				return fmt.Errorf("%s: %w", message, ErrNameConflict)
			}

			d.reportf(SeverityWarning, CodeNameConflict, location, "%s", message)

			return nil
		},
	}
}

// addSchema indexes the type of a rendered schema, and its enums.
func (x *packageNames) addSchema(schema *GenSchema, location string) error {
	typeName := schema.GoName
	if schema.IsExported && typeName != "" {
		if err := x.add(typeName, packageName{kind: "type", owner: schema.Name, location: location, typeName: typeName}); err != nil {
			return err
		}
	}

	for _, enum := range schema.enums {
		if err := x.addEnum(enum, typeName); err != nil {
			return err
		}
	}

	return nil
}

// addEnum indexes the constants, the slice variable and the values function of enum, declared with the type
// typeName, if any.
func (x *packageNames) addEnum(enum *GenEnum, typeName string) error {
	member := func(kind string) packageName {
		return packageName{kind: kind, owner: enum.owner, location: enum.location, typeName: typeName}
	}

	if enum.DeclaredType != "" {
		if err := x.add(enum.ConstType, member(kindEnumType)); err != nil {
			return err
		}
	}

	for _, c := range enum.Consts {
		if err := x.add(c.Name, member(kindEnumConst)); err != nil {
			return err
		}
	}

	if enum.SliceVar != "" {
		if err := x.add(enum.SliceVar, member("enum variable")); err != nil {
			return err
		}
	}

	if enum.ValuesFunc != "" {
		if err := x.add(enum.ValuesFunc, member("enum values function")); err != nil {
			return err
		}
	}

	if enum.Receiver == "" && enum.ValidateFunc != "" {
		if err := x.add(enum.ValidateFunc, member("enum validation function")); err != nil {
			return err
		}
	}

	return nil
}

// add indexes one name, and reports it if another declaration has it already, at the location of decl, or else at
// that of the first declaration: an extra schema has no location.
//
// When two types share a name, their members share names too: add reports the types only.
func (x *packageNames) add(name string, decl packageName) error {
	first, taken := x.byName[name]
	if !taken {
		x.byName[name] = decl

		return nil
	}

	if decl.kind == "type" && first.kind == "type" {
		x.clashed[name] = true
	} else if decl.typeName != "" && decl.typeName == first.typeName && x.clashed[decl.typeName] {
		return nil
	}

	hint := "Set x-go-name to choose another name"
	switch {
	case first.kind == kindEnumType || decl.kind == kindEnumType:
		hint = "Set x-go-enum-type to choose the name of the type"
	case first.kind == kindEnumConst || decl.kind == kindEnumConst:
		hint = "Set x-go-enum-varnames to choose the names of the constants"
	case isOperationKind(first.kind) || isOperationKind(decl.kind):
		hint = "Change the operationId, or set x-go-name on the schema"
	}

	location := decl.location
	if location == "" {
		location = first.location
	}

	return x.report(location, fmt.Sprintf("%s and %s are both named %s in package %s: the code does not compile. %s",
		first, decl, name, x.pkg, hint))
}

// isOperationKind tells if kind is the kind of a type named after an operation.
func isOperationKind(kind string) bool {
	return kind == kindParametersType || kind == kindResponseType
}
