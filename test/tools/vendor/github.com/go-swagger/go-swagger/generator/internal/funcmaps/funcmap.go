// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package funcmaps

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/Masterminds/sprig/v3"
	"github.com/kr/pretty"

	"github.com/go-openapi/codegen/funcmaps"
	codegenfuncs "github.com/go-openapi/codegen/funcmaps/golang"
	"github.com/go-openapi/runtime"
	"github.com/go-openapi/swag/stringutils"
	"github.com/go-swagger/go-swagger/generator/internal/language"
	"github.com/go-swagger/go-swagger/generator/internal/naming"
)

// DefaultFuncMap returns the template functions of the go generator. Every template gets them.
//
// It starts from [codegenfuncs.FuncMap] and adds:
//
//   - the functions that build names, bound to lang, so --legacy-naming applies to them;
//   - the functions only go-swagger uses;
//   - assert and inspect, to explore and debug templates.
//
// "imports" is an alias of codegen's "import".
//
// With withSprig, the sprig functions come underneath: a function of the same name above always wins.
func DefaultFuncMap(lang *language.Options, withSprig bool) template.FuncMap {
	base := codegenfuncs.FuncMap(naming.GoMangler(lang.Mangler))
	f := funcmaps.Merge(base, namingFuncMap(lang), goswaggerFuncMap(), MarkdownFuncMap(lang, MarkdownAnchorsGitHub), debugFuncMap())
	f["imports"] = base["import"]

	if withSprig {
		f = funcmaps.Coalesce(f, sprig.TxtFuncMap())
	}

	return f
}

// namingFuncMap returns the functions that build names, in place of codegen's.
//
// They call lang, which holds the legacy mangler when --legacy-naming is on.
func namingFuncMap(lang *language.Options) template.FuncMap {
	mangler := lang.Mangler

	return template.FuncMap{
		"pascalize": mangler.ExportedName,
		"camelize":  mangler.CamelName,
		"humanize":  mangler.HumanName,
		"dasherize": mangler.CommandName,
		"varname":   lang.MangleVarName,
		"snakize":   lang.MangleFileName,
		"mediaGoName": func(media string) string {
			return mangler.ExportedName(strings.ReplaceAll(media, "*", "Star"))
		},
		"toPackagePath": func(name string) string {
			return filepath.FromSlash(lang.ManglePackagePath(name, ""))
		},
		"toPackageName": func(name string) string {
			return lang.ManglePackageName(name, "")
		},
	}
}

// goswaggerFuncMap returns the functions that only go-swagger uses.
func goswaggerFuncMap() template.FuncMap {
	return template.FuncMap{
		"cleanupEnumVariant": CleanupEnumVariant,
		"hasInsecure": func(schemes []string) bool {
			return stringutils.ContainsStringsCI(schemes, "http") || stringutils.ContainsStringsCI(schemes, "ws")
		},
		"hasSecure": func(schemes []string) bool {
			return stringutils.ContainsStringsCI(schemes, "https") || stringutils.ContainsStringsCI(schemes, "wss")
		},
		"httpStatus":        httpStatus,
		"integerBound":      integerBound,
		"aboveIntegerRange": aboveIntegerRange,
		"belowIntegerRange": belowIntegerRange,
		"formatNumber":      formatNumber,
		"toSlash":           filepath.ToSlash,
		"hasExtension":      hasExtension,
		"extension":         extension,
	}
}

// hasExtension returns true when ext holds the vendor extension key.
//
// The key matches as written in the spec: "x-Foo" does not match "x-foo".
// Use it in a custom template, on the Extensions field of the data: {{ if hasExtension .Extensions "x-foo" }}.
func hasExtension(ext map[string]any, key string) bool {
	_, ok := ext[key]

	return ok
}

// extension returns the value of the vendor extension key in ext, or nil.
//
// The key matches as written in the spec. The value is decoded from JSON or YAML: a string, a bool,
// a float64, a []any or a map[string]any.
func extension(ext map[string]any, key string) any {
	return ext[key]
}

// debugFuncMap returns functions to explore and debug templates.
func debugFuncMap() template.FuncMap {
	return template.FuncMap{
		// assert fails the template with msg when assertion is false.
		"assert": func(msg string, assertion bool) (string, error) {
			if !assertion {
				return "", fmt.Errorf("%v: %w", msg, errors.New("internal error detected in templates"))
			}

			return "", nil
		},
		// inspect renders a value with its type and fields.
		"inspect": pretty.Sprint,
	}
}

var enumVariantReplacer = strings.NewReplacer(
	".", "-Dot-",
	"+", "-Plus-",
	"-", "-Dash-",
	"#", "-Hashtag-",
	"=", "-Equal-",
	"!", "-Bang-",
	"~", "-Tilde-",
	">", "-GreaterThan-",
	"<", "-LessThan-",
	"*", "-Star-",
	"/", "-Slash-",
)

// CleanupEnumVariant spells out the symbols of an enum value before it becomes the name of a constant:
// "2.4Ghz" gives "2-Dot-4Ghz".
func CleanupEnumVariant(in string) string {
	return enumVariantReplacer.Replace(in)
}

// httpStatus returns the text of an HTTP status code, from [runtime.Statuses].
func httpStatus(code int) string {
	if name, ok := runtime.Statuses[code]; ok {
		return name
	}

	return fmt.Sprintf("Status %d", code)
}
