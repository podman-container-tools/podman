package internal

import (
	"errors"
	"fmt"
	"go/build"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/onsi/ginkgo/v2/ginkgo/command"
	"github.com/onsi/ginkgo/v2/types"
)

const TIMEOUT_ELAPSED_FAILURE_REASON = "Suite did not run because the timeout elapsed"
const PRIOR_FAILURES_FAILURE_REASON = "Suite did not run because prior suites failed and --keep-going is not set"
const EMPTY_SKIP_FAILURE_REASON = "Suite did not run go test reported that no test files were found"

type TestSuiteState uint

const (
	TestSuiteStateInvalid TestSuiteState = iota

	TestSuiteStateUncompiled
	TestSuiteStateCompiled

	TestSuiteStatePassed

	TestSuiteStateSkippedDueToEmptyCompilation
	TestSuiteStateSkippedByFilter
	TestSuiteStateSkippedDueToPriorFailures

	TestSuiteStateFailed
	TestSuiteStateFailedDueToTimeout
	TestSuiteStateFailedToCompile
)

var TestSuiteStateFailureStates = []TestSuiteState{TestSuiteStateFailed, TestSuiteStateFailedDueToTimeout, TestSuiteStateFailedToCompile}

func (state TestSuiteState) Is(states ...TestSuiteState) bool {
	return slices.Contains(states, state)
}

type TestSuite struct {
	Path        string
	PackageName string
	IsGinkgo    bool

	Precompiled        bool
	PathToCompiledTest string
	CompilationError   error

	// GoTestEntrypoint is the name of the Test function that calls RunSpecs, when the CLI could determine it at compile time
	GoTestEntrypoint string

	HasProgrammaticFocus bool
	State                TestSuiteState

	// ReportPrefix names this suite's reports among the suites of a run; NamespacedName when empty
	ReportPrefix string

	// ReportOfVanishedPrimaryProc is the report of a parallel run in which process 1 exited without reporting the end of its suite, and so wrote no report
	ReportOfVanishedPrimaryProc *types.Report
}

func (ts TestSuite) AbsPath() string {
	path, _ := filepath.Abs(ts.Path)
	return path
}

func (ts TestSuite) NamespacedName() string {
	name := relPath(ts.Path)
	name = strings.TrimLeft(name, "."+string(filepath.Separator))
	name = strings.ReplaceAll(name, string(filepath.Separator), "_")
	name = strings.ReplaceAll(name, " ", "_")
	if name == "" {
		return ts.PackageName
	}
	return name
}

func (ts TestSuite) reportPrefix() string {
	if ts.ReportPrefix != "" {
		return ts.ReportPrefix
	}
	return ts.NamespacedName()
}

// AssignReportPrefixes gives suites that share a NamespacedName distinct report prefixes: _2, _3 ... in suite order
func AssignReportPrefixes(suites TestSuites) {
	taken := map[string]bool{}
	for idx := range suites {
		if suites[idx].State.Is(TestSuiteStateSkippedByFilter) {
			continue
		}
		name := suites[idx].NamespacedName()
		for n := 2; taken[name]; n++ {
			name = fmt.Sprintf("%s_%d", suites[idx].NamespacedName(), n)
		}
		taken[name] = true
		suites[idx].ReportPrefix = name
	}
}

type TestSuites []TestSuite

func (ts TestSuites) AnyHaveProgrammaticFocus() bool {
	for _, suite := range ts {
		if suite.HasProgrammaticFocus {
			return true
		}
	}

	return false
}

func (ts TestSuites) ThatAreGinkgoSuites() TestSuites {
	out := TestSuites{}
	for _, suite := range ts {
		if suite.IsGinkgo {
			out = append(out, suite)
		}
	}
	return out
}

func (ts TestSuites) CountWithState(states ...TestSuiteState) int {
	n := 0
	for _, suite := range ts {
		if suite.State.Is(states...) {
			n += 1
		}
	}

	return n
}

func (ts TestSuites) WithState(states ...TestSuiteState) TestSuites {
	out := TestSuites{}
	for _, suite := range ts {
		if suite.State.Is(states...) {
			out = append(out, suite)
		}
	}

	return out
}

func (ts TestSuites) WithoutState(states ...TestSuiteState) TestSuites {
	out := TestSuites{}
	for _, suite := range ts {
		if !suite.State.Is(states...) {
			out = append(out, suite)
		}
	}

	return out
}

func (ts TestSuites) ShuffledCopy(seed int64) TestSuites {
	out := make(TestSuites, len(ts))
	permutation := rand.New(rand.NewSource(seed)).Perm(len(ts))
	for i, j := range permutation {
		out[i] = ts[j]
	}
	return out
}

// FindSuites locates the suites in args.  A recursive walk drops the directories that excluded reports true for; nil keeps them all.
func FindSuites(args []string, cliConfig types.CLIConfig, excluded BuildConstraintFilter, allowPrecompiled bool) TestSuites {
	suites := TestSuites{}

	if len(args) > 0 {
		for _, arg := range args {
			if allowPrecompiled {
				suite, err := precompiledTestSuite(arg)
				if err == nil {
					suites = append(suites, suite)
					continue
				}
			}
			recurseForSuite := cliConfig.Recurse
			if strings.HasSuffix(arg, "/...") && arg != "/..." {
				arg = arg[:len(arg)-4]
				recurseForSuite = true
			}
			suites = append(suites, suitesInDir(arg, recurseForSuite, excluded)...)
		}
	} else {
		suites = suitesInDir(".", cliConfig.Recurse, excluded)
	}

	if skipFilters := SplitSkipPackage(cliConfig.SkipPackage); len(skipFilters) > 0 {
		for idx := range suites {
			for _, skipFilter := range skipFilters {
				if strings.Contains(suites[idx].Path, skipFilter) {
					suites[idx].State = TestSuiteStateSkippedByFilter
					break
				}
			}
		}
	}

	return suites
}

