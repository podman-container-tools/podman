// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package yamlutils

import (
	"encoding/json"
	"fmt"

	"github.com/go-openapi/go-yaml/codec"
	"github.com/go-openapi/swag/yamlutils/internal/legacy"
)

// BytesToJSON converts a YAML document to the JSON that holds the same values, in the same order.
//
// The root of the document must be an object. For a stream of several documents, BytesToJSON converts the first,
// and returns an error if another one is not valid YAML.
//
// By default, BytesToJSON reads YAML 1.2. It returns an error for a mapping that repeats a key:
// use [WithAllowDuplicateKeys] to keep the first value.
//
// It is as lenient as go.yaml.in/yaml/v3 on two other points:
//
//   - a "<<" key merges the mappings it names: use [WithoutMergeKeys] to keep it as an ordinary key;
//   - a quoted string or a flow collection may continue on a line that is not indented: use [WithStrictIndent] to
//     reject it.
//
// Use [WithStrict] to reject both, and [WithYAML11] to read "yes" as true and "010" as 8.
//
// Numbers keep their digits, whatever their size. A key that is not a string is named by its value, so "1.10: a"
// converts to {"1.1":"a"}: quote such a key to keep its text.
//
// BytesToJSON returns an error for a value that JSON cannot write, such as .inf or a collection used as a key,
// and for a document whose aliases expand to far more than it holds. The source must be UTF-8.
//
// The errors wrap [ErrYAML]. Their message gives the line and the column, and quotes no line of the document.
func BytesToJSON(data []byte, opts ...Option) (json.RawMessage, error) {
	out, err := codec.ToJSON(data, parserOptions(opts)...)
	if err != nil {
		return nil, conversionError{err: err}
	}
	if len(out) == 0 || out[0] != '{' {
		return nil, fmt.Errorf("only YAML documents that are objects are supported: %w", ErrYAML)
	}

	return out, nil
}

// BytesToYAMLDoc converts a byte slice into a YAML document.
//
// This function only supports root documents that are objects.
//
// The document is a [json.RawMessage] with the JSON that [BytesToJSON] returns, and no longer a pointer to a yaml.Node.
// Pass it to [YAMLToJSON], or assert its type to pass it to [json.Unmarshal].
//
// BytesToYAMLDoc returns the conversion errors that [YAMLToJSON] used to return.
//
// Deprecated: use [BytesToJSON] instead, which converts the document in one call.
func BytesToYAMLDoc(data []byte) (any, error) {
	doc, err := BytesToJSON(data)
	if err != nil {
		return nil, err
	}

	return doc, nil
}

// YAMLToJSON converts a YAML document into JSON bytes.
//
// The document comes from [BytesToYAMLDoc], and is returned as is.
//
// YAMLToJSON still converts a yaml.Node of go.yaml.in/yaml/v3, and Go maps and slices.
// It will become a no-op in a forthcoming release, and no longer convert these.
//
// Deprecated: use [BytesToJSON] instead, which converts the document in one call.
func YAMLToJSON(value any) (json.RawMessage, error) {
	if doc, isJSON := value.(json.RawMessage); isJSON {
		return doc, nil
	}

	return legacy.YAMLToJSON(value)
}
