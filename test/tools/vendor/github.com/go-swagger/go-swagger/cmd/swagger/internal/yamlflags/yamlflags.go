// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package yamlflags provides the command line flags that set how a command reads YAML specs.
package yamlflags

import (
	"github.com/go-openapi/loads"
	"github.com/go-openapi/swag/loading"
	"github.com/go-openapi/swag/yamlutils"
)

// Flags are the YAML flags shared by the commands that load a spec.
//
// By default, a spec is read as YAML 1.2, and a mapping that repeats a key is an error.
type Flags struct {
	AllowDuplicateKeys bool `description:"accept a YAML mapping that repeats a key, and keep the first value" long:"allow-duplicate-keys"`
	YAML11             bool `description:"read YAML as version 1.1: yes is true, 010 is 8"                    long:"yaml11"`
}

// DocLoader returns a loader of YAML and JSON documents that applies the flags to every YAML document.
//
// Pass it to the functions that resolve a $ref, so that they read the other documents like the root one.
func (f Flags) DocLoader() loads.DocLoader {
	yamlDoc := loads.LoaderWithOptions(loading.YAMLDoc, loading.WithYAMLOptions(f.YAMLOptions()...))

	return loads.LoaderChain(
		loads.NewDocLoaderWithMatch(yamlDoc, loading.YAMLMatcher),
		loads.NewDocLoaderWithMatch(loads.JSONDoc, nil), // any other extension
	)
}

// Spec loads the spec at path with [Flags.DocLoader].
func (f Flags) Spec(path string) (*loads.Document, error) {
	return loads.Spec(path, f.LoaderOptions(f.DocLoader())...)
}

// LoaderOptions returns the options that load a spec with ldr and the flags.
//
// [loads.Spec] itself parses a YAML document that has no YAML extension, so it needs the flags besides the loader.
func (f Flags) LoaderOptions(ldr loads.DocLoader) []loads.LoaderOption {
	return []loads.LoaderOption{
		loads.WithDocLoader(ldr),
		loads.WithLoadingOptions(loading.WithYAMLOptions(f.YAMLOptions()...)),
	}
}

// YAMLOptions returns the parser options that the flags stand for.
func (f Flags) YAMLOptions() []yamlutils.Option {
	const maxOptions = 2
	opts := make([]yamlutils.Option, 0, maxOptions)
	if f.AllowDuplicateKeys {
		opts = append(opts, yamlutils.WithAllowDuplicateKeys())
	}
	if f.YAML11 {
		opts = append(opts, yamlutils.WithYAML11())
	}

	return opts
}
