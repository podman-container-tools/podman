// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package legacy holds the code of yamlutils that still depends on go.yaml.in/yaml/v3.
//
//   - [YAMLToJSON] converts a yaml.Node, or Go maps and slices
//   - [YAMLMapSlice] reads and writes YAML objects with the order of keys maintained
//
// The package is temporary: remove it, and the dependency, once yamlutils needs neither.
// [ErrYAML] then goes back to yamlutils, which exports it from here.
package legacy
