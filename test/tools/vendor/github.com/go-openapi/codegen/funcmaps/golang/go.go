// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package golang

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

// printImports takes a map of imports: keys are aliases and values are the target packages to import.
//
// The layout is current ordered by key.
func printImports(imports map[string]string) string {
	if len(imports) == 0 {
		return ""
	}

	result := make([]string, 0, len(imports))
	for k, v := range imports {
		_, name := path.Split(v)
		if name != k {
			result = append(result, fmt.Sprintf("\t%s %q", k, v))
		} else {
			result = append(result, fmt.Sprintf("\t%q", v))
		}
	}
	sort.Strings(result)
	return strings.Join(result, "\n")
}

var backticksReplacer = strings.NewReplacer("`", "`+\"`\"+`")

func escapeBackticks(arg string) string {
	return backticksReplacer.Replace(arg)
}

// escapeDoubleQuoted escapes arg so it can be safely interpolated inside a double-quoted Go string literal ("...").
//
// strconv.Quote produces a fully escaped literal.
// Stripping its surrounding quotes yields the inner form, so an embedded '"', '\' or newline in spec-derived text
// (e.g. an operation path baked into a diagnostic message) cannot break out of the literal.
//
// For text without special characters this is a no-op.
func escapeDoubleQuoted(arg string) string {
	quoted := strconv.Quote(arg)

	return quoted[1 : len(quoted)-1]
}

// jsonFieldTag renders a complete `json:"..."` struct tag from a field name.
//
// Templates that hand-write the backtick tag inline (server response headers, allOf / discriminator serializers) bypass
// PrintTags, so a backtick in the name would otherwise close the raw
// string early and inject arbitrary top-level Go.
//
// strconv.Quote escapes the name into the tag value; if the assembled tag can be backquoted it
// is emitted as a raw literal (byte-identical to the previous output for clean names),
// otherwise the whole tag is rendered as a double-quoted literal so no breakout is possible.
func jsonFieldTag(name string, omitEmpty, asString bool) string {
	value := name
	if omitEmpty {
		value += ",omitempty"
	}
	if asString {
		value += ",string"
	}

	tag := "json:" + strconv.Quote(value)
	if strconv.CanBackquote(tag) {
		return "`" + tag + "`"
	}

	return strconv.Quote(tag)
}

// arrayInitializer renders data as the braces of a Go composite literal, from its JSON form.
//
// Slices and maps get a trailing comma after each element: []any{"a", "b"} renders {"a","b",}. A template prefixes the
// type: {{ .GoType }}{{ arrayInitializer .Default }}.
func arrayInitializer(data any) (string, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return "", err
	}

	s := strings.ReplaceAll(string(b), "}", ",}")
	s = strings.ReplaceAll(s, "[", "{")
	s = strings.ReplaceAll(s, "]", ",}")

	return strings.ReplaceAll(s, "{,}", "{}"), nil
}

// dropPackage returns the last component of a dot-separated name: "models.Pet" gives "Pet".
func dropPackage(str string) string {
	parts := strings.Split(str, ".")

	return parts[len(parts)-1]
}

// containsPkgStr reports whether str has a package qualifier, as in "models.Pet".
func containsPkgStr(str string) bool {
	return dropPackage(str) != str
}

// padSurround returns a comma-separated list of ln elements, with entry at index i and padWith everywhere else.
//
// It builds a tuple of return values: padSurround "value" "nil" 1 3 gives "nil,value,nil".
func padSurround(entry, padWith string, i, ln int) string {
	res := make([]string, 0, i+max(ln-i-1, 0)+1)

	for range i {
		res = append(res, padWith)
	}

	res = append(res, entry)

	for range ln - i - 1 {
		res = append(res, padWith)
	}

	return strings.Join(res, ",")
}

var interfaceReplacer = strings.NewReplacer("interface {}", "any")

func printGoLiteral(arg any) string {
	return interfaceReplacer.Replace(fmt.Sprintf("%#v", arg))
}
