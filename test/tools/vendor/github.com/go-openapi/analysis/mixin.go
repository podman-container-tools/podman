// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package analysis

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"

	"github.com/go-openapi/spec"
)

// Mixin merges one or more Swagger 2.0 documents into a primary document.
//
// # Argument order and precedence
//
// The first argument is the primary spec, which Mixin modifies in place.
// Subsequent arguments are mixins, listed in decreasing order of priority.
// On any collision, the primary always wins; among mixins, the earliest one
// wins.
//
// Example: given a primary spec with host "a.example.com" and a mixin with
// host "b.example.com", the merged result keeps "a.example.com" (primary
// wins, the mixin value is dropped). Given a primary without a host and a
// mixin with host "b.example.com", the merged result uses "b.example.com"
// (the mixin fills in the empty field on the primary).
//
// # What gets merged
//
// Top-level scalar fields on the primary are filled from the first mixin
// that provides them, but only if the primary's value is the zero value:
//
//   - Info (including the nested Contact and License)
//   - BasePath
//   - Host
//   - ExternalDocs
//
// Map and slice fields are merged entry by entry. This covers:
//
//   - paths, definitions, parameters, responses
//   - securityDefinitions, security, tags
//   - top-level and Info extensions
//
// Duplicate keys (or equal security requirements, or equal tag names) are
// skipped with a warning; warnings are returned as a slice and intended to
// be inspected by the caller (e.g. compared to an expected collision count
// in build scripts).
//
// Schemes, consumes and produces are merged as the union of distinct
// values. Duplicates there are silently dropped, no warning is emitted.
//
// Operation id collisions are auto-resolved by appending "Mixin<N>" to the
// mixin operation id (N is the mixin index), so the merged spec keeps
// unique operation ids. When the resulting id is already taken, a counter is
// added, e.g. "getPetMixin0_1". Operations without an id are left unchanged.
//
// # Notes and limitations
//
// Consider calling [FixEmptyResponseDescriptions] on the modified primary
// if you read responses from storage and they are valid to start with.
//
// No key normalization takes place. Ensure paths, type names, etc. are
// canonical if your downstream tools rely on normalized forms.
//
// YAML anchors (& / *) are resolved by the YAML parser before Mixin sees
// the document, so they are not preserved in the merged output, and they
// cannot be shared across input files. Use $ref for cross-file reuse. See
// https://goswagger.io/go-swagger/faq/faq_swagger/#does-swagger-mixin-preserve-yaml-anchors
//
// The order of paths and definitions in the merged output is alphabetical:
// the underlying spec model stores them as Go maps, which serialize with
// sorted keys. Source-file order is not preserved. See
// https://goswagger.io/go-swagger/faq/faq_swagger/#can-i-control-the-path-or-operation-order-in-swagger-mixin-output
func Mixin(primary *spec.Swagger, mixins ...*spec.Swagger) []string {
	return MixinWithOptions(primary, mixins)
}

