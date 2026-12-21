// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package analysis

import (
	"fmt"
	"path"
	"reflect"
	"slices"
	"strings"

	"github.com/go-openapi/spec"
)

// MixinOption is an option of [MixinWithOptions].
type MixinOption func(*mixinOptions)

type mixinOptions struct {
	onDiagnostic func(Diagnostic)
	names        []string
}

// WithMixinDiagnostics sets a callback to receive a [Diagnostic] for each value of a mixin dropped or renamed: see the
// CodeMixin codes.
//
// [MixinWithOptions] calls it in a stable order, during the merge.
func WithMixinDiagnostics(callback func(Diagnostic)) MixinOption {
	return func(o *mixinOptions) {
		o.onDiagnostic = callback
	}
}

// WithMixinNames sets the names of the mixins to use in diagnostics, e.g. their file names, in the order of the mixins.
//
// A mixin without a name is called "mixin 0", with the same index as in a renamed operationId, e.g. "getPetMixin0".
func WithMixinNames(names ...string) MixinOption {
	return func(o *mixinOptions) {
		o.names = names
	}
}

func (o mixinOptions) nameOf(index int) string {
	if index < len(o.names) && o.names[index] != "" {
		return o.names[index]
	}

	return fmt.Sprintf("mixin %d", index)
}

// mixer holds the state of a merge.
type mixer struct {
	mixinOptions

	primary *spec.Swagger
	opIDs   map[string]bool // operation ids of the merged spec

	index  int               // index of the current mixin
	source string            // name of the current mixin
	owners map[string]string // names of the mixins by JSON pointer to the values they added
}

// own records that the value at location comes from the current mixin.
func (mx *mixer) own(location string) {
	if mx.onDiagnostic != nil {
		mx.owners[location] = mx.source
	}
}

// ownerOf returns the name of the spec that provides the value at location.
func (mx *mixer) ownerOf(location string) string {
	for ; location != "/"; location = path.Dir(location) {
		if owner, ok := mx.owners[location]; ok {
			return owner
		}
	}

	return "the primary spec"
}

// reportConflict reports that a value from the current mixin is dropped in favor of the value kept, which is different.
func (mx *mixer) reportConflict(severity Severity, location, dropped, kept string) {
	if mx.onDiagnostic == nil {
		return
	}

	mx.onDiagnostic(Diagnostic{
		Severity: severity,
		Code:     CodeMixinConflict,
		Location: location,
		Message:  fmt.Sprintf("dropped the %s from %s: kept the different %s from %s", dropped, mx.source, kept, mx.ownerOf(location)),
	})
}

// reportDropped reports that an entry from the current mixin is dropped.
//
// The severity applies when both values are different.
func (mx *mixer) reportDropped(severity Severity, location string, kept, dropped any) {
	if mx.onDiagnostic == nil {
		return
	}

	if !reflect.DeepEqual(kept, dropped) {
		mx.reportConflict(severity, location, "entry", "entry")

		return
	}

	mx.onDiagnostic(Diagnostic{
		Severity: SeverityHint,
		Code:     CodeMixinDuplicate,
		Location: location,
		Message:  fmt.Sprintf("dropped the entry from %s: it is the same as in %s", mx.source, mx.ownerOf(location)),
	})
}

// reportDroppedPath reports that a path from the current mixin is dropped, with the operations that only this mixin has.
func (mx *mixer) reportDroppedPath(location string, kept, dropped spec.PathItem) {
	if mx.onDiagnostic == nil {
		return
	}

	keptOps := pathItemOps(kept)
	var lost []string
	for _, op := range pathItemOps(dropped) {
		if !slices.ContainsFunc(keptOps, func(k methodOperation) bool { return k.method == op.method }) {
			lost = append(lost, strings.ToUpper(op.method))
		}
	}

	if len(lost) == 0 {
		mx.reportDropped(SeverityWarning, location, kept, dropped)

		return
	}

	mx.reportConflict(SeverityWarning, location, "path (the only one with "+strings.Join(lost, ", ")+")", "path")
}

// reportRenamed reports that an operation from the current mixin has a new operationId.
func (mx *mixer) reportRenamed(location, from, to string) {
	if mx.onDiagnostic == nil {
		return
	}

	mx.onDiagnostic(Diagnostic{
		Severity: SeverityWarning,
		Code:     CodeMixinOperationRenamed,
		Location: location,
		Message:  fmt.Sprintf("renamed operationId %q from %s to %q: another operation has this id", from, mx.source, to),
	})
}
