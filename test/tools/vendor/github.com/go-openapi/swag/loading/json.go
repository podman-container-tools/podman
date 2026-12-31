// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loading

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"

	"github.com/go-openapi/swag/yamlutils"
)

// JSONMatcher matches json for a file loader.
func JSONMatcher(path string) bool {
	ext := filepath.Ext(path)
	return ext == ".json" || ext == ".jsn" || ext == ".jso"
}

// JSONDoc loads a json document from either a file or a remote url.
//
// With [WithContentNegotiation], a document detected as YAML is converted to JSON, like [YAMLDoc] does.
// Without it, the document is returned as it is stored.
func JSONDoc(path string, opts ...Option) (json.RawMessage, error) {
	o := optionsWithDefaults(opts)
	data, contentType, err := o.load(path)
	if err != nil {
		return nil, errors.Join(err, ErrLoader)
	}

	if o.negotiate && o.detectFormat(path, contentType, FormatJSON) == FormatYAML {
		return yamlutils.BytesToJSON(data, o.yamlOptions...)
	}

	return json.RawMessage(data), nil
}

// JSONReader opens a document from either a file or a remote url and returns a reader of its JSON content.
//
// A JSON document is streamed as it is read, as with [ReaderFromFileOrHTTP].
// A YAML document is read in memory and converted to JSON first: YAML can't be converted as a stream.
// [WithYAMLOptions] tells how to read YAML.
//
// The format comes from the file extension (see [FormatFromPath]), and defaults to JSON.
// With [WithContentNegotiation], the Content-Type of a remote document comes first.
//
// The caller must close the reader.
func JSONReader(path string, opts ...Option) (io.ReadCloser, error) {
	o := optionsWithDefaults(opts)
	res, err := o.open(path)
	if err != nil {
		return nil, errors.Join(err, ErrLoader)
	}

	if o.detectFormat(path, res.contentType, FormatJSON) != FormatYAML {
		return res.ReadCloser, nil
	}

	defer closeBody(res)

	// TODO(fredbi): go-yaml can't decode a stream yet, so a YAML document is read in memory here.
	// When go-yaml supports streams, use a streaming version of yamlutils.BytesToJSON instead.
	data, err := io.ReadAll(res)
	if err != nil {
		return nil, errors.Join(err, ErrLoader)
	}

	doc, err := yamlutils.BytesToJSON(data, o.yamlOptions...)
	if err != nil {
		return nil, err
	}

	return io.NopCloser(bytes.NewReader(doc)), nil
}
