//go:build !remote && (linux || freebsd)

package libpod

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"syscall"

	"github.com/sirupsen/logrus"
	"go.podman.io/common/pkg/resize"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/pkg/errorhandling"
	"go.podman.io/podman/v6/pkg/pidhandle"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// ExecContainerNoSession executes a command in a running container by invoking
// the OCI runtime directly, without conmon. It blocks until the command exits.
//
// The runtime always runs in the foreground: it is our child, it waits for the
// exec'd process, and its exit status is the process's.
//
// Non-TTY execs hand the attach streams to the runtime process, without
// copying them where possible (see wireNoSessionStdio). An attached STDIN must
// read from podman's os.Stdin.
//
// TTY execs give the runtime a PTY of our own as its terminal, which the
// runtime relays to the container's PTY; we service its master (byte copy and
// resizes). See execNoSessionTTY.
//
// Runtime launch failures are read from the runtime's JSON log (when
// supported) rather than from STDERR, so output of the exec'd process can never
// be mistaken for one.
func (r *ConmonOCIRuntime) ExecContainerNoSession(ctx context.Context, ctr *Container, sessionID string, options *ExecOptions, streams *define.AttachStreams, resizeChan <-chan resize.TerminalSize) (int, error) {
	processFile, err := ctr.prepareProcessExec(options, sessionID)
	if err != nil {
		return define.ExecErrorCodeGeneric, err
	}
	defer processFile.Close()

	preserveFDs, filesToClose, extraFiles, err := getPreserveFdExtraFiles(options.PreserveFD, options.PreserveFDs)
	if err != nil {
		return define.ExecErrorCodeGeneric, err
	}
	defer func() {
		for _, f := range filesToClose {
			errorhandling.CloseQuiet(f)
		}
	}()

	env, err := r.configureConmonEnv()
	if err != nil {
		return define.ExecErrorCodeGeneric, fmt.Errorf("configuring OCI runtime env: %w", err)
	}

	ociLog := ctr.execOCILog(sessionID)

	args := slices.Clone(r.runtimeFlags)
	if ociLog != "" {
		args = append(args, "--log-format=json", "--log", ociLog)
	}
	args = append(args, "exec", "--process", processFile.Name(), "--pid-file", ctr.execPidPath(sessionID))
	if preserveFDs > 0 {
		args = append(args, "--preserve-fds="+strconv.FormatUint(uint64(preserveFDs), 10))
	}
	args = append(args, ctr.ID())

	logrus.Debugf("Container %s no-session exec: running %s %v", ctr.ID(), r.path, args)

	execCmd := exec.CommandContext(ctx, r.path, args...)
	execCmd.Env = env
	execCmd.ExtraFiles = extraFiles
	// On cancellation (e.g. a healthcheck timeout), kill the exec'd process
	// itself rather than only the runtime process waiting on it. The runtime
	// then reaps it and exits.
	execCmd.Cancel = func() error {
		logrus.Warnf("Container %s no-session exec was cancelled, stopping process", ctr.ID())
		if err := killNoSessionExec(ctr, sessionID); err != nil {
			logrus.Errorf("Container %s no-session exec: stopping process after cancellation: %v", ctr.ID(), err)
			return execCmd.Process.Kill()
		}
		return nil
	}
	if ctx.Done() != nil {
		// Backstop for Cancel: kill the runtime and stop waiting on its I/O
		// if it still has not exited this long after cancellation.
		execCmd.WaitDelay = killContainerTimeout
	}

	if options.Terminal {
		return r.execNoSessionTTY(ctx, ctr, execCmd, ociLog, options.ConsoleSize, streams, resizeChan)
	}

	closeStdio, err := wireNoSessionStdio(ctr, execCmd, streams)
	if err != nil {
		return define.ExecErrorCodeGeneric, err
	}
	defer closeStdio()
	if err := execCmd.Start(); err != nil {
		return define.ExecErrorCodeGeneric, fmt.Errorf("starting OCI runtime for no-session exec in container %s: %w", ctr.ID(), err)
	}
	return r.noSessionExitCode(ctx, ociLog, execCmd, execCmd.Wait())
}

