// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package genapp

import (
	"maps"
	"slices"
	"sync"

	"github.com/go-openapi/codegen/formatting"
)

// ImportSet gathers the import paths of every file a [GoGenApp] formats.
//
// A generator uses it to print, at the end of a run, the packages the generated code needs:
//
//	var imports genapp.ImportSet
//
//	app, err := genapp.New(
//		genapp.WithTemplates(templates),
//		genapp.WithImportsReporter(imports.Reporter()),
//	)
//
//	// ... render every file, then:
//	fmt.Println(imports.Paths())
//
// The set holds import paths, not modules: "github.com/go-openapi/strfmt" and
// "github.com/go-openapi/strfmt/conv" are two entries. Telling which module a path belongs to takes
// the go command.
//
// A file written unformatted produces no report, so its imports are missing from the set. Under
// [WithSkipFormat] the set stays empty.
//
// The zero value is ready to use. An ImportSet is safe for concurrent use, and must not be copied
// once in use.
type ImportSet struct {
	mu      sync.Mutex
	paths   map[string]struct{}
	inDoubt map[string]struct{}
}

// Reporter returns an [ImportsReporter] that adds each file's imports to the set. Pass it to
// [WithImportsReporter].
//
// It adds the paths of [formatting.ImportsReport.External] and of
// [formatting.ImportsReport.PathsInDoubt].
func (s *ImportSet) Reporter() ImportsReporter {
	return func(_ string, report *formatting.ImportsReport) {
		external := report.External()
		inDoubt := report.PathsInDoubt()

		s.mu.Lock()
		defer s.mu.Unlock()

		if s.paths == nil {
			s.paths = make(map[string]struct{}, len(external))
		}

		for _, record := range external {
			s.paths[record.Path] = struct{}{}
		}

		if len(inDoubt) == 0 {
			return
		}

		if s.inDoubt == nil {
			s.inDoubt = make(map[string]struct{}, len(inDoubt))
		}

		for _, path := range inDoubt {
			s.inDoubt[path] = struct{}{}
		}
	}
}

// Paths returns the import paths the formatted files keep, minus the standard library, sorted. See
// [formatting.ImportsReport.External].
func (s *ImportSet) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Sorted(maps.Keys(s.paths))
}

// InDoubt returns the import paths the formatter kept without knowing which package name they
// declare, sorted. A dot import of the standard library appears here, and not in [ImportSet.Paths].
//
// Pass them to [github.com/go-openapi/codegen/formatting/resolve.Names] to settle them: see
// [WithImportsReporter].
func (s *ImportSet) InDoubt() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Sorted(maps.Keys(s.inDoubt))
}
