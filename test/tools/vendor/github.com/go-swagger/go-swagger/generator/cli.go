// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"fmt"
	"text/template"

	// "github.com/go-openapi/codegen/mangling".
	"github.com/go-swagger/go-swagger/generator/internal/naming"
)

// Additional data model methods for CLI client templates.

// CmdName builds a command's name.
func (g GenOperation) CmdName() string {
	mangler := g.GenOpts.LanguageOpts.Mangler

	return "Operation" + mangler.GoName(g.Package+" "+g.Name+" Cmd")
}

// FlagPrefix returns the prefix of the flag that sets a parameter of this operation.
//
// It is the location of the parameter when another parameter has the same name, e.g. "path" and "query" for the flags
// --path.id and --query.id. Otherwise it is empty: the flag is named after the parameter only.
func (g GenOperation) FlagPrefix(param GenParameter) string {
	for _, other := range g.Params {
		if other.Name == param.Name && other.Location != param.Location {
			return param.Location
		}
	}

	return ""
}

// CmdGroupName builds a group name within a command.
func (g GenOperationGroup) CmdGroupName() string {
	mangler := g.GenOpts.LanguageOpts.Mangler

	return "GroupOfOperations" + mangler.GoName(g.Name+" Cmd")
}

// Additional funcmap function for CLI client templates.

// cliFuncMap defines several funcmap shorthands to build variable names to hold CLI flags.
func cliFuncMap(mangler naming.Mangler) template.FuncMap {
	pascalize := mangler.GoName

	return template.FuncMap{
		"flagNameVar": func(in string) string {
			return fmt.Sprintf("flag%sName", pascalize(in))
		},
		"flagValueVar": func(in string) string {
			return fmt.Sprintf("flag%sValue", pascalize(in))
		},
		"flagDefaultVar": func(in string) string {
			return fmt.Sprintf("flag%sDefault", pascalize(in))
		},
		"flagModelVar": func(in string) string {
			return fmt.Sprintf("flag%sModel", pascalize(in))
		},
		"flagDescriptionVar": func(in string) string {
			return fmt.Sprintf("flag%sDescription", pascalize(in))
		},
	}
}
