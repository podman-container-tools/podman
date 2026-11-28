//go:build !remote && (linux || freebsd)

package libpod

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/sirupsen/logrus"
	"go.podman.io/common/pkg/resize"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/pkg/errorhandling"
	"go.podman.io/podman/v6/pkg/pidhandle"
	"go.podman.io/podman/v6/pkg/subreaper"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// ExecContainerNoSession executes a command in a running container by invoking
// the OCI runtime directly, without conmon. It blocks until the command exits.
//
// Non-TTY execs hand the attach streams to the runtime process: *os.File
// streams are inherited without copying, other streams are copied by os/exec.
// An attached STDIN must read from os.Stdin, and is piped if it is a terminal
// (see wireNoSessionStdio).
// TTY execs receive the PTY master from the runtime over a console socket and
// service it here (byte copy and resizes).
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

	var consoleListener *net.UnixListener
	if options.Terminal {
		sockPath := noSessionConsoleSocketPath(r.tmpDir, sessionID)
		consoleListener, err = net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
		if err != nil {
			return define.ExecErrorCodeGeneric, fmt.Errorf("creating no-session exec console socket: %w", err)
		}
		// Closing a listener created by ListenUnix also removes the socket file.
		defer consoleListener.Close()
		args = append(args, "--console-socket", sockPath, "--detach")
	}
	if preserveFDs > 0 {
		args = append(args, "--preserve-fds="+strconv.FormatUint(uint64(preserveFDs), 10))
	}
	args = append(args, ctr.ID())

	logrus.Debugf("Container %s no-session exec: running %s %v", ctr.ID(), r.path, args)

	execCmd := exec.CommandContext(ctx, r.path, args...)
	execCmd.Env = env
	execCmd.ExtraFiles = extraFiles
	// On cancellation (e.g. a healthcheck timeout), kill the exec'd process
	// itself rather than only the runtime process waiting on it.
	execCmd.Cancel = func() error {
		logrus.Warnf("Container %s no-session exec reached its timeout, stopping process", ctr.ID())
		if err := killNoSessionExec(ctr, sessionID); err != nil {
			logrus.Errorf("Container %s no-session exec: stopping process after timeout: %v", ctr.ID(), err)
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
		return r.execNoSessionTTY(ctx, ctr, sessionID, execCmd, consoleListener, ociLog, streams, resizeChan)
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

// execNoSessionTTY starts execCmd, receives the PTY master from the runtime
// over lis, and services it until the exec'd process exits.
//
// A console socket requires the runtime to run with --detach, so it exits as
// soon as the process has started: the runtime's exit status is not the
// process's, and the process is not our child. To still collect its exit code,
// we are a child subreaper for the duration of the exec (as conmon is), so the
// process is reparented to us when the runtime exits and we reap it ourselves.
func (r *ConmonOCIRuntime) execNoSessionTTY(ctx context.Context, ctr *Container, sessionID string, execCmd *exec.Cmd, lis *net.UnixListener, ociLog string, streams *define.AttachStreams, resizeChan <-chan resize.TerminalSize) (int, error) {
	// The exec'd process's I/O travels over the PTY; the runtime's own STDERR
	// only carries diagnostics. STDIN and STDOUT stay nil (/dev/null).
	if streams != nil && streams.AttachError && streams.ErrorStream != nil {
		execCmd.Stderr = streams.ErrorStream
	}

	releaseSubreaper, err := subreaper.Acquire()
	if err != nil {
		return define.ExecErrorCodeGeneric, fmt.Errorf("no-session exec in container %s: %w", ctr.ID(), err)
	}
	defer releaseSubreaper()

	if err := execCmd.Start(); err != nil {
		return define.ExecErrorCodeGeneric, fmt.Errorf("starting OCI runtime for no-session exec in container %s: %w", ctr.ID(), err)
	}

	// Wait for the runtime in the background. Once it exits, connect to the
	// console socket ourselves so receivePTYMaster cannot block forever on a
	// runtime that exited without connecting. Pending connections are accepted
	// in order, so one the runtime made before exiting is still accepted first.
	waitErr := make(chan error, 1)
	go func() {
		waitErr <- execCmd.Wait()
		if conn, err := net.DialUnix("unix", nil, lis.Addr().(*net.UnixAddr)); err == nil {
			conn.Close()
		}
	}()

	master, err := receivePTYMaster(lis)
	if err != nil {
		// We will never service the PTY, so do not leave the process
		// running without one.
		stopNoSessionExec(ctr, sessionID, execCmd)
		if code, launchErr := r.noSessionExitCode(ctx, ociLog, execCmd, <-waitErr); launchErr != nil {
			return code, launchErr
		}
		return define.ExecErrorCodeGeneric, fmt.Errorf("receiving exec PTY from OCI runtime for no-session exec in container %s: %w", ctr.ID(), err)
	}
	defer master.Close()

	// With --detach, the runtime exits once the process has started. From then
	// on, the process is our child.
	runtimeErr := <-waitErr
	if ctxErr := ctx.Err(); ctxErr != nil {
		stopNoSessionExec(ctr, sessionID, execCmd)
		return -1, ctxErr
	}
	if runtimeErr != nil {
		// The runtime failed; do not leave behind a process it may have
		// started anyway.
		stopNoSessionExec(ctr, sessionID, execCmd)
		return r.noSessionExitCode(ctx, ociLog, execCmd, runtimeErr)
	}

	pid, err := readNoSessionExecPID(ctr, sessionID)
	if err != nil {
		return define.ExecErrorCodeGeneric, err
	}
	pidHandle, err := pidhandle.NewPIDHandle(pid)
	if err != nil {
		return define.ExecErrorCodeGeneric, fmt.Errorf("getting the PID handle for no-session exec pid %d in container %s: %w", pid, ctr.ID(), err)
	}
	defer pidHandle.Close()

	type waitResult struct {
		code int
		err  error
	}
	exited := make(chan waitResult, 1)
	go func() {
		code, err := pidHandle.Wait()
		exited <- waitResult{code, err}
	}()

	// The runtime is gone, so its Cancel no longer covers cancellation: kill
	// the process ourselves. The PID handle makes this safe against the
	// process having been reaped concurrently.
	stopCancel := context.AfterFunc(ctx, func() {
		logrus.Warnf("Container %s no-session exec reached its timeout, stopping process", ctr.ID())
		if err := pidHandle.Kill(unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
			logrus.Errorf("Container %s no-session exec: stopping process after timeout: %v", ctr.ID(), err)
		}
	})
	defer stopCancel()

	serviceNoSessionPTY(ctr, master, streams, resizeChan)

	res := <-exited
	if ctxErr := ctx.Err(); ctxErr != nil {
		return -1, ctxErr
	}
	if res.err != nil {
		return define.ExecErrorCodeGeneric, fmt.Errorf("waiting for no-session exec pid %d in container %s: %w", pid, ctr.ID(), res.err)
	}
	return res.code, nil
}

// stopNoSessionExec kills the process of a no-session exec that will not be
// waited on, if it was started, and reaps it if it is our child. If that
// fails, it kills the runtime process instead.
func stopNoSessionExec(ctr *Container, sessionID string, execCmd *exec.Cmd) {
	if err := killNoSessionExec(ctr, sessionID); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// No PID file: the runtime did not start the process.
			return
		}
		logrus.Debugf("Container %s no-session exec: stopping process: %v", ctr.ID(), err)
		_ = execCmd.Process.Kill()
	}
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
	if ctxErr := ctx.Err(); ctxErr != nil {
		return -1, ctxErr
	}
	if launchErr := r.readNoSessionLaunchError(ociLog); launchErr != nil {
		return define.TranslateExecErrorToExitCode(define.ExecErrorCodeGeneric, launchErr), launchErr
	}
	if execCmd.ProcessState != nil {
		return execCmd.ProcessState.ExitCode(), nil
	}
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
	errs = slices.DeleteFunc(errs, func(e ociError) bool {
		switch e.Level {
		case "debug", "info", "warn", "warning":
			return true
		}
		return false
	})
	if len(errs) == 0 {
		return nil
	}
	return getOCIRuntimeErrorMultiline(r.name, errs)
}