// MixinWithOptions is like [Mixin], with options.
//
// Use [WithMixinDiagnostics] to receive a [Diagnostic] for each value dropped or renamed. Diagnostics cover more than the
// returned warnings: they include the conflicts on scalar fields such as host, and the renamed operations.
func MixinWithOptions(primary *spec.Swagger, mixins []*spec.Swagger, opts ...MixinOption) []string {
	skipped := make([]string, 0, len(mixins))
	opIDs := getOpIDs(primary)
	initPrimary(primary)

	var o mixinOptions
	for _, apply := range opts {
		apply(&o)
	}

	mx := &mixer{mixinOptions: o, primary: primary, opIDs: opIDs, owners: make(map[string]string)}

	for i, m := range mixins {
		mx.index, mx.source = i, o.nameOf(i)

		skipped = append(skipped, mx.mergeSwaggerProps(m)...)

		// no warning for duplicates here: we just skip them
		primary.Consumes = mergeDistinct(primary.Consumes, m.Consumes)
		primary.Produces = mergeDistinct(primary.Produces, m.Produces)

		skipped = append(skipped, mx.mergeTags(m)...)

		primary.Schemes = mergeDistinct(primary.Schemes, m.Schemes)

		skipped = append(skipped, mergeEntries(mx, primary.SecurityDefinitions, m.SecurityDefinitions,
			"SecurityDefinitions", "securityDefinitions")...)

		skipped = append(skipped, mx.mergeSecurityRequirements(m)...)

		// assume name collisions represent IDENTICAL type. careful.
		skipped = append(skipped, mergeEntries(mx, primary.Definitions, m.Definitions, "definitions", "definitions")...)

		skipped = append(skipped, mx.mergePaths(m)...)

		// could try to rename on conflict but would have to fix $refs in the mixin. Complain for now
		skipped = append(skipped, mergeEntries(mx, primary.Parameters, m.Parameters, "top level parameters", "parameters")...)
		skipped = append(skipped, mergeEntries(mx, primary.Responses, m.Responses, "top level responses", "responses")...)
	}

	return skipped
}

// getOpIDs extracts all the paths.<path>.operationIds from the given
// spec and returns them as the keys in a map with 'true' values.
func getOpIDs(s *spec.Swagger) map[string]bool {
	rv := make(map[string]bool)
	if s.Paths == nil {
		return rv
	}

	for _, v := range s.Paths.Paths {
		piops := pathItemOps(v)

		for _, op := range piops {
			if op.ID != "" {
				rv[op.ID] = true
			}
		}
	}

	return rv
}

// methodOperation is an operation with its key in a path item, e.g. "get".
type methodOperation struct {
	*spec.Operation

	method string
}

func pathItemOps(p spec.PathItem) []methodOperation {
	ops := []methodOperation{
		{p.Get, "get"},
		{p.Put, "put"},
		{p.Post, "post"},
		{p.Delete, "delete"},
		{p.Head, "head"},
		{p.Options, "options"},
		{p.Patch, "patch"},
	}

	return slices.DeleteFunc(ops, func(op methodOperation) bool { return op.Operation == nil })
}

func (mx *mixer) mergeSecurityRequirements(m *spec.Swagger) (skipped []string) {
	for _, v := range m.Security {
		i := slices.IndexFunc(mx.primary.Security, func(vv map[string][]string) bool { return reflect.DeepEqual(v, vv) })
		if i >= 0 {
			skipped = append(skipped, fmt.Sprintf(
				"Security requirement: '%v' already exists in primary or higher priority mixin, skipping\n", v))
			mx.reportDropped(SeverityWarning, pointerTo("security", strconv.Itoa(i)), mx.primary.Security[i], v)

			continue
		}

		mx.own(pointerTo("security", strconv.Itoa(len(mx.primary.Security))))
		mx.primary.Security = append(mx.primary.Security, v)
	}

	return skipped
}

func (mx *mixer) mergePaths(m *spec.Swagger) (skipped []string) {
	if m.Paths == nil {
		return nil
	}

	mixinOpIDs := getOpIDs(m)

	// sort paths to ensure deterministic operation ids
	for _, k := range slices.Sorted(maps.Keys(m.Paths.Paths)) {
		v := m.Paths.Paths[k]
		location := pointerTo("paths", k)
		if existing, exists := mx.primary.Paths.Paths[k]; exists {
			skipped = append(skipped, fmt.Sprintf(
				"paths entry '%v' already exists in primary or higher priority mixin, skipping\n", k))
			mx.reportDroppedPath(location, existing, v)

			continue
		}

		// Swagger requires that operationIds be
		// unique within a spec. If we find a
		// collision we append "Mixin0" to the
		// operationId we are adding, where 0 is mixin
		// index.  We assume that operationIds with
		// all the provided specs are already unique.
		for _, piop := range pathItemOps(v) {
			if piop.ID == "" {
				// operationId is optional
				continue
			}

			if mx.opIDs[piop.ID] {
				id := uniqueOpID(fmt.Sprintf("%vMixin%v", piop.ID, mx.index), mx.opIDs, mixinOpIDs)
				mx.reportRenamed(location+"/"+piop.method, piop.ID, id)
				piop.ID = id
			}
			mx.opIDs[piop.ID] = true
		}
		mx.primary.Paths.Paths[k] = v
		mx.own(location)
	}

	return skipped
}

