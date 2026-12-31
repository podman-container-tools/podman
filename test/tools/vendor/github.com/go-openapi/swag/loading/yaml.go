// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loading

import (
	"encoding/json"
	"path/filepath"

	"github.com/go-openapi/swag/yamlutils"
)

// YAMLMatcher matches yaml for a file loader.
func YAMLMatcher(path string) bool {
	ext := filepath.Ext(path)
	return ext == ".yaml" || ext == ".yml"
}

// YAMLDoc loads a yaml document from either http or a file and converts it to json.
//
// Use [WithYAMLOptions] to change how the document is read. See [yamlutils.BytesToJSON] for the defaults.
//
// With [WithContentNegotiation], a document detected as JSON is returned as it is stored, without conversion.
func YAMLDoc(path string, opts ...Option) (json.RawMessage, error) {
	o := optionsWithDefaults(opts)
	data, contentType, err := o.load(path)
	if err != nil {
		return nil, err
	}

	if o.negotiate && o.detectFormat(path, contentType, FormatYAML) == FormatJSON {
		return json.RawMessage(data), nil
	}

	return yamlutils.BytesToJSON(data, o.yamlOptions...)
}

// YAMLData loads a yaml document from either http or a file.
//
// The document is meant for yamlutils.YAMLToJSON. It holds the JSON that [YAMLDoc] returns.
//
// Deprecated: use [YAMLDoc] instead.
func YAMLData(path string, opts ...Option) (any, error) {
	doc, err := YAMLDoc(path, opts...)
	if err != nil {
		return nil, err
	}

	return doc, nil
}
