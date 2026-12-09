package outline

import (
	"bufio"
	"errors"
	"fmt"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/onsi/ginkgo/v2/ginkgo/command"
	"github.com/onsi/ginkgo/v2/ginkgo/internal"
	"github.com/onsi/ginkgo/v2/types"
)

func BuildListPendingCommand() command.Command {
	cliConfig := types.NewDefaultCLIConfig()
	goFlagsConfig := types.NewDefaultGoFlagsConfig()
	flags, err := types.NewGinkgoFlagSet(
		append(types.GinkgoFlags{
			{Name: "r", KeyPath: "C.Recurse", Usage: "Scan subdirectories for pending specs."},
		}, types.GinkgoCLISharedFlags.SubsetWithNames("skip-package")...).
			CopyAppend(types.GoBuildFlags.SubsetWithNames("tags")...),
		map[string]any{"C": &cliConfig, "Go": &goFlagsConfig},
		types.GinkgoFlagSections{},
	)
	if err != nil {
		panic(err)
	}

	return command.Command{
		Name:     "list-pending",
		Usage:    "ginkgo list-pending <FLAGS> <PACKAGES>",
		ShortDoc: "List statically declared pending specs in the given packages.",
		Documentation: "This command reads every Go file in the given directories that imports Ginkgo and satisfies the build constraints, " +
			"whether or not its package is a test suite. It does not build or run anything, so it can miss dynamically generated specs, " +
			"cannot see calls to Skip() made at runtime, and lists a spec or container whose description is not a string literal as \"undefined\". " +
			"A syntax error in a file that imports Ginkgo, or in the package clause or imports of any file, fails the run; " +
			"a syntax error elsewhere in a file that does not import Ginkgo is ignored. " +
			"Build tags come from --tags, or from -tags in GOFLAGS when --tags is not given.",
		DocLink: "listing-pending-specs",
		Flags:   flags,
		Command: func(args []string, _ []string) {
			out := bufio.NewWriter(os.Stdout)
			defer out.Flush()

			lister := &pendingLister{
				out:         out,
				errOut:      os.Stderr,
				buildConfig: build.Default,
				skipFilters: internal.SplitSkipPackage(cliConfig.SkipPackage),
				scanned:     map[string]*scanState{},
			}
			tags := splitList(goFlagsConfig.Tags, ", \t")
			if goFlagsConfig.Tags == "" {
				tags = tagsFromGOFLAGS()
			}
			lister.buildConfig.BuildTags = append(slices.Clone(build.Default.BuildTags), tags...)

			if len(args) == 0 {
				args = []string{"."}
			}
			for _, arg := range args {
				recurse := cliConfig.Recurse
				if strings.HasSuffix(arg, "/...") && arg != "/..." {
					arg, recurse = strings.TrimSuffix(arg, "/..."), true
				}
				lister.scanDir(arg, recurse)
			}

			out.Flush()
			if lister.failures > 0 {
				command.AbortWith("Failed to scan %d path(s), see the errors above", lister.failures)
			}
			if lister.goFiles == 0 {
				if lister.skippedDirs > 0 {
					command.AbortWith("Every directory with Go files was excluded by --skip-package")
				}
				command.AbortWith("Found no Go files")
			}
		},
	}
}

func splitList(list, separators string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return strings.ContainsRune(separators, r) })
}

type pendingLister struct {
	out         io.Writer
	errOut      io.Writer
	buildConfig build.Context
	skipFilters []string

	scanned     map[string]*scanState
	goFiles     int
	skippedDirs int
	failures    int
}

// scanState records what has been done for a directory so that each file is listed once
// however the directory is reached: a directory scanned without recursion can be scanned
// again with it to descend.
type scanState struct {
	listed, descended bool
}

// tagsFromGOFLAGS returns the build tags GOFLAGS sets, which go/build does not look at.
func tagsFromGOFLAGS() []string {
	goflags, err := exec.Command("go", "env", "GOFLAGS").Output()
	if err != nil {
		goflags = []byte(os.Getenv("GOFLAGS"))
	}
	var tags []string
	for _, flag := range strings.Fields(string(goflags)) {
		for _, prefix := range []string{"-tags=", "--tags="} {
			if value, ok := strings.CutPrefix(flag, prefix); ok {
				tags = splitList(value, ", \t")
			}
		}
	}
	return tags
}