// uniqueOpID returns id, or id followed by a counter when the merged spec or the mixin already uses it.
func uniqueOpID(id string, merged, mixin map[string]bool) string {
	unique := id
	for i := 1; merged[unique] || mixin[unique]; i++ {
		unique = fmt.Sprintf("%s_%d", id, i)
	}

	return unique
}

// mergeDistinct appends to primary the values it does not have yet.
func mergeDistinct(primary, m []string) []string {
	for _, v := range m {
		if !slices.Contains(primary, v) {
			primary = append(primary, v)
		}
	}

	return primary
}

// mergeEntries adds the entries of a section of the mixin to the primary spec, and skips the keys that already exist.
//
// Label is the name of this section in the returned warnings, and section its key in the spec.
func mergeEntries[T any](mx *mixer, primary, m map[string]T, label, section string) (skipped []string) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		location := pointerTo(section, k)
		existing, exists := primary[k]
		if !exists {
			primary[k] = m[k]
			mx.own(location)

			continue
		}

		skipped = append(skipped, fmt.Sprintf(
			"%s entry '%v' already exists in primary or higher priority mixin, skipping\n", label, k))
		mx.reportDropped(SeverityWarning, location, existing, m[k])
	}

	return skipped
}

func (mx *mixer) mergeTags(m *spec.Swagger) (skipped []string) {
	for _, v := range m.Tags {
		i := slices.IndexFunc(mx.primary.Tags, func(vv spec.Tag) bool { return v.Name == vv.Name })
		if i >= 0 {
			skipped = append(skipped, fmt.Sprintf(
				"top level tags entry with name '%v' already exists in primary or higher priority mixin, skipping\n",
				v.Name,
			))
			mx.reportDropped(SeverityWarning, pointerTo("tags", strconv.Itoa(i)), mx.primary.Tags[i], v)

			continue
		}

		mx.own(pointerTo("tags", strconv.Itoa(len(mx.primary.Tags))))
		mx.primary.Tags = append(mx.primary.Tags, v)
	}

	return skipped
}

func (mx *mixer) mergeSwaggerProps(m *spec.Swagger) (skipped []string) {
	primary := mx.primary
	primary.Extensions, skipped = mx.mergeExtensions(primary.Extensions, m.Extensions, "", SeverityWarning)

	// merging details in swagger top properties
	mx.mergeString(&primary.Host, m.Host, "/host", SeverityWarning)
	mx.mergeString(&primary.BasePath, m.BasePath, "/basePath", SeverityWarning)

	if primary.Info == nil {
		primary.Info = m.Info
		mx.own("/info")
	} else if m.Info != nil {
		skipped = append(skipped, mx.mergeInfo(primary.Info, m.Info)...)
	}

	if primary.ExternalDocs == nil {
		primary.ExternalDocs = m.ExternalDocs
		mx.own("/externalDocs")
	} else if m.ExternalDocs != nil {
		mx.mergeString(&primary.ExternalDocs.Description, m.ExternalDocs.Description, "/externalDocs/description", SeverityWarning)
		mx.mergeString(&primary.ExternalDocs.URL, m.ExternalDocs.URL, "/externalDocs/url", SeverityWarning)
	}

	return skipped
}

