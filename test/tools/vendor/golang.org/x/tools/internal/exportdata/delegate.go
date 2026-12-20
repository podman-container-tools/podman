// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build go1.28

// Package exportdata provides a codec for type export data.
//
// When built with go1.28 or later, it delegates to the standard
// library's [exportdata] package; with older toolchains it uses its
// own copy of the implementation (see codec.go).
//
// TODO(adonovan): when go1.28 is the minimum supported toolchain,
// delete the old implementation and replace uses of this package
// by direct uses of go/types/exportdata.
package exportdata

import (
	"go/token"
	"go/types"
	"go/types/exportdata"
)

// EncodeOptions controls the encoding of export data by [Encode].
//
//go:fix inline
type EncodeOptions = exportdata.EncodeOptions

// DecodeOptions controls the decoding of export data by [Decode].
//
//go:fix inline
type DecodeOptions = exportdata.DecodeOptions

// A PackageRef identifies a package mentioned by export data.
//
//go:fix inline
type PackageRef = exportdata.PackageRef

// Encode returns the encoding of pkg.
// See [exportdata.Encode].
//
//go:fix inline
func Encode(fset *token.FileSet, pkg *types.Package, opts EncodeOptions) ([]byte, error) {
	return exportdata.Encode(fset, pkg, opts)
}

// Decode decodes export data for the package with the given path.
// See [exportdata.Decode].
//
//go:fix inline
func Decode(fset *token.FileSet, path string, data []byte, getPackages func([]PackageRef) ([]*types.Package, error), opts DecodeOptions) (*types.Package, error) {
	return exportdata.Decode(fset, path, data, getPackages, opts)
}

// PackagesFromMap returns a getPackages function suitable for
// [Decode] that obtains packages from m.
// See [exportdata.PackagesFromMap].
//
//go:fix inline
func PackagesFromMap(m map[string]*types.Package) func([]PackageRef) ([]*types.Package, error) {
	return exportdata.PackagesFromMap(m)
}
