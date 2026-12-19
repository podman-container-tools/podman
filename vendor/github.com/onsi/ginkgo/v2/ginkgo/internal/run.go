package internal

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/onsi/ginkgo/v2/formatter"
	"github.com/onsi/ginkgo/v2/ginkgo/command"
	"github.com/onsi/ginkgo/v2/internal"
	"github.com/onsi/ginkgo/v2/internal/parallel_support"
	"github.com/onsi/ginkgo/v2/reporters"
	"github.com/onsi/ginkgo/v2/types"
)

var goTestTimingRegexp = regexp.MustCompile(`\(\d+(\.\d+)?s\)`)

func RunCompiledSuite(suite TestSuite, ginkgoConfig types.SuiteConfig, reporterConfig types.ReporterConfig, cliConfig types.CLIConfig, goFlagsConfig types.GoFlagsConfig, additionalArgs []string) TestSuite {
	suite.State = TestSuiteStateFailed
	suite.HasProgrammaticFocus = false
	suite.ReportOfVanishedPrimaryProc = nil

	if suite.PathToCompiledTest == "" {
		return suite
	}

	execPrefix := cliConfig.ExecPrefix()

	if suite.IsGinkgo && cliConfig.ComputedProcs() > 1 {
		suite = runParallel(suite, execPrefix, ginkgoConfig, reporterConfig, cliConfig, goFlagsConfig, additionalArgs)
	} else if suite.IsGinkgo {
		suite = runSerial(suite, execPrefix, ginkgoConfig, reporterConfig, cliConfig, goFlagsConfig, additionalArgs)
	} else {
		suite = runGoTest(suite, execPrefix, ginkgoConfig, cliConfig, goFlagsConfig)
	}
	runAfterRunHook(cliConfig.AfterRunHook, reporterConfig.NoColor, suite)
	return suite
}

func buildAndStartCommand(suite TestSuite, execPrefix []string, args []string, pipeToStdout bool, outputCaptureLimit int) (*exec.Cmd, *internal.BoundedBuffer) {
	cmd, buf := buildCommand(suite, execPrefix, args, pipeToStdout, outputCaptureLimit)
	startCommand(cmd, execPrefix)

	return cmd, buf
}

func startCommand(cmd *exec.Cmd, execPrefix []string) {
	preamble := "Failed to start test suite"
	if len(execPrefix) > 0 {
		preamble += fmt.Sprintf(" through --exec program %q", execPrefix[0])
	}
	command.AbortIfError(preamble, cmd.Start())
}

func buildCommand(suite TestSuite, execPrefix []string, args []string, pipeToStdout bool, outputCaptureLimit int) (*exec.Cmd, *internal.BoundedBuffer) {
	buf := internal.NewBoundedBuffer(outputCaptureLimit)
	name := suite.PathToCompiledTest
	if len(execPrefix) > 0 {
		name = execPrefix[0]
		args = append(append(append([]string{}, execPrefix[1:]...), suite.PathToCompiledTest), args...)
	}
	cmd := exec.Command(name, args...)
	cmd.Dir = suite.Path
	if pipeToStdout {
		cmd.Stderr = io.MultiWriter(os.Stdout, buf)
		cmd.Stdout = os.Stdout
	} else {
		cmd.Stderr = buf
		cmd.Stdout = buf
	}

	return cmd, buf
}

// the CLI keeps as much of a process's own output as the process keeps of a spec's
func cliOutputCaptureLimit(ginkgoConfig types.SuiteConfig) int {
	limit, err := types.ParseOutputCaptureLimit(ginkgoConfig.OutputCaptureLimit)
	command.AbortIfError("Invalid --output-capture-limit", err)
	return limit
}

func checkForNoTestsWarning(buf *internal.BoundedBuffer) bool {
	if strings.Contains(buf.String(), "warning: no tests to run") {
		fmt.Fprintf(os.Stderr, `Found no test suites, did you forget to run "ginkgo bootstrap"?`)
		return true
	}
	return false
}

