// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loads

import (
	"encoding/json"
	"slices"

	"github.com/go-openapi/spec"
	"github.com/go-openapi/swag/loading"
)

// Default chain of loaders, defined at the package level.
//
// By default this matches json and yaml documents.
//
// May be altered with [AddLoader] or [SetLoaders].
var (
	loaders       []DocLoaderWithMatch
	defaultLoader *loader
)

func init() {
	setDefaultLoaders(defaultLoaders())
}

// defaultLoaders returns the built-in loader chain: a YAML matcher first, with a JSON loader as
// the catch-all fallback.
func defaultLoaders() []DocLoaderWithMatch {
	return []DocLoaderWithMatch{
		NewDocLoaderWithMatch(loading.YAMLDoc, loading.YAMLMatcher),
		NewDocLoaderWithMatch(JSONDoc, nil),
	}
}

// setDefaultLoaders sets the package-level chain, and points [github.com/go-openapi/spec.PathLoader] at it.
func setDefaultLoaders(ldrs []DocLoaderWithMatch) {
	loaders = ldrs
	defaultLoader = &loader{chain: LoaderChain(ldrs...)}

	// sets the global default loader for go-openapi/spec
	spec.PathLoader = defaultLoader.Load
}

// LoaderChain links a list of [DocLoaderWithMatch] into a single [DocLoader], preserving order.
// Entries with a nil Fn are skipped. Loading options passed at call time are forwarded to the
// matched loader.
//
// Combined with [LoaderWithOptions], it composes a self-contained loader (for example a
// format-dispatching YAML/JSON chain, each entry carrying its own options) that a caller can inject
// through [WithDocLoader] instead of relying on the package-level global loaders.
//
// The returned DocLoader is never nil: when no usable loader is provided, it yields [ErrNoLoader]
// on every call. This fails closed rather than returning nil (which every caller would have to
// guard against, at the risk of a nil-func panic) or silently falling back to an unconfined
// loader.
//
// It wraps [loading.LoaderChain], and marks its errors with [ErrLoads].
func LoaderChain(ldrs ...DocLoaderWithMatch) DocLoader {
	chain := loading.LoaderChain(ldrs...)

	return func(pth string, opts ...loading.Option) (json.RawMessage, error) {
		b, err := chain(pth, opts...)

		return b, errLoads(err)
	}
}

// DocLoader represents a doc loader type.
//
// It is an alias for [loading.DocLoader].
type DocLoader = loading.DocLoader

// LoaderWithOptions returns a [DocLoader] that always applies opts.
//
// Use it to bind a set of [loading.Option] to a loader so they apply to every load — for example a
// custom HTTP client or timeout, authentication or custom headers, an embedded or rooted file
// system, or a remote-address restriction. This is the building block for a document loader that
// carries its own options, avoiding reliance on the package-level global loaders.
//
// opts are appended after any options passed at call time, so they take precedence (loading
// options are last-wins). This also makes confinement options (e.g. [loading.WithRoot]) win over
// any caller-supplied options.
//
// It is the same as [loading.LoaderWithOptions].
func LoaderWithOptions(fn DocLoader, opts ...loading.Option) DocLoader {
	return loading.LoaderWithOptions(fn, opts...)
}

// DocMatcher represents a predicate to check if a loader matches.
//
// It is an alias for [loading.DocMatcher].
type DocMatcher = loading.DocMatcher

// DocLoaderWithMatch describes a loading function for a given extension match.
//
// It is an alias for [loading.DocLoaderWithMatch].
type DocLoaderWithMatch = loading.DocLoaderWithMatch

// NewDocLoaderWithMatch builds a [DocLoaderWithMatch] to be used in load options.
func NewDocLoaderWithMatch(fn DocLoader, matcher DocMatcher) DocLoaderWithMatch {
	return loading.NewDocLoaderWithMatch(fn, matcher)
}

// loader is a chain of loaders, with the loading options to pass them.
type loader struct {
	chain          DocLoader
	loadingOptions []loading.Option
}

// Load the raw document from path.
func (l *loader) Load(path string) (json.RawMessage, error) {
	return l.chain(path, l.loadingOptions...)
}

// JSONDoc loads a json document from either a file or a remote URL.
//
// See [loading.Option] for available options (e.g. configuring authentication,
// headers or using embedded file system resources).
func JSONDoc(path string, opts ...loading.Option) (json.RawMessage, error) {
	data, err := loading.LoadFromFileOrHTTP(path, opts...)
	if err != nil {
		return nil, errLoads(err)
	}
	return json.RawMessage(data), nil
}

// AddLoader for a document, executed before other previously set loaders.
//
// This sets the configuration at the package level.
//
// # Concurrency
//
// This function updates the default loader used by [github.com/go-openapi/spec].
// Since this sets package level globals, you shouldn't call this concurrently.
//
// # Security
//
// AddLoader only *prepends* to the default chain: the previous loaders — including the
// unconfined JSON fallback — remain reachable, both here and via cross-package "$ref"
// resolution. It is therefore the wrong tool for hardening the global default. To replace the
// chain entirely (leaving no unconfined fallback) use [SetLoaders], or [SetRestrictedLoaders]
// for a one-call confined setup. For a single load, prefer a confined per-call loader via
// [WithLoadingOptions] or [WithDocLoaderMatches]. A custom loader registered here only honors
// the protections if its loading function applies the [github.com/go-openapi/swag/loading]
// options it is given. See the package documentation on Security.
func AddLoader(predicate DocMatcher, load DocLoader) {
	setDefaultLoaders(append([]DocLoaderWithMatch{NewDocLoaderWithMatch(load, predicate)}, loaders...))
}

// SetLoaders replaces the package-level default loader chain with the given loaders, tried in
// order, and re-points [github.com/go-openapi/spec.PathLoader] at it.
//
// Unlike [AddLoader], nothing of the previous default survives — so when the replacement is
// confined, no unconfined fallback remains for any caller relying on the global default
// (including cross-package "$ref" resolution). An entry with a nil Match is a catch-all; you
// are responsible for providing a suitable fallback. Calling SetLoaders with no usable loader
// restores the built-in default (a YAML matcher with a JSON fallback).
//
// # Concurrency
//
// This sets package-level globals and the [github.com/go-openapi/spec] global loader. It is
// not safe to call concurrently with other loads or with [AddLoader]; configure it once at
// startup, before serving.
//
// # Security
//
// This is the way to harden the global default in one place. For a ready-made confined setup,
// see [SetRestrictedLoaders]. As with [AddLoader], a custom loader only honors the protections
// if its loading function applies the [github.com/go-openapi/swag/loading] options it is given.
// See the package documentation on Security.
func SetLoaders(ldrs ...DocLoaderWithMatch) {
	if !slices.ContainsFunc(ldrs, func(ldr DocLoaderWithMatch) bool { return ldr.Fn != nil }) {
		setDefaultLoaders(defaultLoaders())

		return
	}

	setDefaultLoaders(slices.Clone(ldrs))
}
