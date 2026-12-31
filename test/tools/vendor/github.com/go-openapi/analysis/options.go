// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package analysis

import "github.com/go-openapi/swag/mangling"

// Option configures the behavior of a new [Spec] analyzer.
type Option func(*analyzerOptions)

type analyzerOptions struct{}

// WithManglerOptions has no effect.
//
// Deprecated: [Spec] no longer builds Go identifiers. It identifies a parameter by its location and its name in the
// specification.
func WithManglerOptions(_ ...mangling.Option) Option {
	return func(_ *analyzerOptions) {}
}
