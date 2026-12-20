// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package tagrules writes the Swagger 2.0 validations that go-playground/validator rules map to, read
// from `binding:` / `validate:` struct tags under Options.ValidationTags.
//
// The validator decides what a size rule means from the Go kind: `min=3` bounds the length of a
// string, the value of a number, the length of a slice and the size of a map. [Apply] picks the
// Swagger keyword the same way, and writes it only when the emitted Swagger type matches that kind.
// A `[16]byte` UUID emitted as a string, or a TextMarshaler, keeps no length rule: the rule is skipped
// with a scan.unapplied-validation-tag Hint.
//
// `required` is not handled here: it lands on the enclosing object or on the parameter, see
// common.RequiredByTags.
package tagrules

import (
	"encoding/json"
	"fmt"
	"go/token"
	"go/types"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-openapi/codescan/internal/ifaces"
	"github.com/go-openapi/codescan/internal/parsers/grammar"
	"github.com/go-openapi/codescan/internal/parsers/validatetag"
)

// Kind is the validator's view of a Go type.
type Kind int

const (
	KindOther Kind = iota
	KindString
	KindNumber
	KindBool
	KindList // slice or array
	KindMap
)

// KindOf returns the kind of t after peeling aliases, pointers and named types, and for a list or a
// map the type of its elements (map values).
func KindOf(t types.Type) (Kind, types.Type) {
	for {
		switch tt := t.(type) {
		case *types.Alias:
			t = types.Unalias(tt)
		case *types.Pointer:
			t = tt.Elem()
		case *types.Named:
			t = tt.Underlying()
		case *types.Basic:
			switch {
			case tt.Info()&types.IsString != 0:
				return KindString, nil
			case tt.Info()&types.IsNumeric != 0:
				return KindNumber, nil
			case tt.Info()&types.IsBoolean != 0:
				return KindBool, nil
			default:
				return KindOther, nil
			}
		case *types.Slice:
			return KindList, tt.Elem()
		case *types.Array:
			return KindList, tt.Elem()
		case *types.Map:
			return KindMap, tt.Elem()
		default:
			return KindOther, nil
		}
	}
}

// matches returns true when a Swagger type renders a value of kind k.
func (k Kind) matches(swaggerType string) bool {
	switch k {
	case KindString:
		return swaggerType == "string"
	case KindNumber:
		return swaggerType == "integer" || swaggerType == "number"
	case KindBool:
		return swaggerType == "boolean"
	case KindList:
		return swaggerType == "array"
	case KindMap:
		return swaggerType == "object"
	default:
		return false
	}
}

// Target is one level a tag writes to: the property, parameter or header itself, or after `dive` its
// items (or a map's additionalProperties).
type Target struct {
	Valid ifaces.ValidationBuilder

	// Type and Format are the emitted Swagger type and format at this level.
	Type   string
	Format string

	// Ref is true when this level is a $ref: no validation can be written beside it.
	Ref bool

	// FormatLocked is true when an annotation (`swagger:strfmt`, `swagger:type`) chose the format. A
	// tag format then does not apply; it does replace a format codescan inferred.
	FormatLocked bool
	SetFormat    func(format string)

	// Elem returns the level after `dive`, or false when there is none.
	Elem func() (Target, bool)
}

// propertiesSetter is the part of the schema adapter parameters and headers lack: map sizes.
type propertiesSetter interface {
	SetMinProperties(n int64)
	SetMaxProperties(n int64)
}

// formatFor returns the strfmt format name a validator rule maps to, among those go-openapi
// registers by default.
func formatFor(rule string) (string, bool) {
	switch rule {
	case "email", "uuid", "uuid3", "uuid4", "uuid5", "hostname", "ipv4", "ipv6", "cidr", "mac",
		"isbn", "isbn10", "isbn13", "ssn", "hexcolor":
		return rule, true
	case "url", "http_url", "uri":
		return "uri", true
	case "hostname_rfc1123":
		return "hostname", true
	case "credit_card":
		return "creditcard", true
	case "rgb":
		return "rgbcolor", true
	case "base64":
		return "byte", true
	default:
		return "", false
	}
}

// datetimeFormat returns the format a `datetime=<layout>` layout maps to. Other layouts have none.
func datetimeFormat(layout string) (string, bool) {
	switch layout {
	case "2006-01-02":
		return "date", true
	case "2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05.999999999Z07:00":
		return "date-time", true
	default:
		return "", false
	}
}

// oneofValues splits a `oneof` parameter the way the validator does (baked_in.go, parseOneOfParam2).
var oneofValues = regexp.MustCompile(`'[^']*'|\S+`)

// Apply writes the validations of spec onto tgt, for a field of Go type goType.
//
// key names the tag (`binding`, `validate`) in diagnostics; pos is the field's position.
func Apply(spec validatetag.Spec, key string, goType types.Type, tgt Target, pos token.Position,
	record func(grammar.Diagnostic),
) {
	a := applier{key: key, pos: pos, record: record}
	a.level(spec, goType, tgt)
}

type applier struct {
	key    string
	pos    token.Position
	record func(grammar.Diagnostic)
}

