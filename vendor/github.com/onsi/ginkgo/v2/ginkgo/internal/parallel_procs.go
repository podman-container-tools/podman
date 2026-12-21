package internal

import (
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/onsi/ginkgo/v2/formatter"
	"github.com/onsi/ginkgo/v2/internal"
	"github.com/onsi/ginkgo/v2/internal/parallel_support"
	"github.com/onsi/ginkgo/v2/types"
)

// A process's output can stay open past the process's exit when it leaves behind a child that inherited its stdout.
// This bounds how long the CLI waits for that output before it considers the process finished.
const parallelProcWaitDelay = 2 * time.Second

// parallelProc supervises one process of a parallel run.  Once exited is closed, exitResult, passed and hasProgrammaticFocus are safe to read.
type parallelProc struct {
	number int
	cmd    *exec.Cmd
	output *internal.BoundedBuffer
	exited chan struct{}

	exitResult           string
	passed               bool
	hasProgrammaticFocus bool
}

func startParallelProc(suite TestSuite, execPrefix []string, number int, args []string, server parallel_support.Server, outputCaptureLimit int) *parallelProc {
	cmd, output := buildCommand(suite, execPrefix, args, false, outputCaptureLimit)
	cmd.WaitDelay = parallelProcWaitDelay
	proc := &parallelProc{
		number: number,
		cmd:    cmd,
		output: output,
		exited: make(chan struct{}),
	}
	startCommand(cmd, execPrefix)
	go proc.wait(server)
	return proc
}

func (proc *parallelProc) wait(server parallel_support.Server) {
	proc.cmd.Wait()
	exitStatus := -1
	proc.exitResult = "unknown exit status"
	if proc.cmd.ProcessState != nil {
		exitStatus = proc.cmd.ProcessState.Sys().(syscall.WaitStatus).ExitStatus()
		proc.exitResult = proc.cmd.ProcessState.String()
	}
	proc.passed = (exitStatus == 0) || (exitStatus == types.GINKGO_FOCUS_EXIT_CODE)
	proc.hasProgrammaticFocus = exitStatus == types.GINKGO_FOCUS_EXIT_CODE

	// the server learns of the exit first so anything waiting on this process sees it gone before the CLI acts on the result
	server.ProcExited(proc.number, proc.exitResult, proc.output.String)
	close(proc.exited)
}

// reportMissingProcs explains, for each process that exited without reporting the end of its suite, what we know about its demise
func reportMissingProcs(w io.Writer, f formatter.Formatter, procs []*parallelProc, missing []parallel_support.MissingProc) {
	fmt.Fprintln(w)
	for _, m := range missing {
		proc := procs[m.Proc-1]
		fmt.Fprint(w, f.F("{{bold}}{{red}}Ginkgo parallel process %d exited before reporting its results.{{/}}\n", m.Proc))
		fmt.Fprintf(w, "  Exit: %s\n", proc.exitResult)
		fmt.Fprintf(w, "  Running: %s\n", describeRunning(m))
		fmt.Fprint(w, "  Output:\n")
		output := strings.TrimSpace(proc.output.String())
		if output == "" {
			fmt.Fprint(w, "    (none)\n")
		} else {
			fmt.Fprintf(w, "    %s\n", strings.ReplaceAll(output, "\n", "\n    "))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprint(w, f.Fiw(0, formatter.COLS, "If the output above does not explain the exit, rerun with {{light-gray}}--output-interceptor-mode=none{{/}}: output a process intercepted before an os.Exit, and the header line of a Go {{light-gray}}fatal error:{{/}}, are lost.\n"))
}

func describeRunning(m parallel_support.MissingProc) string {
	switch {
	case !m.Began:
		return "(it had not started the suite)"
	case m.Running != nil:
		return fmt.Sprintf("%s  %s", m.Running.Description(), m.Running.LeafNodeLocation)
	default:
		return fmt.Sprintf("(no spec or suite node was running; it had finished %d)", m.SpecsDone)
	}
}

// reportTreeMismatch prints, once, why the processes could not share their specs
func reportTreeMismatch(w io.Writer, f formatter.Formatter, diagnostic string) {
	headline, rest, _ := strings.Cut(diagnostic, "\n")
	fmt.Fprint(w, "\n", f.F("{{bold}}{{red}}%s{{/}}\n", headline), rest, "\n")
}

// reportProcOutput prints the output of processes that never reached RunSpecs, which is how a suite skipped before RunSpecs looks
func reportProcOutput(w io.Writer, procs []*parallelProc) {
	for _, proc := range procs {
		output := strings.TrimSpace(proc.output.String())
		if output != "" {
			fmt.Fprintf(w, "Output from proc %d:\n  %s\n", proc.number, strings.ReplaceAll(output, "\n", "\n  "))
		}
	}
}
