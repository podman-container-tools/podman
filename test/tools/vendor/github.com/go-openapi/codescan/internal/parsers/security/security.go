// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package security is the sub-parser for the `Security:` block body that appears under `swagger:meta`, `swagger:route`
// and `swagger:operation`.
//
// The body is parsed as genuine YAML — the same path `securityDefinitions` already takes — and normalised into the
// OpenAPI 2.0 shape `[]map[string][]string`: an array of Security Requirement Objects.
//
// Supported forms (all idiomatic YAML):
//
//	# array of requirement objects — scopes flow- or block-style
//	- petstore_auth: [write:pets, read:pets]
//	- api_key: []
//
//	# multiple keys in one item → AND (all required); items → OR
//	- petstore_auth: [read:pets]
//	  api_key: []
//
//	# bare-name shorthand → empty scopes (a go-swagger convenience)
//	- petstore_auth
//	- api_key
//
//	security: [petstore_auth, api_key]   # flow form of the shorthand
//	security: []                          # explicit opt-out (see below)
//
// An explicit empty sequence (`[]`) is distinct from an absent block: it is the OAS 2.0 idiom for opting OUT of
// security and returns a non-nil empty list, so the spec marshals `"security": []` (overriding any global requirement)
// rather than omitting the key. go-swagger#2479.
//
// Legacy form (preserved, NOT idiomatic YAML): a bare top-level mapping with one scheme per line is read as a list of
// single-scheme requirements (OR), and a scalar scope value is comma-split:
//
//	api_key:
//	oauth: read, write   # → {oauth: [read, write]}
//
// Note this is the one shape whose meaning diverges from YAML — a YAML mapping is a single object (AND).
// It is kept working for back-compat; new specs should use the sequence form above.
package security

import (
	"fmt"
	"strings"

	yamlparser "github.com/go-openapi/codescan/internal/parsers/yaml"
	"github.com/go-openapi/go-yaml/codec"
)

// Requirement is one Security Requirement Object: a map from scheme name to its scope list.
//
// Multiple keys in one Requirement are AND-combined; multiple Requirements in the returned slice are OR-combined.
type Requirement = map[string][]string

// Parse decodes a `Security:` block body into its requirement list.
//
// An empty body returns nil (block absent → inherit); an explicit empty YAML sequence returns a non-nil empty list
// (opt-out).
// Malformed YAML returns nil rather than failing the whole scan.
func Parse(body string) []Requirement {
	if strings.TrimSpace(body) == "" {
		return nil
	}

	// Dedent (and expand leading tabs) so the godoc-preserved indentation becomes YAML-legal, exactly as the
	// securityDefinitions / Tags bodies do.
	normalised := strings.Join(yamlparser.RemoveIndent(strings.Split(body, "\n")), "\n")

	root, err := yamlparser.ParseOrdered(normalised)
	if err != nil {
		return nil
	}

	return fromRoot(root)
}

// fromRoot dispatches on the top-level YAML value shape.
func fromRoot(root any) []Requirement {
	switch root := root.(type) {
	case []any:
		// Canonical OpenAPI: a list of requirement objects (plus the bare-name shorthand).
		// An empty list is the explicit opt-out, so the non-nil empty slice is intentional.
		result := make([]Requirement, 0, len(root))
		for _, item := range root {
			if req := requirementFromItem(item); req != nil {
				result = append(result, req)
			}
		}
		return result
	case codec.MapSlice:
		// Legacy shorthand: one single-scheme requirement per top-level key (OR).
		return legacyMapping(root)
	default:
		// A single bare scheme name with no scopes.
		if name, ok := scalarText(root); ok && name != "" {
			return []Requirement{{name: []string{}}}
		}
		return nil
	}
}

// requirementFromItem builds one Requirement from a sequence item: either a mapping (one or more AND-combined schemes)
// or a bare scalar scheme name.
func requirementFromItem(item any) Requirement {
	if mapping, ok := item.(codec.MapSlice); ok {
		req := Requirement{}
		for key, value := range mapping.All() {
			name, _ := scalarText(key)
			if name == "" {
				continue
			}
			req[name] = coerceScopes(value)
		}
		if len(req) == 0 {
			return nil
		}
		return req
	}

	name, ok := scalarText(item)
	if !ok || name == "" {
		return nil
	}
	return Requirement{name: []string{}}
}

// legacyMapping turns a bare top-level mapping into one single-scheme requirement per key, in document order (OR
// semantics).
func legacyMapping(mapping codec.MapSlice) []Requirement {
	var result []Requirement
	for key, value := range mapping.All() {
		name, _ := scalarText(key)
		if name == "" {
			continue
		}
		result = append(result, Requirement{name: coerceScopes(value)})
	}
	return result
}

// coerceScopes extracts the scope list from a requirement value: a YAML sequence (flow or block) yields its scalar
// items; a scalar value is treated as the legacy comma-separated list; null/empty yields no scopes.
//
// The result is always non-nil so an empty scope list marshals as `[]`.
func coerceScopes(value any) []string {
	scopes := []string{}
	if items, ok := value.([]any); ok {
		for _, item := range items {
			if v, _ := scalarText(item); v != "" {
				scopes = append(scopes, v)
			}
		}
		return scopes
	}

	text, _ := scalarText(value)
	for part := range strings.SplitSeq(text, ",") {
		if v := strings.TrimSpace(part); v != "" {
			scopes = append(scopes, v)
		}
	}
	return scopes
}

// scalarText returns a decoded scalar as trimmed text, and false for a sequence or a mapping. A null is the empty text.
func scalarText(value any) (string, bool) {
	switch value := value.(type) {
	case nil:
		return "", true
	case string:
		return strings.TrimSpace(value), true
	case []any, codec.MapSlice:
		return "", false
	default:
		return fmt.Sprint(value), true
	}
}