// VerifyPackagePathsExist aborts when a package argument does not exist; FindSuites would skip it without a word.
// It is not part of FindSuites because watch calls that every second, and a package may come and go while it watches.
func VerifyPackagePathsExist(args []string) {
	for _, arg := range args {
		if _, err := os.Stat(strings.TrimSuffix(arg, "/...")); err != nil {
			// -p takes no value, so `-p 2` leaves 2 as a package argument
			if bareNumber.MatchString(arg) {
				command.AbortWith("Could not find package %q: %s\n-p takes no value; to set the number of parallel processes use --procs=%s", arg, err, arg)
			}
			command.AbortWith("Could not find package %q: %s", arg, err)
		}
	}
}

var bareNumber = regexp.MustCompile(`^[0-9]+$`)

// SplitSkipPackage splits a --skip-package value on commas, trimming each entry and dropping empty ones:
// an empty filter would match every package.
func SplitSkipPackage(value string) []string {
	var filters []string
	for entry := range strings.SplitSeq(value, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			filters = append(filters, entry)
		}
	}
	return filters
}

func precompiledTestSuite(path string) (TestSuite, error) {
	info, err := os.Stat(path)
	if err != nil {
		return TestSuite{}, err
	}

	if info.IsDir() {
		return TestSuite{}, errors.New("this is a directory, not a file")
	}

	if filepath.Ext(path) != ".test" && filepath.Ext(path) != ".exe" {
		return TestSuite{}, errors.New("this is not a .test binary")
	}

	if filepath.Ext(path) == ".test" && runtime.GOOS != "windows" && info.Mode()&0111 == 0 {
		return TestSuite{}, errors.New("this is not executable")
	}

	dir := relPath(filepath.Dir(path))
	packageName := strings.TrimSuffix(filepath.Base(path), ".exe")
	packageName = strings.TrimSuffix(packageName, ".test")

	path, err = filepath.Abs(path)
	if err != nil {
		return TestSuite{}, err
	}

	return TestSuite{
		Path:               dir,
		PackageName:        packageName,
		IsGinkgo:           true,
		Precompiled:        true,
		PathToCompiledTest: path,
		State:              TestSuiteStateCompiled,
	}, nil
}

// BuildConstraintFilter reports whether build constraints exclude every Go file in a directory.
type BuildConstraintFilter func(dir string) bool

// NewBuildConstraintFilter returns a filter for the CLI's --tags, which override any tags in GOFLAGS.
// It resolves the build context on first use, once: that can cost a `go env`.
func NewBuildConstraintFilter(tags string) BuildConstraintFilter {
	var buildContext *build.Context
	return func(dir string) bool {
		if buildContext == nil {
			ctx := BuildContextForTags(tags)
			buildContext = &ctx
		}
		pkg, err := buildContext.ImportDir(dir, 0)
		var noGoError *build.NoGoError
		return errors.As(err, &noGoError) && len(pkg.IgnoredGoFiles) > 0
	}
}

func suitesInDir(dir string, recurse bool, excluded BuildConstraintFilter) TestSuites {
	suites := TestSuites{}

	if path.Base(dir) == "vendor" {
		return suites
	}

	files, _ := os.ReadDir(dir)
	re := regexp.MustCompile(`^[^._].*_test\.go$`)
	for _, file := range files {
		if !file.IsDir() && re.MatchString(file.Name()) {
			// Only recursive discovery drops tag-excluded packages, matching `go test ./...`; a named package still fails to compile.
			if recurse && excluded != nil && excluded(dir) {
				break
			}
			suite := TestSuite{
				Path:        relPath(dir),
				PackageName: packageNameForSuite(dir),
				IsGinkgo:    filesHaveGinkgoSuite(dir, files),
				State:       TestSuiteStateUncompiled,
			}
			suites = append(suites, suite)
			break
		}
	}

	if recurse {
		re = regexp.MustCompile(`^[._]`)
		for _, file := range files {
			if file.IsDir() && !re.MatchString(file.Name()) {
				suites = append(suites, suitesInDir(dir+"/"+file.Name(), recurse, excluded)...)
			}
		}
	}

	return suites
}

func relPath(dir string) string {
	dir, _ = filepath.Abs(dir)
	cwd, _ := os.Getwd()
	dir, _ = filepath.Rel(cwd, filepath.Clean(dir))

	if string(dir[0]) != "." {
		dir = "." + string(filepath.Separator) + dir
	}

	return dir
}

func packageNameForSuite(dir string) string {
	path, _ := filepath.Abs(dir)
	return filepath.Base(path)
}

func filesHaveGinkgoSuite(dir string, files []os.DirEntry) bool {
	reTestFile := regexp.MustCompile(`_test\.go$`)
	reGinkgo := regexp.MustCompile(`package ginkgo|\/ginkgo"|\/ginkgo\/v2"|\/ginkgo\/v2/dsl/`)

	for _, file := range files {
		if !file.IsDir() && reTestFile.MatchString(file.Name()) {
			contents, _ := os.ReadFile(dir + "/" + file.Name())
			if reGinkgo.Match(contents) {
				return true
			}
		}
	}

	return false
}