// readNoSessionExecPID returns the PID of the process started by a no-session
// exec, which the runtime wrote to the exec bundle.
func readNoSessionExecPID(ctr *Container, sessionID string) (int, error) {
	data, err := os.ReadFile(ctr.execPidPath(sessionID))
	if err != nil {
		return -1, err
	}
	pid, err := strconv.Atoi(string(bytes.TrimSpace(data)))
	if err != nil {
		return -1, fmt.Errorf("parsing no-session exec pid for container %s: %w", ctr.ID(), err)
	}
	return pid, nil
}

// killNoSessionExec SIGKILLs the process started by a no-session exec, using
// the PID the runtime wrote to the exec bundle, and waits for it to exit. If
// the process is our child (a TTY exec, once the runtime has exited), it is
// reaped as well.
func killNoSessionExec(ctr *Container, sessionID string) error {
	pid, err := readNoSessionExecPID(ctr, sessionID)
	if err != nil {
		return err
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
	return waitNoSessionExecStop(pid, killContainerTimeout)
}

// waitNoSessionExecStop waits for a killed no-session exec process to exit.
// Like waitPidStop, but it also reaps the process once it becomes our child
// (as it does for a TTY exec when the runtime exits); otherwise, as our
// zombie, it would appear alive until the timeout.
func waitNoSessionExecStop(pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		var ws unix.WaitStatus
		wpid, err := unix.Wait4(pid, &ws, unix.WNOHANG, nil)
		switch {
		case err == nil && wpid == pid:
			return nil
		case errors.Is(err, unix.ECHILD):
			// Not (yet) our child: it is gone once it no longer exists.
			if err := unix.Kill(pid, 0); errors.Is(err, unix.ESRCH) {
				return nil
			}
		case err != nil && !errors.Is(err, unix.EINTR):
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("PID %d did not die within timeout", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// noSessionConsoleSocketPath returns where to create the console socket for a
// no-session TTY exec: the engine tmp dir, or the system temp dir if that path
// would not fit in a sockaddr_un.
func noSessionConsoleSocketPath(tmpDir, sessionID string) string {
	name := "exec-console-" + sessionID
	if p := filepath.Join(tmpDir, name); len(p) < len(unix.RawSockaddrUnix{}.Path) {
		return p
	}
	return filepath.Join(os.TempDir(), name)
}

// receivePTYMaster accepts the runtime's connection on the console socket and
// returns the PTY master it passes via SCM_RIGHTS.
func receivePTYMaster(lis *net.UnixListener) (*os.File, error) {
	conn, err := lis.AcceptUnix()
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	// The runtime sends the PTY's name as data and the master in the same
	// message.
	buf := make([]byte, unix.PathMax)
	oob := make([]byte, unix.CmsgSpace(4))
	_, oobn, flags, _, err := conn.ReadMsgUnix(buf, oob)
	if err != nil {
		return nil, err
	}
	if flags&unix.MSG_CTRUNC != 0 {
		return nil, errors.New("console socket control message was truncated")
	}
	scms, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return nil, fmt.Errorf("parsing console socket message: %w", err)
	}
	for i := range scms {
		fds, err := unix.ParseUnixRights(&scms[i])
		if err != nil || len(fds) == 0 {
			continue
		}
		for _, fd := range fds[1:] {
			unix.Close(fd)
		}
		return os.NewFile(uintptr(fds[0]), "exec-pty-master"), nil
	}
	return nil, errors.New("OCI runtime did not pass a PTY master over the console socket")
}

// serviceNoSessionPTY copies bytes between the caller and the exec PTY master
// and forwards terminal resizes. It returns once the master reaches EOF (the
// exec'd process exited). The STDIN copy is not waited for: an interactive
// STDIN may never reach EOF. It fails on its next write once the caller closes
// the master.
func serviceNoSessionPTY(ctr *Container, master *os.File, streams *define.AttachStreams, resizeChan <-chan resize.TerminalSize) {
	if resizeChan != nil {
		// The caller closes resizeChan once the terminal is restored.
		go func() {
			for size := range resizeChan {
				ws := &unix.Winsize{Row: size.Height, Col: size.Width}
				if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, ws); err != nil {
					logrus.Debugf("Container %s no-session exec: resizing PTY: %v", ctr.ID(), err)
				}
			}
		}()
	}

	if streams != nil && streams.AttachInput && streams.InputStream != nil {
		go func() {
			if _, err := io.Copy(master, streams.InputStream); err != nil {
				logrus.Debugf("Container %s no-session exec: copying STDIN to PTY: %v", ctr.ID(), err)
			}
		}()
	}

	// A TTY merges STDOUT and STDERR into the PTY.
	output := io.Discard
	if streams != nil && streams.AttachOutput && streams.OutputStream != nil {
		output = streams.OutputStream
	}
	_, _ = io.Copy(output, master)
}

// nonTTYWriter hides an *os.File from os/exec so the child gets a pipe (copied
// by os/exec) instead of inheriting the descriptor.
type nonTTYWriter struct{ w io.Writer }

func (w nonTTYWriter) Write(p []byte) (int, error) { return w.w.Write(p) }

// hideTerminal wraps w in a nonTTYWriter if it is a terminal, so a non-TTY exec
// does not see podman's terminal and behave as if it had a TTY (e.g. colorized
// `ls` output). Other *os.File writers are inherited without copying.
func hideTerminal(w io.Writer) io.Writer {
	if f, ok := w.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return nonTTYWriter{f}
	}
	return w
}

// wireNoSessionStdio connects a non-TTY runtime command's stdio to the attach
// streams. Unattached streams stay nil, which os/exec connects to /dev/null.
// The returned function closes any descriptors it opened; call it after Wait.
//
// An attached STDIN must read from podman's os.Stdin. If that is not a
// terminal, it is inherited directly. If it is, the process gets a pipe instead
// (so it does not behave as if it had a TTY), fed by a goroutine we own: an
// os/exec copy goroutine would make Cmd.Wait block until the terminal reaches
// EOF, long after the command has exited.
func wireNoSessionStdio(ctr *Container, execCmd *exec.Cmd, streams *define.AttachStreams) (func(), error) {
	closeStdio := func() {}
	if streams == nil {
		return closeStdio, nil
	}
	if streams.AttachOutput && streams.OutputStream != nil {
		execCmd.Stdout = hideTerminal(streams.OutputStream)
	}
	if streams.AttachError && streams.ErrorStream != nil {
		execCmd.Stderr = hideTerminal(streams.ErrorStream)
	}
	if !streams.AttachInput {
		return closeStdio, nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		execCmd.Stdin = os.Stdin
		return closeStdio, nil
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("creating STDIN pipe for no-session exec: %w", err)
	}
	execCmd.Stdin = pr
	var input io.Reader = os.Stdin
	if streams.InputStream != nil {
		input = streams.InputStream
	}
	go func() {
		// On EOF, close the write end so the process sees EOF too. If the
		// process exits first, closeStdio closes it and this copy fails on its
		// next write.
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