func runGoTest(suite TestSuite, execPrefix []string, ginkgoConfig types.SuiteConfig, cliConfig types.CLIConfig, goFlagsConfig types.GoFlagsConfig) TestSuite {
	// As we run the go test from the suite directory, make sure the cover profile is absolute
	// and placed into the expected output directory when one is configured.
	if goFlagsConfig.Cover && !filepath.IsAbs(goFlagsConfig.CoverProfile) {
		goFlagsConfig.CoverProfile = AbsPathForGeneratedAsset(goFlagsConfig.CoverProfile, suite, cliConfig, 0)
	}

	sharedGoCoverDir := goFlagsConfig.GoCoverDir
	goFlagsConfig.GoCoverDir = newPrivateGoCoverDir(sharedGoCoverDir)

	args, err := types.GenerateGoTestRunArgs(goFlagsConfig)
	command.AbortIfError("Failed to generate test run arguments", err)
	cmd, buf := buildAndStartCommand(suite, execPrefix, args, true, cliOutputCaptureLimit(ginkgoConfig))

	cmd.Wait()
	command.AbortIfError("Failed to collect Go coverage data", collectGoCoverData(sharedGoCoverDir, goFlagsConfig.GoCoverDir))

	exitStatus := cmd.ProcessState.Sys().(syscall.WaitStatus).ExitStatus()
	passed := (exitStatus == 0) || (exitStatus == types.GINKGO_FOCUS_EXIT_CODE)
	passed = !(checkForNoTestsWarning(buf) && cliConfig.RequireSuite) && passed
	if passed {
		suite.State = TestSuiteStatePassed
	} else {
		suite.State = TestSuiteStateFailed
	}

	return suite
}

func runSerial(suite TestSuite, execPrefix []string, ginkgoConfig types.SuiteConfig, reporterConfig types.ReporterConfig, cliConfig types.CLIConfig, goFlagsConfig types.GoFlagsConfig, additionalArgs []string) TestSuite {
	if goFlagsConfig.Cover {
		goFlagsConfig.CoverProfile = AbsPathForGeneratedAsset(goFlagsConfig.CoverProfile, suite, cliConfig, 0)
	}
	if goFlagsConfig.BlockProfile != "" {
		goFlagsConfig.BlockProfile = AbsPathForGeneratedAsset(goFlagsConfig.BlockProfile, suite, cliConfig, 0)
	}
	if goFlagsConfig.CPUProfile != "" {
		goFlagsConfig.CPUProfile = AbsPathForGeneratedAsset(goFlagsConfig.CPUProfile, suite, cliConfig, 0)
	}
	if goFlagsConfig.MemProfile != "" {
		goFlagsConfig.MemProfile = AbsPathForGeneratedAsset(goFlagsConfig.MemProfile, suite, cliConfig, 0)
	}
	if goFlagsConfig.MutexProfile != "" {
		goFlagsConfig.MutexProfile = AbsPathForGeneratedAsset(goFlagsConfig.MutexProfile, suite, cliConfig, 0)
	}
	if reporterConfig.JSONReport != "" {
		reporterConfig.JSONReport = AbsPathForGeneratedReport(reporterConfig.JSONReport, suite, cliConfig)
	}
	if reporterConfig.GoJSONReport != "" {
		reporterConfig.GoJSONReport = AbsPathForGeneratedReport(reporterConfig.GoJSONReport, suite, cliConfig)
	}
	if reporterConfig.JUnitReport != "" {
		reporterConfig.JUnitReport = AbsPathForGeneratedReport(reporterConfig.JUnitReport, suite, cliConfig)
	}
	if reporterConfig.TeamcityReport != "" {
		reporterConfig.TeamcityReport = AbsPathForGeneratedReport(reporterConfig.TeamcityReport, suite, cliConfig)
	}

	sharedGoCoverDir := goFlagsConfig.GoCoverDir
	goFlagsConfig.GoCoverDir = newPrivateGoCoverDir(sharedGoCoverDir)

	args, err := types.GenerateGinkgoTestRunArgs(ginkgoConfig, reporterConfig, goFlagsConfig)
	command.AbortIfError("Failed to generate test run arguments", err)
	args = append([]string{"--test.timeout=0"}, args...)
	args = append(args, additionalArgs...)

	cmd, buf := buildAndStartCommand(suite, execPrefix, args, true, cliOutputCaptureLimit(ginkgoConfig))

	cmd.Wait()
	command.AbortIfError("Failed to collect Go coverage data", collectGoCoverData(sharedGoCoverDir, goFlagsConfig.GoCoverDir))

	exitStatus := cmd.ProcessState.Sys().(syscall.WaitStatus).ExitStatus()
	suite.HasProgrammaticFocus = (exitStatus == types.GINKGO_FOCUS_EXIT_CODE)
	passed := (exitStatus == 0) || (exitStatus == types.GINKGO_FOCUS_EXIT_CODE)
	passed = !(checkForNoTestsWarning(buf) && cliConfig.RequireSuite) && passed
	if passed {
		suite.State = TestSuiteStatePassed
	} else {
		suite.State = TestSuiteStateFailed
	}

	if suite.HasProgrammaticFocus {
		if goFlagsConfig.Cover {
			fmt.Fprintln(os.Stdout, "coverage: no coverfile was generated because specs are programmatically focused")
		}
		if goFlagsConfig.BlockProfile != "" {
			fmt.Fprintln(os.Stdout, "no block profile was generated because specs are programmatically focused")
		}
		if goFlagsConfig.CPUProfile != "" {
			fmt.Fprintln(os.Stdout, "no cpu profile was generated because specs are programmatically focused")
		}
		if goFlagsConfig.MemProfile != "" {
			fmt.Fprintln(os.Stdout, "no mem profile was generated because specs are programmatically focused")
		}
		if goFlagsConfig.MutexProfile != "" {
			fmt.Fprintln(os.Stdout, "no mutex profile was generated because specs are programmatically focused")
		}
	}

	return suite
}

