package internal

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/onsi/ginkgo/v2/internal/focusfailures"
	"github.com/onsi/ginkgo/v2/types"
)

// ApplyFocusFailuresToSpecs skips every spec that is not a recorded failure.  It only ever adds skips, so it narrows
// whatever ApplyFocusToSpecs selected.  It returns the messages to show the user.
func ApplyFocusFailuresToSpecs(specs Specs, focusFailures *focusfailures.Suite) (Specs, []string) {
	if focusFailures == nil {
		return specs, nil
	}
	if focusFailures.WholeSuite != "" {
		return specs, []string{focusFailures.WholeSuite}
	}

	messages := []string{}
	// an empty failure set focuses nothing, rather than everything
	if len(focusFailures.Failures) == 0 {
		messages = append(messages, fmt.Sprintf("--focus-failures: no failures recorded for suite \"%s\" in %s", focusFailures.SuiteName, focusFailures.ReportPath))
	}

	specsByText := map[string][]int{}
	for i, spec := range specs {
		key := textKey(spec.Nodes.WithType(types.NodeTypeContainer).Texts(), spec.FirstNodeWithType(types.NodeTypeIt).Text)
		specsByText[key] = append(specsByText[key], i)
	}

	selected := map[int]bool{}
	warned := map[string]bool{}
	for _, failure := range focusFailures.Failures {
		report := failure.SpecReport
		candidates := specsByText[textKey(report.ContainerHierarchyTexts, report.LeafNodeText)]
		matched := []int{}
		for _, i := range candidates {
			if sameLocation(report.LeafNodeLocation, failure.SuitePath, specs[i].FirstNodeWithType(types.NodeTypeIt).CodeLocation, focusFailures.SuitePath) {
				matched = append(matched, i)
			}
		}
		// when the line moved, the text alone is enough - but only if no other spec in the suite shares it
		if len(matched) == 0 && len(candidates) == 1 {
			matched = candidates
		}
		if len(matched) == 0 {
			warning := fmt.Sprintf("--focus-failures: no spec in suite \"%s\" matches the recorded failure \"%s\" at %s, so it was not rerun", focusFailures.SuiteName, report.FullText(), report.LeafNodeLocation)
			if len(candidates) > 1 {
				warning = fmt.Sprintf("--focus-failures: the recorded failure \"%s\" at %s matches several specs in suite \"%s\" by text, so it was not rerun because the choice is ambiguous", report.FullText(), report.LeafNodeLocation, focusFailures.SuiteName)
			}
			if !warned[warning] {
				warned[warning] = true
				messages = append(messages, warning)
			}
		}
		for _, i := range matched {
			selected[i] = true
		}
	}

	processedSpecs := make(Specs, len(specs))
	for i, spec := range specs {
		spec.Skip = spec.Skip || !selected[i]
		processedSpecs[i] = spec
	}
	return processedSpecs, messages
}

func textKey(containerTexts []string, leafText string) string {
	return strings.Join(append(append([]string{}, containerTexts...), leafText), "\x00")
}

func sameLocation(recorded types.CodeLocation, recordedSuitePath string, current types.CodeLocation, currentSuitePath string) bool {
	if recorded.LineNumber != current.LineNumber {
		return false
	}
	if filepath.Clean(recorded.FileName) == filepath.Clean(current.FileName) {
		return true
	}
	if recordedSuitePath == "" || currentSuitePath == "" {
		return false
	}
	recordedRel, err := filepath.Rel(recordedSuitePath, recorded.FileName)
	if err != nil {
		return false
	}
	currentRel, err := filepath.Rel(currentSuitePath, current.FileName)
	return err == nil && recordedRel == currentRel
}