// scanDir lists the pending specs in the Go files of dir and, when recursing, of the
// directories below it that the go tool would also consider.
func (l *pendingLister) scanDir(dir string, recurse bool) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		l.fail(dir, err)
		return
	}
	state := l.scanned[absolute]
	if state == nil {
		state = &scanState{}
		l.scanned[absolute] = state
	}
	if state.listed && (!recurse || state.descended) {
		return
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		l.fail(dir, err)
		return
	}

	if !state.listed {
		displayDir := displayPath(absolute)
		var goFiles []string
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".go") && !isIgnoredName(entry.Name()) {
				goFiles = append(goFiles, entry.Name())
			}
		}
		switch {
		case len(goFiles) == 0:
		case l.isSkipped(displayDir):
			l.skippedDirs++
		default:
			l.goFiles += len(goFiles)
			for _, name := range goFiles {
				l.listFile(dir, displayDir, name)
			}
		}
	}

	state.listed = true
	if !recurse {
		return
	}
	state.descended = true
	for _, entry := range entries {
		if entry.IsDir() && !isIgnoredName(entry.Name()) && entry.Name() != "vendor" && entry.Name() != "testdata" {
			l.scanDir(filepath.Join(dir, entry.Name()), recurse)
		}
	}
}

// isSkipped applies --skip-package the way the other commands do, to the path as they display it.
func (l *pendingLister) isSkipped(displayDir string) bool {
	if !strings.HasPrefix(displayDir, ".") {
		displayDir = "." + string(filepath.Separator) + displayDir
	}
	return slices.ContainsFunc(l.skipFilters, func(filter string) bool { return strings.Contains(displayDir, filter) })
}

// isIgnoredName reports whether the go tool ignores files and directories with this name.
func isIgnoredName(name string) bool {
	return strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".")
}

func displayPath(absolute string) string {
	if cwd, err := os.Getwd(); err == nil {
		if relative, err := filepath.Rel(cwd, absolute); err == nil {
			return relative
		}
	}
	return absolute
}

func (l *pendingLister) listFile(dir, displayDir, name string) {
	filename := filepath.Join(displayDir, name)
	matches, err := l.buildConfig.MatchFile(dir, name)
	if err != nil {
		l.fail(filename, err)
		return
	}
	if !matches {
		return
	}
	source, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		l.fail(filename, err)
		return
	}

	// Most files in a repository do not import Ginkgo; reading just their imports is far cheaper than parsing them.
	header, err := parser.ParseFile(token.NewFileSet(), filename, source, parser.ImportsOnly|parser.SkipObjectResolution)
	if err != nil {
		l.fail(filename, err)
		return
	}
	if !importsGinkgoModule(header) {
		return
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, source, parser.SkipObjectResolution)
	if err != nil {
		l.fail(filename, err)
		return
	}
	outline, err := FromASTFile(fset, file)
	if errors.Is(err, errMissingGinkgoImport) {
		return
	}
	if err == nil {
		err = writePendingSpecs(l.out, fset.File(file.Pos()), outline.Nodes, nil, false)
	}
	if err != nil {
		l.fail(filename, err)
	}
}

func (l *pendingLister) fail(path string, err error) {
	l.failures++
	fmt.Fprintf(l.errOut, "Failed to scan %s: %s\n", path, err)
}

func writePendingSpecs(out io.Writer, file *token.File, nodes []*ginkgoNode, hierarchy []string, entriesAreContainers bool) error {
	for _, node := range nodes {
		names := hierarchy
		if node.Text != "" {
			names = append(names, node.Text)
		}
		if !node.Spec || entriesAreContainers {
			if err := writePendingSpecs(out, file, node.Nodes, names, node.isTableSubtree()); err != nil {
				return err
			}
		} else if node.Pending {
			position := file.PositionFor(file.Pos(node.Start), false)
			if _, err := fmt.Fprintf(out, "%s:%d: %s\n", position.Filename, position.Line,
				strings.Join(names, " ")); err != nil {
				return err
			}
		}
	}
	return nil
}