// execNoSessionTTY runs execCmd with a PTY of our own as the runtime's
// terminal, and relays the exec's I/O until the exec'd process exits.
//
// Without --console-socket (which runc only accepts together with --detach),
// a runtime in the foreground allocates the container's PTY itself and relays
// it: input from its STDIN, output to its STDOUT. It takes a terminal of its
// own, sets it to raw mode, copies its window size to the container's PTY at
// start and on every SIGWINCH, and exits with the exec'd process's exit code.
// runc refuses to run without such a terminal, so we always supply one, even
// when podman itself has none (e.g. the REST API).
//
// The PTY is the runtime's STDIN and controlling terminal, so resizing it sends
// the runtime SIGWINCH. crun takes its terminal from STDIN; runc takes the
// first of STDERR, STDOUT and STDIN that is a terminal, so neither of the
// others may be one.
//
// The runtime's STDOUT is a pipe rather than the PTY, because runtimes differ
// in where they translate "\n" to "\r\n" (ONLCR): crun before 1.31 leaves it
// to the container's PTY; runc turns it off there and leaves it to its own
// terminal; crun 1.31 turns it off in both, leaving bare "\n". Reading the
// output from a pipe and translating only bare "\n" ourselves (see crlfWriter)
// gives the same bytes with every runtime.
func (r *ConmonOCIRuntime) execNoSessionTTY(ctx context.Context, ctr *Container, execCmd *exec.Cmd, ociLog string, consoleSize *resize.TerminalSize, streams *define.AttachStreams, resizeChan <-chan resize.TerminalSize) (int, error) {
	master, slave, err := openPTY()
	if err != nil {
		return define.ExecErrorCodeGeneric, fmt.Errorf("allocating PTY for no-session exec in container %s: %w", ctr.ID(), err)
	}
	defer master.Close()

	// The runtime copies the PTY's size to the container's, overriding the
	// size in the process spec, so the two must agree from the start.
	if consoleSize != nil {
		setPTYSize(ctr, master, *consoleSize)
	}
	// Apply resizes from before the runtime starts too: the runtime picks up
	// the PTY's size when it starts, and receives SIGWINCH for later ones.
	// Deferred after master.Close, so it runs first.
	stopResizes := forwardPTYResizes(ctr, master, resizeChan)
	defer stopResizes()

	// The runtime sets the PTY to raw mode too, but only once it has
	// started. Doing it now keeps input sent before then from being echoed
	// or held back until a newline.
	if _, err := term.MakeRaw(int(slave.Fd())); err != nil {
		slave.Close()
		return define.ExecErrorCodeGeneric, fmt.Errorf("setting no-session exec PTY to raw mode: %w", err)
	}

	outputReader, outputWriter, err := os.Pipe()
	if err != nil {
		slave.Close()
		return define.ExecErrorCodeGeneric, fmt.Errorf("creating output pipe for no-session exec: %w", err)
	}
	defer outputReader.Close()

	execCmd.Stdin = slave
	execCmd.Stdout = outputWriter
	// The exec'd process's output, STDOUT and STDERR merged by its TTY, comes
	// from the runtime's STDOUT. The runtime's own STDERR only carries
	// diagnostics.
	if streams != nil && streams.AttachError && streams.ErrorStream != nil {
		execCmd.Stderr = hideTerminal(streams.ErrorStream)
	}
	execCmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0, // the child's STDIN
	}

	err = execCmd.Start()
	// From now on, only the runtime holds the slave and the pipe's write end:
	// once it exits, reading the output reaches EOF.
	slave.Close()
	outputWriter.Close()
	if err != nil {
		return define.ExecErrorCodeGeneric, fmt.Errorf("starting OCI runtime for no-session exec in container %s: %w", ctr.ID(), err)
	}

	if streams != nil && streams.AttachInput && streams.InputStream != nil {
		// Not waited for: an interactive STDIN may never reach EOF. The copy
		// fails on its next write once the master is closed.
		go func() {
			if _, err := io.Copy(master, streams.InputStream); err != nil {
				logrus.Debugf("Container %s no-session exec: copying STDIN to PTY: %v", ctr.ID(), err)
			}
		}()
	}
	output := io.Discard
	if streams != nil && streams.AttachOutput && streams.OutputStream != nil {
		output = &crlfWriter{w: streams.OutputStream}
	}
	if _, err := io.Copy(output, outputReader); err != nil {
		logrus.Debugf("Container %s no-session exec: copying output: %v", ctr.ID(), err)
	}

	return r.noSessionExitCode(ctx, ociLog, execCmd, execCmd.Wait())
}

