// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loading

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"

	"github.com/go-openapi/swag/yamlutils"
)

// DocLoader loads a document from a path or URL and returns it as JSON.
//
// [JSONDoc] and [YAMLDoc] are DocLoaders.
type DocLoader func(string, ...Option) (json.RawMessage, error)

// DocMatcher tells if a [DocLoader] should load a path or URL, e.g. [JSONMatcher] or [YAMLMatcher].
type DocMatcher func(string) bool

// DocLoaderWithMatch pairs a [DocLoader] with the [DocMatcher] that selects it in a [LoaderChain].
//
// A nil Match matches any path.
type DocLoaderWithMatch struct {
	Fn    DocLoader
	Match DocMatcher
}

// NewDocLoaderWithMatch builds a [DocLoaderWithMatch].
func NewDocLoaderWithMatch(fn DocLoader, matcher DocMatcher) DocLoaderWithMatch {
	return DocLoaderWithMatch{
		Fn:    fn,
		Match: matcher,
	}
}

// LoaderChain links a list of [DocLoaderWithMatch] into a single [DocLoader], preserving order.
//
// The chain tries each loader whose matcher accepts the path, in order, and returns the first
// document loaded without error. Entries with a nil Fn are skipped. The options passed at call
// time are forwarded to the loaders.
//
// When all the matching loaders fail, the chain returns the error of the last one, with one
// exception: when a YAML loader failed with [yamlutils.ErrYAML] and a later loader merely
// returned the same text unchanged, which is not valid JSON, the chain keeps the YAML error:
// it gives the fault and its position.
//
// Combined with [LoaderWithOptions], it composes a self-contained loader, for example a
// YAML/JSON chain where each entry carries its own options.
//
// The returned DocLoader is never nil. When no loader matches, it returns [ErrNoLoader]:
// it fails closed rather than falling back on an unconfined loader.
//
// For example, this chain loads YAML by file extension and JSON otherwise:
//
//	load := loading.LoaderChain(
//		loading.NewDocLoaderWithMatch(loading.YAMLDoc, loading.YAMLMatcher),
//		loading.NewDocLoaderWithMatch(loading.JSONDoc, nil), // catch-all
//	)
func LoaderChain(ldrs ...DocLoaderWithMatch) DocLoader {
	chain := slices.DeleteFunc(slices.Clone(ldrs), func(ldr DocLoaderWithMatch) bool {
		return ldr.Fn == nil
	})

	return func(pth string, opts ...Option) (json.RawMessage, error) {
		return loadChain(chain, pth, opts)
	}
}

func loadChain(chain []DocLoaderWithMatch, pth string, opts []Option) (json.RawMessage, error) {
	if _, err := url.Parse(pth); err != nil {
		return nil, errors.Join(err, ErrLoader)
	}

	var lastErr error = ErrNoLoader // returned when no loader matches
	for _, ldr := range chain {
		if ldr.Match != nil && !ldr.Match(pth) {
			continue
		}

		// try, then move to the next loader on error
		b, err := ldr.Fn(pth, opts...)
		if err == nil {
			if errors.Is(lastErr, yamlutils.ErrYAML) && !json.Valid(b) {
				// The fallback only returned the text that the YAML loader rejected: keep the YAML error,
				// which gives the fault and its position.
				continue
			}

			return b, nil
		}

		lastErr = err
	}

	return nil, lastErr
}

// LoaderWithOptions returns a [DocLoader] that always applies opts.
//
// Use it to bind options to a loader so they apply to every load: for example a custom HTTP
// client or timeout, authentication or custom headers, an embedded or rooted file system.
//
// opts are appended after the options passed at call time, so they take precedence (options are
// last-wins). A confinement option such as [WithRoot] set here can't be loosened by a caller.
func LoaderWithOptions(fn DocLoader, opts ...Option) DocLoader {
	return func(pth string, callOpts ...Option) (json.RawMessage, error) {
		all := make([]Option, 0, len(callOpts)+len(opts))
		all = append(all, callOpts...)
		all = append(all, opts...)

		return fn(pth, all...)
	}
}
