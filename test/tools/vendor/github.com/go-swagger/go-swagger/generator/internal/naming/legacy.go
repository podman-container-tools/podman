// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package naming

import (
	"unicode"

	"github.com/go-openapi/swag/mangling"
)

var _ Mangler = legacyMangler{}

// legacyMangler implements [Mangler] with github.com/go-openapi/swag/mangling.
type legacyMangler struct {
	m mangling.NameMangler
}

// NewLegacy returns the [Mangler] go-swagger used up to v0.36, built on github.com/go-openapi/swag/mangling.
//
// A name that starts with a digit or a symbol takes the prefix [PrefixForName] gives, as "Nr" in "Nr404".
func NewLegacy(extraInitialisms ...string) Mangler {
	return legacyMangler{
		m: mangling.NewNameMangler(
			mangling.WithGoNamePrefixFunc(PrefixForName),
			mangling.WithAdditionalInitialisms(extraInitialisms...),
		),
	}
}

func (l legacyMangler) GoName(name string) string { return l.m.ToGoName(name) }

// PackageName prefixes a name that starts with a digit or a symbol with the word [PrefixForName] gives: "123abc"
// gives "nr123abc".
func (l legacyMangler) PackageName(name string) string {
	return l.m.ToFileName(PrefixForName(name) + name)
}

// ExportedName applies [legacyMangler.GoName] twice. A single symbol takes the word [PrefixForName] gives.
func (l legacyMangler) ExportedName(name string) string {
	runes := []rune(name)
	switch len(runes) {
	case 0:
		return "Empty"
	case 1:
		switch runes[0] {
		case '+', '-', '#', '_', '*', '/', '=':
			return PrefixForName(name)
		}
	}

	return l.GoName(l.GoName(name))
}

func (l legacyMangler) VarName(name string) string     { return l.m.ToVarName(name) }
func (l legacyMangler) CamelName(name string) string   { return l.m.ToJSONName(name) }
func (l legacyMangler) FileName(name string) string    { return l.m.ToFileName(name) }
func (l legacyMangler) CommandName(name string) string { return l.m.ToCommandName(name) }
func (l legacyMangler) HumanName(name string) string   { return l.m.ToHumanNameLower(name) }
func (l legacyMangler) TitleName(name string) string   { return l.m.ToHumanNameTitle(name) }
func (l legacyMangler) Initialisms() []string          { return l.m.Initialisms() }

// PrefixForName returns a word for a name that does not start with a letter: "Plus" for "+", "Nr" for a digit.
//
// It returns "" for a name that starts with a letter, and for an empty name.
func PrefixForName(arg string) string {
	runes := []rune(arg)
	if len(runes) == 0 || unicode.IsLetter(runes[0]) {
		return ""
	}

	switch runes[0] {
	case '+':
		return "Plus"
	case '-':
		return "Minus"
	case '#':
		return "HashTag"
	case '*':
		return "Asterisk"
	case '/':
		return "ForwardSlash"
	case '=':
		return "EqualSign"
	}

	return "Nr"
}
