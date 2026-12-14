// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package naming

// Mangler turns a name into the forms the generator writes.
//
// A Mangler is safe for concurrent use.
type Mangler interface {
	// GoName returns an exported go identifier: "get pet" gives "GetPet".
	GoName(name string) string

	// ExportedName returns the exported go identifier the templates write for a name, with the pascalize
	// function. It never returns "": an empty name gives "Empty".
	ExportedName(name string) string

	// VarName returns an unexported go identifier: "get pet" gives "getPet".
	VarName(name string) string

	// CamelName returns a camel-cased name: "get pet" gives "getPet". The templates use it as the start of an
	// identifier ("{{ camelize .Name }}Field"). The legacy mangler leaves a go keyword alone; the default one repairs it
	// like [Mangler.VarName] does.
	CamelName(name string) string

	// FileName returns a snake-cased file name stem: "get pet" gives "get_pet". Every rune of name is mangled, so
	// no directory survives.
	FileName(name string) string

	// PackageName returns the name of a package directory, which is also the package name: "get pet" gives
	// "get_pet". The result is a valid go identifier.
	PackageName(name string) string

	// CommandName returns a kebab-cased name: "get pet" gives "get-pet".
	CommandName(name string) string

	// HumanName returns lower-cased words, to use within a sentence: "getPet" gives "get pet".
	HumanName(name string) string

	// TitleName returns capitalized words: "getPet" gives "Get Pet".
	TitleName(name string) string

	// Initialisms returns the initialisms the Mangler knows, such as "HTTP".
	Initialisms() []string
}
