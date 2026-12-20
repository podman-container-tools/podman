// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package yamlutils

import "github.com/go-openapi/swag/yamlutils/internal/legacy"

// YAMLMapSlice represents a YAML object, with the order of keys maintained.
//
// It is similar to [github.com/go-openapi/swag/jsonutils.JSONMapSlice],
// and also knows how to marshal and unmarshal YAML with go.yaml.in/yaml/v3.
//
// It behaves like an ordered map, but keys can't be accessed in constant time.
//
// Deprecated: use [github.com/go-openapi/go-yaml/codec.MapSlice] instead.
// Decode it with [github.com/go-openapi/go-yaml/codec.Unmarshal] or [github.com/go-openapi/go-yaml/codec.Decoder.Decode],
// and pass [github.com/go-openapi/go-yaml/codec.UseOrderedMap] to keep the order of nested objects.
// Pass [github.com/go-openapi/go-yaml/codec.UseStringKeys] to read every key as a string.
type YAMLMapSlice = legacy.YAMLMapSlice

// YAMLMapItem represents the value of a key in a YAML object held by [YAMLMapSlice].
//
// It is the same type as [github.com/go-openapi/swag/jsonutils.JSONMapItem], with the same limitation:
// do not marshal or unmarshal this type outside of a [YAMLMapSlice].
//
// Deprecated: use [github.com/go-openapi/go-yaml/codec.MapItem] instead.
type YAMLMapItem = legacy.YAMLMapItem
