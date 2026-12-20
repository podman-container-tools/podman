// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package yamlutils

import (
	yamlerrors "github.com/go-openapi/go-yaml/errors"
	"github.com/go-openapi/swag/yamlutils/internal/legacy"
)

// ErrYAML is an error raised by YAML utilities.
const ErrYAML = legacy.ErrYAML

// conversionError wraps an error from go-yaml with [ErrYAML].
//
// An error from go-yaml draws the lines of the document around the fault. The document may hold secrets, or come from
// a path chosen by someone else, so this message leaves these lines out.
type conversionError struct {
	err error
}

func (e conversionError) Error() string {
	const colored, withSource = false, false

	return yamlerrors.FormatError(e.err, colored, withSource) + ": " + ErrYAML.Error()
}

func (e conversionError) Unwrap() []error {
	return []error{e.err, ErrYAML}
}