func (a applier) level(spec validatetag.Spec, goType types.Type, tgt Target) {
	kind, elem := KindOf(goType)

	var mapped []string // rules with a Swagger equivalent for this kind
	for _, r := range spec.Rules {
		if r.Or == nil && maps(r.Name, kind) {
			mapped = append(mapped, ruleText(r))
		}
	}

	switch {
	case tgt.Ref:
		if len(mapped) > 0 {
			a.hintf("%s:%q not applied: the field is emitted as a $ref", a.key, strings.Join(mapped, ","))
		}

		return
	case !kind.matches(tgt.Type):
		if len(mapped) > 0 {
			a.hintf("%s:%q not applied: Go type %s is emitted as %q", a.key, strings.Join(mapped, ","),
				types.TypeString(goType, nil), tgt.Type)
		}

		return
	}

	for _, r := range spec.Rules {
		if r.Or == nil && maps(r.Name, kind) {
			a.rule(r, kind, tgt)
		}
	}

	if spec.Elem == nil || elem == nil || tgt.Elem == nil {
		return
	}
	if next, ok := tgt.Elem(); ok {
		a.level(*spec.Elem, elem, next)
	}
}

// maps returns true when rule name has a Swagger equivalent for a value of kind k.
func maps(name string, k Kind) bool {
	switch name {
	case "min", "max", "gt", "gte", "lt", "lte":
		return k == KindString || k == KindNumber || k == KindList || k == KindMap
	case "len":
		return k == KindString || k == KindList || k == KindMap
	case "oneof":
		return k == KindString || k == KindNumber
	case "unique":
		return k == KindList
	case "datetime":
		return k == KindString
	default:
		_, isFormat := formatFor(name)

		return isFormat && k == KindString
	}
}

func (a applier) rule(r validatetag.Rule, k Kind, tgt Target) {
	switch r.Name {
	case "min", "max", "gt", "gte", "lt", "lte", "len":
		if k == KindNumber {
			a.bound(r, tgt.Valid)
		} else {
			a.size(r, k, tgt.Valid)
		}
	case "oneof":
		a.enum(r, tgt.Valid)
	case "unique":
		tgt.Valid.SetUnique(true)
	case "datetime":
		if f, ok := datetimeFormat(r.Param); ok {
			a.format(f, tgt)
		}
	default:
		f, _ := formatFor(r.Name)
		a.format(f, tgt)
	}
}

// bound writes a numeric bound: min/gte → minimum, gt → exclusive minimum, max/lte → maximum, lt →
// exclusive maximum.
func (a applier) bound(r validatetag.Rule, v ifaces.ValidationBuilder) {
	n, err := strconv.ParseFloat(r.Param, 64)
	if err != nil {
		a.invalid(r, "a number")

		return
	}

	switch r.Name {
	case "min", "gte":
		v.SetMinimum(n, false)
	case "gt":
		v.SetMinimum(n, true)
	case "max", "lte":
		v.SetMaximum(n, false)
	case "lt":
		v.SetMaximum(n, true)
	}
}

// size writes a length (string), count (list) or size (map) bound. gt and lt are strict, so they
// move the bound by one.
func (a applier) size(r validatetag.Rule, k Kind, v ifaces.ValidationBuilder) {
	n, err := strconv.ParseInt(r.Param, 10, 64)
	if err != nil || n < 0 {
		a.invalid(r, "a non-negative integer")

		return
	}

	var lo, hi *int64
	switch r.Name {
	case "min", "gte":
		lo = &n
	case "gt":
		lo = new(n + 1)
	case "max", "lte":
		hi = &n
	case "lt":
		if n == 0 {
			a.invalid(r, "a positive integer")

			return
		}
		hi = new(n - 1)
	case "len":
		lo, hi = &n, &n
	}

	setSize(k, v, lo, hi)
}

func setSize(k Kind, v ifaces.ValidationBuilder, lo, hi *int64) {
	switch k {
	case KindString:
		if lo != nil {
			v.SetMinLength(*lo)
		}
		if hi != nil {
			v.SetMaxLength(*hi)
		}
	case KindList:
		if lo != nil {
			v.SetMinItems(*lo)
		}
		if hi != nil {
			v.SetMaxItems(*hi)
		}
	case KindMap:
		ps, ok := v.(propertiesSetter)
		if !ok {
			return // only a schema can be a map
		}
		if lo != nil {
			ps.SetMinProperties(*lo)
		}
		if hi != nil {
			ps.SetMaxProperties(*hi)
		}
	default:
	}
}

// enum writes `oneof` values as an enum, coerced to the target's type by SetEnum.
func (a applier) enum(r validatetag.Rule, v ifaces.ValidationBuilder) {
	values := oneofValues.FindAllString(r.Param, -1)
	if len(values) == 0 {
		a.invalid(r, "a list of values")

		return
	}
	for i, val := range values {
		values[i] = strings.ReplaceAll(val, "'", "")
	}

	raw, err := json.Marshal(values)
	if err != nil {
		return // a []string always marshals
	}
	v.SetEnum(string(raw))
}

func (a applier) format(f string, tgt Target) {
	if tgt.FormatLocked || tgt.SetFormat == nil {
		return
	}
	tgt.SetFormat(f)
}

func (a applier) invalid(r validatetag.Rule, want string) {
	if a.record == nil {
		return
	}
	a.record(grammar.Warnf(a.pos, grammar.CodeInvalidValidationTag,
		"%s:%q: rule %q skipped: the parameter must be %s", a.key, ruleText(r), r.Name, want))
}

func (a applier) hintf(format string, args ...any) {
	if a.record == nil {
		return
	}
	a.record(grammar.Hintf(a.pos, grammar.CodeUnappliedValidationTag, format, args...))
}

func ruleText(r validatetag.Rule) string {
	if r.HasParam {
		return fmt.Sprintf("%s=%s", r.Name, r.Param)
	}

	return r.Name
}
