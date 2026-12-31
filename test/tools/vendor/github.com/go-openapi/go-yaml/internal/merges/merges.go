// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package merges holds the order in which every reader applies the "<<" keys of a mapping.
//
// The merge type gives a mapping's own keys precedence over the keys a "<<" brings in, and an earlier source
// precedence over a later one. A source may merge in turn, under the same rule. Reading the own entries first, then
// each source depth first, and keeping the first entry of each key gives that result.
//
// A reader that builds the merged content of each source, and copies it into the mapping above, copies an entry once
// for each link of the chain. [Fold] visits every source once for each "<<" that names it, which is the count that
// [github.com/go-openapi/go-yaml/internal/limits.Merges] bounds.
package merges

// Fold calls read on each source, then on the sources that read returns for it, depth first and in order.
//
// The caller reads the mapping's own entries before it calls Fold. read handles the entries that its source writes
// itself: it keeps those whose key has no entry yet, and returns the sources of the "<<" keys it finds. read may
// return the elements of a sequence as sources too.
//
// Fold stops at the first error, and returns it. It does not detect a source that merges itself.
func Fold[S any](sources []S, read func(S) ([]S, error)) error {
	for _, source := range sources {
		nested, err := read(source)
		if err != nil {
			return err
		}
		if len(nested) == 0 {
			continue
		}
		if err := Fold(nested, read); err != nil {
			return err
		}
	}

	return nil
}
