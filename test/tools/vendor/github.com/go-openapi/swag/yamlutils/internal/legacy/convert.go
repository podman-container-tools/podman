// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package legacy

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/go-openapi/swag/jsonutils"
	yaml "go.yaml.in/yaml/v3"
)

// YAMLToJSON converts a [yaml.Node], or a document made of Go maps and slices, into JSON bytes.
func YAMLToJSON(value any) (json.RawMessage, error) {
	jm, err := transformData(value, 0)
	if err != nil {
		return nil, err
	}

	b, err := jsonutils.WriteJSON(jm)

	return json.RawMessage(b), err
}

func format(t any) (string, error) {
	switch k := t.(type) {
	case string:
		return k, nil
	case uint:
		return strconv.FormatUint(uint64(k), 10), nil
	case uint8:
		return strconv.FormatUint(uint64(k), 10), nil
	case uint16:
		return strconv.FormatUint(uint64(k), 10), nil
	case uint32:
		return strconv.FormatUint(uint64(k), 10), nil
	case uint64:
		return strconv.FormatUint(k, 10), nil
	case int:
		return strconv.Itoa(k), nil
	case int8:
		return strconv.FormatInt(int64(k), 10), nil
	case int16:
		return strconv.FormatInt(int64(k), 10), nil
	case int32:
		return strconv.FormatInt(int64(k), 10), nil
	case int64:
		return strconv.FormatInt(k, 10), nil
	default:
		return "", fmt.Errorf("unexpected map key type, got: %T: %w", k, ErrYAML)
	}
}

func transformData(input any, depth int) (out any, err error) {
	if depth > defaultMaxNestingDepth {
		return nil, errMaxNestingDepth
	}

	switch in := input.(type) {
	case yaml.Node:
		return newYAMLWalker(&in).node(&in, depth)
	case *yaml.Node:
		return newYAMLWalker(in).node(in, depth)
	case map[any]any:
		o := make(YAMLMapSlice, 0, len(in))
		for ke, va := range in {
			var nmi YAMLMapItem
			if nmi.Key, err = format(ke); err != nil {
				return nil, err
			}

			v, ert := transformData(va, depth+1)
			if ert != nil {
				return nil, ert
			}
			nmi.Value = v
			o = append(o, nmi)
		}
		return o, nil
	case []any:
		len1 := len(in)
		o := make([]any, len1)
		for i := range len1 {
			o[i], err = transformData(in[i], depth+1)
			if err != nil {
				return nil, err
			}
		}
		return o, nil
	}
	return input, nil
}