type parallelSuiteReporter struct {
	reporters.Reporter
	suiteSucceeded bool
	finalReport    types.Report
}

func (reporter *parallelSuiteReporter) SuiteDidEnd(report types.Report) {
	reporter.suiteSucceeded = report.SuiteSucceeded
	reporter.finalReport = report
	reporter.Reporter.SuiteDidEnd(report)
}

func runParallel(suite TestSuite, execPrefix []string, ginkgoConfig types.SuiteConfig, reporterConfig types.ReporterConfig, cliConfig types.CLIConfig, goFlagsConfig types.GoFlagsConfig, additionalArgs []string) TestSuite {
	numProcs := cliConfig.ComputedProcs()
	procs := make([]*parallelProc, numProcs)
	privateGoCoverDirs := make([]string, numProcs)
	coverProfiles := []string{}

	blockProfiles := []string{}
	cpuProfiles := []string{}
	memProfiles := []string{}
	mutexProfiles := []string{}

	entrypoint := suite.GoTestEntrypoint
	if suite.Precompiled {
		entrypoint = FindGoTestEntrypointInBinary(suite.PathToCompiledTest)
	}
	goTestFilterArgs := GoTestFilterArgs(entrypoint, additionalArgs)

	reporter := &parallelSuiteReporter{Reporter: reporters.NewDefaultReporter(reporterConfig, formatter.ColorableStdOut)}
	server, err := parallel_support.NewServer(numProcs, reporter)
	command.AbortIfError("Failed to start parallel spec server", err)
	server.Start()
	defer server.Close()

	if reporterConfig.JSONReport != "" {
		reporterConfig.JSONReport = AbsPathForGeneratedReport(reporterConfig.JSONReport, suite, cliConfig)
	}
	if reporterConfig.GoJSONReport != "" {
		reporterConfig.GoJSONReport = AbsPathForGeneratedReport(reporterConfig.GoJSONReport, suite, cliConfig)
	}
	if reporterConfig.JUnitReport != "" {
		reporterConfig.JUnitReport = AbsPathForGeneratedReport(reporterConfig.JUnitReport, suite, cliConfig)
	}
	if reporterConfig.TeamcityReport != "" {
		reporterConfig.TeamcityReport = AbsPathForGeneratedReport(reporterConfig.TeamcityReport, suite, cliConfig)
	}

	outputCaptureLimit := cliOutputCaptureLimit(ginkgoConfig)
	for proc := 1; proc <= numProcs; proc++ {
		procGinkgoConfig := ginkgoConfig
		procGinkgoConfig.ParallelProcess, procGinkgoConfig.ParallelTotal, procGinkgoConfig.ParallelHost = proc, numProcs, server.Address()

		procGoFlagsConfig := goFlagsConfig
		procGoFlagsConfig.GoCoverDir = newPrivateGoCoverDir(goFlagsConfig.GoCoverDir)
		privateGoCoverDirs[proc-1] = procGoFlagsConfig.GoCoverDir
		if goFlagsConfig.Cover {
			procGoFlagsConfig.CoverProfile = AbsPathForGeneratedAsset(goFlagsConfig.CoverProfile, suite, cliConfig, proc)
			coverProfiles = append(coverProfiles, procGoFlagsConfig.CoverProfile)
		}
		if goFlagsConfig.BlockProfile != "" {
			procGoFlagsConfig.BlockProfile = AbsPathForGeneratedAsset(goFlagsConfig.BlockProfile, suite, cliConfig, proc)
			blockProfiles = append(blockProfiles, procGoFlagsConfig.BlockProfile)
		}
		if goFlagsConfig.CPUProfile != "" {
			procGoFlagsConfig.CPUProfile = AbsPathForGeneratedAsset(goFlagsConfig.CPUProfile, suite, cliConfig, proc)
			cpuProfiles = append(cpuProfiles, procGoFlagsConfig.CPUProfile)
		}
		if goFlagsConfig.MemProfile != "" {
			procGoFlagsConfig.MemProfile = AbsPathForGeneratedAsset(goFlagsConfig.MemProfile, suite, cliConfig, proc)
			memProfiles = append(memProfiles, procGoFlagsConfig.MemProfile)
		}
		if goFlagsConfig.MutexProfile != "" {
			procGoFlagsConfig.MutexProfile = AbsPathForGeneratedAsset(goFlagsConfig.MutexProfile, suite, cliConfig, proc)
			mutexProfiles = append(mutexProfiles, procGoFlagsConfig.MutexProfile)
		}

		args, err := types.GenerateGinkgoTestRunArgs(procGinkgoConfig, reporterConfig, procGoFlagsConfig)
		command.AbortIfError("Failed to generate test run arguments", err)
		args = append([]string{"--test.timeout=0"}, args...)
		if proc > 1 {
			args = append(args, goTestFilterArgs...)
		}
		args = append(args, additionalArgs...)

		procs[proc-1] = startParallelProc(suite, execPrefix, proc, args, server, outputCaptureLimit)
	}

	passed := true
	for _, proc := range procs {
		<-proc.exited
		passed = passed && proc.passed
		suite.HasProgrammaticFocus = suite.HasProgrammaticFocus || proc.hasProgrammaticFocus
	}
	var goCoverDataErr error
	for _, privateGoCoverDir := range privateGoCoverDirs {
		if err := collectGoCoverData(goFlagsConfig.GoCoverDir, privateGoCoverDir); err != nil && goCoverDataErr == nil {
			goCoverDataErr = err
		}
	}
	if passed {
		suite.State = TestSuiteStatePassed
	} else {
		suite.State = TestSuiteStateFailed
	}

	reportProcessFailures := false
	procNeverReachedRunSpecs := false
	select {
	case <-server.GetSuiteDone():
		// SuiteDidEnd records the result before the server closes this channel.
		reportProcessFailures = reporter.suiteSucceeded && !passed
		fmt.Println("")
	default:
		// every process has exited, so any process that was going to report back already has
		if missing := server.FinishWithMissingProcs(); missing != nil {
			suite.State = TestSuiteStateFailed
			for _, m := range missing {
				if m.Proc == 1 {
					suite.ReportOfVanishedPrimaryProc = &reporter.finalReport
				}
				procNeverReachedRunSpecs = procNeverReachedRunSpecs || (m.Proc > 1 && !m.Began)
			}
			reportMissingProcs(formatter.ColorableStdErr, formatter.NewWithNoColorBool(reporterConfig.NoColor), procs, missing)
		} else {
			// a suite may legitimately skip (e.g. t.Skip) before calling RunSpecs, in which case no process ever reaches the server
			reportProcOutput(os.Stderr, procs)
		}
	}

	if diagnostic := server.TreeMismatch(); diagnostic != "" {
		reportTreeMismatch(formatter.ColorableStdErr, formatter.NewWithNoColorBool(reporterConfig.NoColor), diagnostic)
	}

	// a parallel run does not show what its processes print, so surface the --focus-failures messages process 1 printed, as a serial run would
	for line := range strings.SplitSeq(procs[0].output.String(), "\n") {
		if strings.HasPrefix(line, "--focus-failures:") {
			fmt.Println(line)
		}
	}

	filterRanNothing := false
	failureCounts := map[string]int{}
	collapsedProcs := 0
	for proc := 1; proc <= cliConfig.ComputedProcs(); proc++ {
		output := procs[proc-1].output.String()
		if proc > 1 && strings.Contains(output, "testing: warning: no tests to run") {
			filterRanNothing = true
		}
		if proc == 1 && checkForNoTestsWarning(procs[0].output) && cliConfig.RequireSuite {
			suite.State = TestSuiteStateFailed
		}
		if reportProcessFailures && !procs[proc-1].passed {
			// go test timings differ between otherwise-identical failures
			key := goTestTimingRegexp.ReplaceAllString(output, "(0.00s)")
			failureCounts[key] += 1
			if failureCounts[key] > 1 {
				collapsedProcs += 1
				continue
			}
			fmt.Fprintf(os.Stderr, "Parallel process %d returned %s after Ginkgo reported a successful suite.\n%s", proc, procs[proc-1].exitResult, output)
			continue
		}
		if strings.Contains(output, "deprecated Ginkgo functionality") {
			fmt.Fprintln(os.Stderr, output)
		}
	}
	if collapsedProcs == 1 {
		fmt.Fprintln(os.Stderr, "1 other parallel process exited unsuccessfully with the same output as a process shown above.")
	} else if collapsedProcs > 1 {
		fmt.Fprintf(os.Stderr, "%d other parallel processes exited unsuccessfully with the same output as a process shown above.\n", collapsedProcs)
	}
	if collapsedProcs > 0 {
		fmt.Fprintln(os.Stderr, "Plain Go tests, examples, and benchmarks run outside of Ginkgo, on every parallel process.  Run with --procs=1 to see their output once.")
	}

	if len(goTestFilterArgs) > 0 && (procNeverReachedRunSpecs || filterRanNothing) {
		suite.State = TestSuiteStateFailed
		fmt.Fprint(formatter.ColorableStdErr, formatter.F("\n{{bold}}{{red}}Ginkgo told parallel processes 2..N to run only %s, and the suite did not complete.{{/}}\n", entrypoint))
		fmt.Fprint(formatter.ColorableStdErr, formatter.Fiw(0, formatter.COLS, "The CLI passed {{light-gray}}--test.run=^%s${{/}} to those processes because it believes %s is the Test function that calls RunSpecs.  If it is not, processes 2..N ran no specs.  Set {{light-gray}}%s=1{{/}} to run without this filtering.\n\n", entrypoint, entrypoint, GoTestEntrypointEscapeHatchEnvVar))
	}

	command.AbortIfError("Failed to collect Go coverage data", goCoverDataErr)

	if len(coverProfiles) > 0 {
		if suite.HasProgrammaticFocus {
			fmt.Fprintln(os.Stdout, "coverage: no coverfile was generated because specs are programmatically focused")
		} else {
			coverProfile := AbsPathForGeneratedAsset(goFlagsConfig.CoverProfile, suite, cliConfig, 0)
			err := MergeAndCleanupCoverProfiles(coverProfiles, coverProfile)
			command.AbortIfError("Failed to combine cover profiles", err)

			coverage, err := GetCoverageFromCoverProfile(coverProfile)
			command.AbortIfError("Failed to compute coverage", err)
			if coverage == 0 {
				fmt.Fprintln(os.Stdout, "coverage: [no statements]")
			} else {
				fmt.Fprintf(os.Stdout, "coverage: %.1f%% of statements\n", coverage)
			}
		}
	}
	if len(blockProfiles) > 0 {
		if suite.HasProgrammaticFocus {
			fmt.Fprintln(os.Stdout, "no block profile was generated because specs are programmatically focused")
		} else {
			blockProfile := AbsPathForGeneratedAsset(goFlagsConfig.BlockProfile, suite, cliConfig, 0)
			err := MergeProfiles(blockProfiles, blockProfile)
			command.AbortIfError("Failed to combine blockprofiles", err)
		}
	}
	if len(cpuProfiles) > 0 {
		if suite.HasProgrammaticFocus {
			fmt.Fprintln(os.Stdout, "no cpu profile was generated because specs are programmatically focused")
		} else {
			cpuProfile := AbsPathForGeneratedAsset(goFlagsConfig.CPUProfile, suite, cliConfig, 0)
			err := MergeProfiles(cpuProfiles, cpuProfile)
			command.AbortIfError("Failed to combine cpuprofiles", err)
		}
	}
	if len(memProfiles) > 0 {
		if suite.HasProgrammaticFocus {
			fmt.Fprintln(os.Stdout, "no mem profile was generated because specs are programmatically focused")
		} else {
			memProfile := AbsPathForGeneratedAsset(goFlagsConfig.MemProfile, suite, cliConfig, 0)
			err := MergeProfiles(memProfiles, memProfile)
			command.AbortIfError("Failed to combine memprofiles", err)
		}
	}
	if len(mutexProfiles) > 0 {
		if suite.HasProgrammaticFocus {
			fmt.Fprintln(os.Stdout, "no mutex profile was generated because specs are programmatically focused")
		} else {
			mutexProfile := AbsPathForGeneratedAsset(goFlagsConfig.MutexProfile, suite, cliConfig, 0)
			err := MergeProfiles(mutexProfiles, mutexProfile)
			command.AbortIfError("Failed to combine mutexprofiles", err)
		}
	}

	return suite
}

