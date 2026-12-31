// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loading

type loadingError string

const (
	// ErrLoader is an error raised by the file loader utility
	ErrLoader loadingError = "loader error"

	// ErrNoLoader is returned by a [LoaderChain] when no loader matches the path.
	ErrNoLoader loadingError = "no loader matched"
)

func (e loadingError) Error() string {
	return string(e)
}
