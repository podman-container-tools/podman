// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package naming

import (
	"slices"
	"strings"

	"github.com/go-openapi/codegen/mangling"
)

var _ Mangler = codegenMangler{}

// codegenMangler implements [Mangler] with github.com/go-openapi/codegen/mangling.
type codegenMangler struct {
	g           mangling.GoMangler
	initialisms []string
}

// goswaggerInitialisms are added to the default initialisms of github.com/go-openapi/codegen/mangling.
//
// "AO" keeps the names of the members of an allOf composition as they always were: "AO0", "AO1".
var goswaggerInitialisms = []string{"AO"}

// New returns the default [Mangler], built on github.com/go-openapi/codegen/mangling.
//
// A name that starts with a digit or a symbol has it spelled out: "404" gives "FourHundredAndFour", "#tag" gives
// "HashTag". A symbol inside a name separates words: "get /pets" gives "GetPets". A package name that go treats in a
// special way gets "_swagger" appended: "vendor_swagger", "select_swagger".
//
// An extra initialism is upper-cased: "xy" gives "XY", so "get xy" gives "GetXY".
//
// A word written in upper case that is not a known initialism keeps its case, as it did up to v0.36:
// "ACMEChallengeType" gives "ACMEChallengeType". [NewTitleCased] title-cases it instead.
func New(extraInitialisms ...string) Mangler {
	return newCodegenMangler(false, extraInitialisms)
}

// NewTitleCased returns a [Mangler] like [New], except that a word written in upper case that is not a known
// initialism is title-cased: "ACMEChallengeType" gives "AcmeChallengeType", "getACME" gives "GetAcme".
//
// File, package and command names are the same as with [New]: they are lower-cased anyway.
func NewTitleCased(extraInitialisms ...string) Mangler {
	return newCodegenMangler(true, extraInitialisms)
}

func newCodegenMangler(titleCaseCapsRuns bool, extraInitialisms []string) codegenMangler {
	extra := append(slices.Clone(goswaggerInitialisms), upper(extraInitialisms)...)

	return codegenMangler{
		g:           newGoMangler(titleCaseCapsRuns, extraInitialisms),
		initialisms: append(mangling.DefaultInitialisms(), extra...),
	}
}

// upper returns the initialisms in upper case.
//
// codegen keeps an initialism as spelled, to allow mixed case like "IPv4". A lower-case initialism would then make an
// exported name unexported: with "xy", a definition named "xy" would give the type "xy".
func upper(initialisms []string) []string {
	out := make([]string, len(initialisms))
	for i, v := range initialisms {
		out[i] = strings.ToUpper(v)
	}

	return out
}

// newGoMangler returns the [mangling.GoMangler] that [New] and [NewTitleCased] wrap.
func newGoMangler(titleCaseCapsRuns bool, extraInitialisms []string) mangling.GoMangler {
	return mangling.MakeGoMangler(
		mangling.WithManglerOptions(
			mangling.WithInnerSymbolsAsSeparators(true),
			mangling.WithKeepCapsRuns(!titleCaseCapsRuns),
		),
		mangling.WithGoInitialisms(goswaggerInitialisms...),
		mangling.WithGoInitialisms(upper(extraInitialisms)...),
		mangling.WithGoPackageRepairSuffix("_swagger"),
	)
}

// GoMangler returns the [mangling.GoMangler] behind m. For a legacy [Mangler], it returns one with the same
// initialisms, which keeps a word in upper case as github.com/go-openapi/swag/mangling does.
func GoMangler(m Mangler) mangling.GoMangler {
	if c, ok := m.(codegenMangler); ok {
		return c.g
	}

	return mangling.MakeGoMangler(
		mangling.WithManglerOptions(
			mangling.WithInnerSymbolsAsSeparators(true),
			mangling.WithKeepCapsRuns(true),
		),
		mangling.UseGoInitialisms(m.Initialisms()...),
		mangling.WithGoPackageRepairSuffix("_swagger"),
	)
}

func (c codegenMangler) GoName(name string) string       { return c.g.IdentExported(name) }
func (c codegenMangler) ExportedName(name string) string { return c.g.IdentExported(name) }
func (c codegenMangler) VarName(name string) string      { return c.g.IdentUnexported(name) }

// CamelName works like [codegenMangler.VarName]: the templates write it as part of an identifier, so it keeps
// initialisms and never collides with a go keyword.
func (c codegenMangler) CamelName(name string) string { return c.g.IdentUnexported(name) }

func (c codegenMangler) FileName(name string) string    { return c.g.FileStem(name) }
func (c codegenMangler) PackageName(name string) string { return c.g.PackageStem(name) }
func (c codegenMangler) CommandName(name string) string { return c.g.Kebabize(name) }
func (c codegenMangler) HumanName(name string) string   { return c.g.Humanize(name) }
func (c codegenMangler) TitleName(name string) string   { return c.g.Titleize(name) }
func (c codegenMangler) Initialisms() []string          { return slices.Clone(c.initialisms) }