// crlfWriter writes each "\n" as "\r\n", like a terminal with the ONLCR output
// flag set, except where the "\n" already follows a "\r".
type crlfWriter struct {
	w      io.Writer
	lastCR bool // whether the last byte written was "\r", possibly in an earlier Write
}

func (c *crlfWriter) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+bytes.Count(p, []byte("\n")))
	for _, b := range p {
		if b == '\n' && !c.lastCR {
			out = append(out, '\r')
		}
		out = append(out, b)
		c.lastCR = b == '\r'
	}
	if _, err := c.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

// noSessionExitCode translates the result of waiting on a directly-invoked
// runtime into an exec exit code. A runtime that failed to launch the process
// is reported with the conventional codes (127 not found, 126 cannot invoke,
// 125 otherwise) and an error; otherwise the runtime's exit status is the exec'd
// process's.
func (r *ConmonOCIRuntime) noSessionExitCode(ctx context.Context, ociLog string, execCmd *exec.Cmd, waitErr error) (int, error) {
	if waitErr == nil {
		return 0, nil
	}
	// We killed the process because ctx was cancelled.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return -1, ctxErr
	}
	// The runtime could not start the process.
	if launchErr := r.readNoSessionLaunchError(ociLog); launchErr != nil {
		return define.TranslateExecErrorToExitCode(define.ExecErrorCodeGeneric, launchErr), launchErr
	}
	// The runtime exited, with the process's exit code. That waitErr is
	// still set if the exit code is non-zero, or if os/exec gave up on the
	// runtime's I/O after it exited (see Cmd.WaitDelay).
	if execCmd.ProcessState != nil {
		return execCmd.ProcessState.ExitCode(), nil
	}
	// We could not wait for the runtime at all.
	return define.ExecErrorCodeGeneric, waitErr
}

// readNoSessionLaunchError returns the error the runtime logged to ociLog, or
// nil if it logged none (or JSON logging is not supported).
func (r *ConmonOCIRuntime) readNoSessionLaunchError(ociLog string) error {
	if ociLog == "" {
		return nil
	}
	data, err := os.ReadFile(ociLog)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logrus.Debugf("Reading OCI runtime log %s: %v", ociLog, err)
		}
		return nil
	}
	errs, err := parseOCIErrors(data)
	if err != nil {
		logrus.Debugf("Parsing OCI runtime log %s: %v", ociLog, err)
		return nil
	}
	// Runtimes also log warnings when they succeed; only errors mean that
	// the process could not be started.
	errs = slices.DeleteFunc(errs, isBelowErrorLevel)
	if len(errs) == 0 {
		return nil
	}
	return getOCIRuntimeErrorMultiline(r.name, errs)
}

// isBelowErrorLevel reports whether an entry of the runtime's JSON log is less
// severe than an error.
func isBelowErrorLevel(e ociError) bool {
	switch e.Level {
	case "debug", "info", "warn", "warning":
		return true
	}
	return false
}

// killNoSessionExec SIGKILLs the process started by a no-session exec, using
// the PID the runtime wrote to the exec bundle, and waits for it to exit (the
// runtime, which is its parent, reaps it).
func killNoSessionExec(ctr *Container, sessionID string) error {
	data, err := os.ReadFile(ctr.execPidPath(sessionID))
	if err != nil {
		return err
	}
	pid, err := strconv.Atoi(string(bytes.TrimSpace(data)))
	if err != nil {
		return fmt.Errorf("parsing no-session exec pid for container %s: %w", ctr.ID(), err)
	}

	pidHandle, err := pidhandle.NewPIDHandle(pid)
	if err != nil {
		return fmt.Errorf("getting the PID handle for pid %d: %w", pid, err)
	}
	defer pidHandle.Close()

	if alive, err := pidHandle.IsAlive(); err != nil || !alive {
		return err
	}
	if err := pidHandle.Kill(unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
		return err
	}
	return waitPidStop(pid, killContainerTimeout)
}

