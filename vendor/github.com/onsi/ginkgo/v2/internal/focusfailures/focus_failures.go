package focusfailures

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/onsi/ginkgo/v2/types"
)

type Suite struct {
	ReportPath string
	SuitePath  string
	SuiteName  string

	// WholeSuite, when set, is the message explaining why every spec in the suite counts as a failure.
	WholeSuite string

	Failures []Failure
}

type Failure struct {
	SuitePath  string
	SpecReport types.SpecReport
}

func ReadReport(path string) ([]types.Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, types.GinkgoError{
			Heading: "--focus-failures could not read its report",
			Message: fmt.Sprintf("Ginkgo could not read %s: %s.  Pass --focus-failures the JSON report written by an earlier run with --json-report.", path, unwrapPathError(err)),
			DocLink: "rerunning-failed-specs",
		}
	}
	reports := []types.Report{}
	if err := json.Unmarshal(data, &reports); err != nil {
		return nil, types.GinkgoError{
			Heading: "--focus-failures could not parse its report",
			Message: fmt.Sprintf("%s is not a Ginkgo JSON report: %s.  Pass --focus-failures the JSON report written by an earlier run with --json-report.", path, err.Error()),
			DocLink: "rerunning-failed-specs",
		}
	}
	return reports, nil
}

func unwrapPathError(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return pathErr.Err
	}
	return err
}

// Load returns nil when reportPath is empty.
func Load(reportPath string, suitePath string, suiteDescription string) (*Suite, error) {
	if reportPath == "" {
		return nil, nil
	}
	reports, err := ReadReport(reportPath)
	if err != nil {
		return nil, err
	}
	suite := ForSuite(reports, reportPath, suitePath, suiteDescription)
	return &suite, nil
}

func ForSuite(reports []types.Report, reportPath string, suitePath string, suiteDescription string) Suite {
	suiteName := suiteDescription
	if suiteName == "" {
		suiteName = suitePath
	}
	suite := Suite{ReportPath: reportPath, SuitePath: suitePath, SuiteName: suiteName}
	for _, report := range reportsForSuite(reports, reportPath, suitePath, suiteDescription) {
		if !report.SuiteSucceeded && len(report.SpecReports) == 0 && suite.WholeSuite == "" {
			suite.WholeSuite = fmt.Sprintf("--focus-failures: suite \"%s\" did not run in %s%s, so every spec in it counts as a failure", suiteName, reportPath, summarizeReasons(report.SpecialSuiteFailureReasons))
		}
		for _, specReport := range report.SpecReports {
			if !specReport.State.Is(types.SpecStateFailureStates) {
				continue
			}
			if specReport.LeafNodeType.Is(types.NodeTypesForSuiteLevelNodes) {
				if suite.WholeSuite == "" {
					suite.WholeSuite = fmt.Sprintf("--focus-failures: %s failed for suite \"%s\" in %s, so every spec in it counts as a failure", specReport.LeafNodeType, suiteName, reportPath)
				}
				continue
			}
			suite.Failures = append(suite.Failures, Failure{SuitePath: report.SuitePath, SpecReport: specReport})
		}
	}
	return suite
}

// summarizeReasons keeps each reason's first line: a compilation error's reason runs on to the compiler's output.
func summarizeReasons(reasons []string) string {
	summaries := []string{}
	for _, reason := range reasons {
		firstLine, _, _ := strings.Cut(reason, "\n")
		if firstLine = strings.TrimRight(strings.TrimSpace(firstLine), ": "); firstLine != "" {
			summaries = append(summaries, firstLine)
		}
	}
	if len(summaries) == 0 {
		return ""
	}
	return fmt.Sprintf(" (%s)", strings.Join(summaries, ", "))
}

// A report recorded at a path other than the suite's, such as one from another checkout, matches by the suite's path
// relative to its module.  When the candidates come from differently named module directories, only the one named like
// this suite's module directory counts; a root package matches by that name alone.  A lone differently named module
// directory also needs the suite's description to agree, unless the entry has none because the suite never ran.
func reportsForSuite(reports []types.Report, reportPath string, suitePath string, suiteDescription string) []types.Report {
	suitePath = canonicalPath(suitePath, "")
	reportDir := filepath.Dir(reportPath)

	matches := []types.Report{}
	for _, report := range reports {
		if canonicalPath(report.SuitePath, reportDir) == suitePath {
			matches = append(matches, report)
		}
	}
	if len(matches) > 0 {
		return matches
	}

	moduleName, relative, found := moduleRelativeComponents(suitePath)
	if !found {
		return matches
	}

	type candidate struct {
		report     types.Report
		moduleName string
	}
	candidates := []candidate{}
	moduleNames := map[string]bool{}
	for _, report := range reports {
		components := strings.Split(filepath.ToSlash(canonicalPath(report.SuitePath, reportDir)), "/")
		suffixStart := len(components) - len(relative)
		if suffixStart < 1 || components[suffixStart-1] == "" || !slices.Equal(components[suffixStart:], relative) {
			continue
		}
		candidates = append(candidates, candidate{report, components[suffixStart-1]})
		moduleNames[components[suffixStart-1]] = true
	}
	for _, candidate := range candidates {
		if candidate.moduleName != moduleName {
			if len(relative) == 0 || len(moduleNames) > 1 {
				continue
			}
			if description := candidate.report.SuiteDescription; description != "" && description != suiteDescription {
				continue
			}
		}
		matches = append(matches, candidate.report)
	}
	return matches
}

func canonicalPath(path string, relativeTo string) string {
	if !filepath.IsAbs(path) && relativeTo != "" {
		path = filepath.Join(relativeTo, path)
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return filepath.Clean(path)
}

func moduleRelativeComponents(suitePath string) (string, []string, bool) {
	for dir := suitePath; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !info.IsDir() {
			relative := []string{}
			if rel, err := filepath.Rel(dir, suitePath); err == nil && rel != "." {
				relative = strings.Split(filepath.ToSlash(rel), "/")
			}
			return filepath.Base(dir), relative, true
		}
		if filepath.Dir(dir) == dir {
			return "", nil, false
		}
	}
}