// mergeInfo merges the info section. Conflicts are hints: most specs have their own title and version.
func (mx *mixer) mergeInfo(primary *spec.Info, m *spec.Info) (skipped []string) {
	const severity = SeverityHint

	primary.Extensions, skipped = mx.mergeExtensions(primary.Extensions, m.Extensions, "/info", severity)

	mx.mergeString(&primary.Description, m.Description, "/info/description", severity)
	mx.mergeString(&primary.Title, m.Title, "/info/title", severity)
	mx.mergeString(&primary.TermsOfService, m.TermsOfService, "/info/termsOfService", severity)
	mx.mergeString(&primary.Version, m.Version, "/info/version", severity)

	if primary.Contact == nil {
		primary.Contact = m.Contact
		mx.own("/info/contact")
	} else if m.Contact != nil {
		var sk []string
		primary.Contact.Extensions, sk = mx.mergeExtensions(primary.Contact.Extensions, m.Contact.Extensions, "/info/contact", severity)
		skipped = append(skipped, sk...)

		mx.mergeString(&primary.Contact.Name, m.Contact.Name, "/info/contact/name", severity)
		mx.mergeString(&primary.Contact.URL, m.Contact.URL, "/info/contact/url", severity)
		mx.mergeString(&primary.Contact.Email, m.Contact.Email, "/info/contact/email", severity)
	}

	if primary.License == nil {
		primary.License = m.License
		mx.own("/info/license")
	} else if m.License != nil {
		var sk []string
		primary.License.Extensions, sk = mx.mergeExtensions(primary.License.Extensions, m.License.Extensions, "/info/license", severity)
		skipped = append(skipped, sk...)

		mx.mergeString(&primary.License.Name, m.License.Name, "/info/license/name", severity)
		mx.mergeString(&primary.License.URL, m.License.URL, "/info/license/url", severity)
	}

	return skipped
}

// mergeString fills an empty field of the primary spec. Conflicts are only reported as diagnostics.
func (mx *mixer) mergeString(primary *string, m, location string, severity Severity) {
	switch {
	case m == "" || m == *primary:
		return
	case *primary == "":
		*primary = m
		mx.own(location)
	default:
		mx.reportConflict(severity, location, fmt.Sprintf("value %q", m), fmt.Sprintf("value %q", *primary))
	}
}

// mergeExtensions merges the extensions of the object at the parent location.
func (mx *mixer) mergeExtensions(primary, m spec.Extensions, parent string, severity Severity) (result spec.Extensions, skipped []string) {
	if m == nil {
		return primary, nil
	}

	if primary == nil {
		for k := range m {
			mx.own(parent + pointerTo(k))
		}

		return m, nil
	}

	for _, k := range slices.Sorted(maps.Keys(m)) {
		location := parent + pointerTo(k)
		existing, found := primary[k]
		if !found {
			primary[k] = m[k]
			mx.own(location)

			continue
		}

		skipped = append(skipped, k)
		mx.reportDropped(severity, location, existing, m[k])
	}

	return primary, skipped
}

func initPrimary(primary *spec.Swagger) {
	if primary.SecurityDefinitions == nil {
		primary.SecurityDefinitions = make(map[string]*spec.SecurityScheme)
	}

	if primary.Security == nil {
		primary.Security = make([]map[string][]string, 0, allocSmallMap)
	}

	if primary.Produces == nil {
		primary.Produces = make([]string, 0, allocSmallMap)
	}

	if primary.Consumes == nil {
		primary.Consumes = make([]string, 0, allocSmallMap)
	}

	if primary.Tags == nil {
		primary.Tags = make([]spec.Tag, 0, allocSmallMap)
	}

	if primary.Schemes == nil {
		primary.Schemes = make([]string, 0, allocSmallMap)
	}

	if primary.Paths == nil {
		primary.Paths = &spec.Paths{Paths: make(map[string]spec.PathItem)}
	}

	if primary.Paths.Paths == nil {
		primary.Paths.Paths = make(map[string]spec.PathItem)
	}

	if primary.Definitions == nil {
		primary.Definitions = make(spec.Definitions)
	}

	if primary.Parameters == nil {
		primary.Parameters = make(map[string]spec.Parameter)
	}

	if primary.Responses == nil {
		primary.Responses = make(map[string]spec.Response)
	}
}