// openPTY allocates a pseudo-terminal. Neither end becomes podman's controlling
// terminal.
func openPTY() (master, slave *os.File, err error) {
	master, err = openPTYMaster()
	if err != nil {
		return nil, nil, err
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		master.Close()
		return nil, nil, fmt.Errorf("getting PTY number: %w", err)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// setPTYSize sets the window size of the PTY whose master is given.
func setPTYSize(ctr *Container, master *os.File, size resize.TerminalSize) {
	ws := &unix.Winsize{Row: size.Height, Col: size.Width}
	if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, ws); err != nil {
		logrus.Debugf("Container %s no-session exec: resizing PTY: %v", ctr.ID(), err)
	}
}

// forwardPTYResizes applies the sizes received on resizeChan, if not nil, to
// the PTY whose master is given, until the returned function is called. Call it
// before closing the master.
func forwardPTYResizes(ctr *Container, master *os.File, resizeChan <-chan resize.TerminalSize) (stop func()) {
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case size, ok := <-resizeChan:
				if !ok {
					return
				}
				setPTYSize(ctr, master, size)
			case <-done:
				return
			}
		}
	}()
	return func() {
		close(done)
		<-stopped
	}
}

// wireNoSessionStdio connects a non-TTY runtime command's stdio to the attach
// streams. Unattached streams stay nil, which os/exec connects to /dev/null.
// The returned function closes any descriptors it opened; call it after Wait.
//
// Streams backed by a file are handed to the runtime as is, so their data never
// passes through podman, unless they are a terminal: the exec has no TTY and
// must not behave as if it had one (e.g. colorized `ls` output).
func wireNoSessionStdio(ctr *Container, execCmd *exec.Cmd, streams *define.AttachStreams) (func(), error) {
	noop := func() {}
	if streams == nil {
		return noop, nil
	}
	if streams.AttachOutput && streams.OutputStream != nil {
		execCmd.Stdout = hideTerminal(streams.OutputStream)
	}
	if streams.AttachError && streams.ErrorStream != nil {
		execCmd.Stderr = hideTerminal(streams.ErrorStream)
	}

	if !streams.AttachInput || streams.InputStream == nil {
		return noop, nil
	}
	// InputStream is a *bufio.Reader, which hides what it reads from. For a
	// no-session exec, it must wrap podman's os.Stdin (see
	// OCIRuntime.ExecContainerNoSession), so we can hand that over instead.
	if !isTerminal(os.Stdin) {
		execCmd.Stdin = os.Stdin
		return noop, nil
	}
	return pipeNoSessionStdin(ctr, execCmd, streams.InputStream)
}

// pipeNoSessionStdin gives the runtime command a pipe as STDIN, fed from input
// by a goroutine of our own. We cannot leave the copy to os/exec: Cmd.Wait
// would then wait for input to reach EOF, which an interactive input, such as
// a terminal, may never do. The returned function closes the pipe; call it
// after Wait.
func pipeNoSessionStdin(ctr *Container, execCmd *exec.Cmd, input io.Reader) (func(), error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("creating STDIN pipe for no-session exec: %w", err)
	}
	execCmd.Stdin = pr
	go func() {
		// On EOF, close the write end so the process sees EOF too. If the
		// process exits first, the pipe is closed under us and this copy
		// fails on its next write.
		if _, err := io.Copy(pw, input); err != nil {
			logrus.Debugf("Container %s no-session exec: copying STDIN: %v", ctr.ID(), err)
		}
		pw.Close()
	}()
	return func() {
		pr.Close()
		pw.Close()
	}, nil
}

// hideTerminal returns w, unless it is a terminal: then it returns a wrapper
// that os/exec does not recognize as an *os.File, so the runtime command gets a
// pipe (which os/exec copies to w) instead of the terminal itself.
func hideTerminal(w io.Writer) io.Writer {
	if f, ok := w.(*os.File); ok && isTerminal(f) {
		return struct{ io.Writer }{f}
	}
	return w
}

func isTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}
