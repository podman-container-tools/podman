// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package yaml

import (
	"bytes"
	"encoding/json"
	stderrors "errors"
	"fmt"

	"github.com/go-openapi/go-yaml/codec"
	yamlerrors "github.com/go-openapi/go-yaml/errors"
	"github.com/go-openapi/go-yaml/parser"
)

// errBodyShape is returned for a body whose top-level value is not the mapping or sequence the caller expects.
var errBodyShape = stderrors.New("yaml: unexpected body shape")

// parserOptions are the options every conversion in this package runs with.
//
//   - [parser.WithAllowDuplicateMapKey] accepts a repeated key and keeps its first value: [codec.ToJSON] writes each
//     member as the parse reaches it. Two keys that differ only in type, such as 1 and "1", write one JSON member
//     name and count as one repeat.
//   - [parser.WithYAMLVersion] reads a body that names no version as YAML 1.1, as gopkg.in/yaml.v2 did: "0100" is 64,
//     "yes" and "on" are true, and a bare "<<" is a merge key. A body opened by "%YAML 1.2" resolves as 1.2.
//
// Under 1.1 the resolution applies to keys too: "y:" and "no:" are the keys "true" and "false". Quote such a key.
func parserOptions() []parser.Option {
	return []parser.Option{
		parser.WithAllowDuplicateMapKey(),
		parser.WithYAMLVersion(parser.YAML11),
	}
}

// yamlToJSON converts a YAML body to JSON text, with no Go value in between.
//
// A body with no content, such as one holding only comments, converts to "null". A mapping key is written as text:
// "200:" under responses is the member "200".
func yamlToJSON(body []byte) ([]byte, error) {
	jsonValue, err := codec.ToJSON(body, parserOptions()...)
	if err != nil {
		return nil, wrapError(err)
	}

	return jsonValue, nil
}

// decodeYAMLBody converts body to JSON and unmarshals it into dst with encoding/json. dst may be a struct, a generic
// map, or *any; a number in a generic value is a float64.
//
// An empty body is a no-op: dst is left untouched and the error is nil.
func decodeYAMLBody(body []byte, dst any) error {
	if len(body) == 0 {
		return nil
	}

	jsonValue, err := yamlToJSON(body)
	if err != nil {
		return err
	}

	if err := json.Unmarshal(jsonValue, dst); err != nil {
		return fmt.Errorf("yaml→json: %w", err)
	}

	return nil
}

// jsonShaped converts body to JSON and checks that its top-level value opens with want, '{' or '['.
//
// A body with no content converts to empty, which writes "{}" for a mapping and "null" for a sequence: the shape the
// decode into a map[string]any or a []any gave before.
func jsonShaped(body []byte, want byte) ([]byte, error) {
	jsonValue, err := yamlToJSON(body)
	if err != nil {
		return nil, err
	}

	switch {
	case len(jsonValue) > 0 && jsonValue[0] == want:
		return jsonValue, nil
	case bytes.Equal(jsonValue, []byte("null")):
		if want == '{' {
			return []byte("{}"), nil
		}

		return jsonValue, nil
	default:
		return nil, fmt.Errorf("%w: want %q, got %.20q", errBodyShape, want, jsonValue)
	}
}

// yamlError is a YAML error, prefixed with "yaml:".
//
// Its message holds the line and column, relative to the body, but not the source excerpt go-yaml adds to
// [yamlerrors.Error.Error]: the caller reports the position of the annotation that holds the body.
type yamlError struct {
	err *yamlerrors.Error
}

func (e *yamlError) Error() string { return "yaml: " + e.err.FormatError(false, false) }

func (e *yamlError) Unwrap() error { return e.err }

func wrapError(err error) error {
	if yerr, ok := stderrors.AsType[*yamlerrors.Error](err); ok {
		return &yamlError{err: yerr}
	}

	return fmt.Errorf("yaml: %w", err)
}
