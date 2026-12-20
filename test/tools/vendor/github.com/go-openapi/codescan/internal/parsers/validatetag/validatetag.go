// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package validatetag parses the value of a go-playground/validator struct tag: `validate:"..."`, or
// gin's `binding:"..."`, which runs the same validator under another tag key.
//
// It mirrors the structure the validator reads (github.com/go-playground/validator/v10, cache.go,
// parseFieldTagsRecursive): comma-separated entries, `|` alternatives, `name=param`, `dive` and
// `keys … endkeys`, and the `0x2C` / `0x7C` escapes in parameters. It does not know which rule names
// exist: a custom validation and a typo look the same, so any name is accepted. The tag errors it
// returns are the ones the validator panics on whatever validations are registered.
package validatetag

import (
	"errors"
	"fmt"
	"strings"
)

// ErrMalformed is returned for a tag the validator would refuse to parse.
var ErrMalformed = errors.New("malformed validation tag")

const (
	entrySeparator = ","
	orSeparator    = "|"
	paramSeparator = "="

	skipTag    = "-"
	diveTag    = "dive"
	keysTag    = "keys"
	endKeysTag = "endkeys"

	escapedComma = "0x2C"
	escapedPipe  = "0x7C"
)

// Rule is one comma-separated entry of a tag.
//
// Most entries are a single validation (`min=3`). An entry written with `|` is a disjunction
// (`hexcolor|rgb`): Or lists its alternatives, and Name and Param are empty.
type Rule struct {
	Name     string
	Param    string
	HasParam bool
	Or       []Rule
}

// Spec is a parsed tag.
//
// Rules apply to the field's value. After `dive`, Elem holds the rules for each element of a slice,
// array or map, and Keys the rules for map keys (`dive,keys,…,endkeys`).
type Spec struct {
	// Skip is true for the tag "-": the validator ignores the field.
	Skip  bool
	Rules []Rule
	Keys  *Spec
	Elem  *Spec
}

// Has returns true when Rules holds a validation named name outside a disjunction.
//
// A disjunction does not count: `required|omitempty` does not make the value required.
func (s Spec) Has(name string) bool {
	for _, r := range s.Rules {
		if r.Or == nil && r.Name == name {
			return true
		}
	}

	return false
}

// Parse parses a validation tag value.
//
// An empty tag returns a zero Spec. Parse returns an error wrapping [ErrMalformed] when the tag has
// an empty entry or rule name, `keys` not right after `dive`, or `endkeys` without `keys` and with
// entries after it.
func Parse(tag string) (Spec, error) {
	if tag == "" {
		return Spec{}, nil
	}
	if tag == skipTag {
		return Spec{Skip: true}, nil
	}

	return parseEntries(strings.Split(tag, entrySeparator))
}

func parseEntries(entries []string) (Spec, error) {
	var spec Spec

	for i, entry := range entries {
		switch entry {
		case diveTag:
			return parseDive(spec, entries[i+1:])

		case keysTag:
			return spec, fmt.Errorf("%w: %q must come right after %q", ErrMalformed, keysTag, diveTag)

		case endKeysTag:
			// The validator rejects endkeys only when entries follow it; a trailing one ends the tag.
			if i == len(entries)-1 {
				return spec, nil
			}

			return spec, fmt.Errorf("%w: %q without %q", ErrMalformed, endKeysTag, keysTag)

		default:
			rule, err := parseRule(entry)
			if err != nil {
				return spec, err
			}
			spec.Rules = append(spec.Rules, rule)
		}
	}

	return spec, nil
}

// parseDive parses what follows a `dive`: an optional `keys … endkeys` block for map keys, then the
// rules for the elements.
func parseDive(spec Spec, rest []string) (Spec, error) {
	if len(rest) > 0 && rest[0] == keysTag {
		// The keys block runs to the first endkeys. Like the validator, a missing endkeys takes the
		// rest of the tag as keys rules.
		end := len(rest)
		for j := 1; j < len(rest); j++ {
			if rest[j] == endKeysTag {
				end = j

				break
			}
		}

		keys, err := parseEntries(rest[1:end])
		if err != nil {
			return spec, err
		}
		spec.Keys = &keys

		if end < len(rest) {
			end++ // skip endkeys
		}
		rest = rest[end:]
	}

	elem, err := parseEntries(rest)
	if err != nil {
		return spec, err
	}
	spec.Elem = &elem

	return spec, nil
}

func parseRule(entry string) (Rule, error) {
	if entry == "" {
		return Rule{}, fmt.Errorf("%w: empty entry", ErrMalformed)
	}

	alternatives := strings.Split(entry, orSeparator)
	if len(alternatives) == 1 {
		return parseValidation(entry)
	}

	or := make([]Rule, 0, len(alternatives))
	for _, alt := range alternatives {
		rule, err := parseValidation(alt)
		if err != nil {
			return Rule{}, err
		}
		or = append(or, rule)
	}

	return Rule{Or: or}, nil
}

func parseValidation(s string) (Rule, error) {
	name, param, hasParam := strings.Cut(s, paramSeparator)
	if name == "" {
		return Rule{}, fmt.Errorf("%w: empty rule name in %q", ErrMalformed, s)
	}

	if hasParam {
		param = strings.ReplaceAll(strings.ReplaceAll(param, escapedComma, ","), escapedPipe, "|")
	}

	return Rule{Name: name, Param: param, HasParam: hasParam}, nil
}
