// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package yamlutils

import "github.com/go-openapi/go-yaml/parser"

type (
	// Option tells [BytesToJSON] how to read a YAML document.
	Option func(*options)

	options struct {
		yaml11             bool
		allowDuplicateKeys bool
		noMergeKeys        bool
		strictIndent       bool
	}
)

// WithYAML11 reads plain scalars as YAML 1.1 does: "yes" is true, "010" is 8 and "1:30" is 90.
//
// By default, they are read as YAML 1.2: "yes" and "1:30" are strings, and "010" is 10. A "%YAML" directive
// in the document takes precedence over this option.
//
// Keys are read the same way: a property named y or no converts to "true" or "false", unless it is quoted.
//
// Under YAML 1.1 a "<<" key always merges, so [WithoutMergeKeys] has no effect.
func WithYAML11() Option {
	return func(o *options) {
		o.yaml11 = true
	}
}

// WithStrict rejects what YAML 1.2 rejects.
//
// It stands for [WithoutMergeKeys] and [WithStrictIndent] together, and cancels an earlier [WithAllowDuplicateKeys].
func WithStrict() Option {
	return func(o *options) {
		o.allowDuplicateKeys = false
		o.noMergeKeys = true
		o.strictIndent = true
	}
}

// WithAllowDuplicateKeys accepts a mapping that repeats a key, and keeps the first value.
//
// The other values are lost: when a document has two "definitions" sections, the second one is dropped.
//
// By default, a repeated key returns an error that gives the position of both keys.
func WithAllowDuplicateKeys() Option {
	return func(o *options) {
		o.allowDuplicateKeys = true
	}
}

// WithoutMergeKeys reads "<<" as an ordinary key, as YAML 1.2 does.
//
// By default, "<<: *base" merges the keys of the mapping that base names. A "<<" tagged "!!merge" always merges.
func WithoutMergeKeys() Option {
	return func(o *options) {
		o.noMergeKeys = true
	}
}

// WithStrictIndent returns an error for a quoted string or a flow collection that continues on a line indented no
// further than the key that holds it.
//
// By default, such a line is accepted, as libyaml does.
func WithStrictIndent() Option {
	return func(o *options) {
		o.strictIndent = true
	}
}

// parserOptions returns the parser options that opts stand for.
func parserOptions(opts []Option) []parser.Option {
	var o options
	for _, apply := range opts {
		apply(&o)
	}

	const maxOptions = 4
	parserOpts := make([]parser.Option, 0, maxOptions)
	if o.yaml11 {
		parserOpts = append(parserOpts, parser.WithYAMLVersion(parser.YAML11))
	}
	if o.allowDuplicateKeys {
		parserOpts = append(parserOpts, parser.WithAllowDuplicateMapKey())
	}
	if !o.noMergeKeys {
		parserOpts = append(parserOpts, parser.WithMergeKeys())
	}
	if !o.strictIndent {
		parserOpts = append(parserOpts, parser.WithLaxIndent())
	}

	return parserOpts
}
