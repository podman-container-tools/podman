// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package diff

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-openapi/analysis"
	"github.com/go-openapi/jsonpointer"
)

// Codes of the diagnostics of [SpecDifferences.Diagnostics].
const (
	// CodeBreaking marks a change that breaks compatibility (warning).
	CodeBreaking analysis.Code = "diff.breaking"
	// CodeCompatibilityWarning marks a change that may break compatibility, such as a changed extension, at the info level.
	CodeCompatibilityWarning analysis.Code = "diff.compatibility-warning"
)

// Diagnostics returns a diagnostic for each change that breaks or may break compatibility, sorted by location.
//
// Call it after [SpecDifferences.FilterIgnores] to skip the ignored changes.
//
// The location is the closest object that can be told from the [DifferenceLocation], such as a response or a definition.
// It points into the new spec, or into the old one when the object was deleted. The message has the details.
func (sd SpecDifferences) Diagnostics() []analysis.Diagnostic {
	diagnostics := make([]analysis.Diagnostic, 0, len(sd))
	for _, difference := range sd {
		diagnostic := analysis.Diagnostic{
			Message:  difference.String(),
			Location: difference.pointer(),
		}

		switch difference.Compatibility {
		case Breaking:
			diagnostic.Severity, diagnostic.Code = analysis.SeverityWarning, CodeBreaking
		case Warning:
			diagnostic.Severity, diagnostic.Code = analysis.SeverityInfo, CodeCompatibilityWarning
		case NonBreaking:
			fallthrough
		default:
			continue
		}

		diagnostics = append(diagnostics, diagnostic)
	}

	slices.SortFunc(diagnostics, func(a, b analysis.Diagnostic) int {
		return cmp.Or(
			cmp.Compare(a.Location, b.Location),
			cmp.Compare(a.Message, b.Message),
			cmp.Compare(a.Code, b.Code),
		)
	})

	return slices.Compact(diagnostics)
}

// pointer returns the JSON pointer to the object that changed, or an empty string when it is unknown.
func (sd SpecDifference) pointer() string {
	location := sd.DifferenceLocation
	if location.URL == "" {
		return sd.rootPointer()
	}

	pointer := "/paths/" + jsonpointer.Escape(location.URL)
	if location.Method == "" {
		return pointer
	}
	pointer += "/" + strings.ToLower(location.Method)

	switch location.Response {
	case 0:
		return pointer
	case DefaultResponse:
		return pointer + "/responses/default"
	default:
		return pointer + "/responses/" + strconv.Itoa(location.Response)
	}
}

// rootPointer returns the JSON pointer to an object outside of the paths, from the display names used by [SpecAnalyser].
func (sd SpecDifference) rootPointer() string {
	node := sd.DifferenceLocation.Node
	if node == nil {
		return ""
	}

	child := ""
	if node.ChildNode != nil {
		child = "/" + jsonpointer.Escape(node.ChildNode.Field)
	}

	switch node.Field {
	case "Spec":
		return child
	case "Spec Definitions":
		return "/definitions" + child
	case "Spec Info":
		return "/info" + child
	case "Spec Info.Contact":
		return "/info/contact" + child
	case "Spec Info.License":
		return "/info/license" + child
	case "Spec Tags":
		return "/tags"
	case "Security Definitions":
		return "/securityDefinitions"
	}

	switch sd.Code { // "Spec Metadata"
	case ChangedHostURL:
		return "/host"
	case ChangedBasePath:
		return "/basePath"
	default:
		return ""
	}
}