// Each process writes its Go binary coverage data to a directory of its own inside sharedDir: the Go runtime's
// covmeta temp-file name can collide across processes, and a process builds its coverprofile from every pod in
// its directory.
func newPrivateGoCoverDir(sharedDir string) string {
	if sharedDir == "" {
		return ""
	}
	privateDir, err := os.MkdirTemp(sharedDir, ".ginkgo-")
	command.AbortIfError("Failed to create a Go coverage data directory", err)
	return privateDir
}

// collectGoCoverData moves everything a process wrote into its private directory up into sharedDir, and removes
// the private directory only once every file has moved.  covmeta files are named for their content and counters
// files are unique per process, so the moves never replace different data.
func collectGoCoverData(sharedDir string, privateDir string) error {
	if privateDir == "" {
		return nil
	}
	entries, err := os.ReadDir(privateDir)
	if err != nil {
		return err
	}
	var firstErr error
	for _, entry := range entries {
		if err := os.Rename(filepath.Join(privateDir, entry.Name()), filepath.Join(sharedDir, entry.Name())); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		os.RemoveAll(privateDir)
	}
	return firstErr
}

func runAfterRunHook(command string, noColor bool, suite TestSuite) {
	if command == "" {
		return
	}
	f := formatter.NewWithNoColorBool(noColor)

	// Allow for string replacement to pass input to the command
	passed := "[FAIL]"
	if suite.State.Is(TestSuiteStatePassed) {
		passed = "[PASS]"
	}
	command = strings.ReplaceAll(command, "(ginkgo-suite-passed)", passed)
	command = strings.ReplaceAll(command, "(ginkgo-suite-name)", suite.PackageName)

	// Must break command into parts
	splitArgs := regexp.MustCompile(`'.+'|".+"|\S+`)
	parts := splitArgs.FindAllString(command, -1)

	output, err := exec.Command(parts[0], parts[1:]...).CombinedOutput()
	if err != nil {
		fmt.Fprintln(formatter.ColorableStdOut, f.Fi(0, "{{red}}{{bold}}After-run-hook failed:{{/}}"))
		fmt.Fprintln(formatter.ColorableStdOut, f.Fi(1, "{{red}}%s{{/}}", output))
	} else {
		fmt.Fprintln(formatter.ColorableStdOut, f.Fi(0, "{{green}}{{bold}}After-run-hook succeeded:{{/}}"))
		fmt.Fprintln(formatter.ColorableStdOut, f.Fi(1, "{{green}}%s{{/}}", output))
	}
}
