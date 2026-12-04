//go:build !windows

// Package for handling processes and PIDs.
package pidhandle

import (
	"errors"
	"strconv"
	"strings"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/sirupsen/logrus"
	"golang.org/x/sys/unix"
)

// PIDHandle defines an interface for working with operating system processes
// in a reliable way. OS-specific implementations include additional logic
// to try to ensure that operations (e.g., sending signals) are performed
// on the exact same process that was originally referenced when the PIDHandle
// was created via NewPIDHandle or NewPIDHandleFromString.
//
// This prevents accidental interaction with a different process in scenarios
// where the original process has exited and its PID has been reused by
// the system for an unrelated process.
type PIDHandle interface {
	// Returns the PID associated with this PIDHandle.
	PID() int
	// Releases the PIDHandle resources.
	Close() error
	// Sends the signal to process.
	Kill(signal unix.Signal) error
	// Sends the signal to the process's entire process group.
	KillProcessGroup(signal unix.Signal) error
	// Returns true in case the process is still alive.
	IsAlive() (bool, error)
	// Waits for the process to exit, reaps it, and returns its exit code
	// (128+signal if it was killed by a signal). The process must be a
	// child of the caller, either directly or by having been reparented
	// to it as a child subreaper (see the subreaper package); otherwise
	// unix.ECHILD is returned.
	Wait() (int, error)
	// Returns a serialized representation of the PIDHandle.
	// This string can be passed to NewPIDHandleFromString to recreate
	// a PIDHandle that reliably refers to the same process as the original.
	String() (string, error)
}

// The pidData value used when no process with this PID exists when creating
// the PIDHandle.
const noSuchProcessID = "no-proc"

// The pidData prefix used when only the process start time (creation time)
// is supported when creating the PIDHandle to uniquely identify the process.
const startTimePrefix = "start-time:"

type pidHandle struct {
	pid     int
	pidData string
}

// Returns the PID.
func (h *pidHandle) PID() int {
	return h.pid
}

// Close releases the PIDHandle resource.
func (h *pidHandle) Close() error {
	// No resources for the default PIDHandle implementation.
	return nil
}

// Returns ESRCH if the process is gone or its PID was recycled.
func (h *pidHandle) checkIdentity() error {
	if h.pidData == noSuchProcessID {
		// The process did not exist when we created the PIDHandle, so return
		// ESRCH error.
		return unix.ESRCH
	}

	// Get the start-time of the process and check if it is the same as
	// the one we store in pidData. If it is not, we know that the PID
	// has been recycled and return ESRCH error.
	startTime, found := strings.CutPrefix(h.pidData, startTimePrefix)
	if found {
		p, err := process.NewProcess(int32(h.pid))
		if err != nil {
			if errors.Is(err, process.ErrorProcessNotRunning) {
				return unix.ESRCH
			}
			return err
		}

		ctime, err := p.CreateTime()
		if err != nil {
			return err
		}

		if strconv.FormatInt(ctime, 10) != startTime {
			return unix.ESRCH
		}
	}

	return nil
}

// Sends the signal to process.
func (h *pidHandle) Kill(signal unix.Signal) error {
	if err := h.checkIdentity(); err != nil {
		return err
	}
	return unix.Kill(h.pid, signal)
}

// Sends the signal to the process's entire process group.
func (h *pidHandle) KillProcessGroup(signal unix.Signal) error {
	if err := h.checkIdentity(); err != nil {
		return err
	}
	return unix.Kill(-h.pid, signal)
}

// Returns true in case the process is still alive.
func (h *pidHandle) IsAlive() (bool, error) {
	err := h.Kill(0)
	if err != nil {
		if errors.Is(err, unix.ESRCH) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Waits for the child process to exit and reaps it, returning its exit code.
//
// Unlike Kill, this needs no identity check: a child cannot have its PID
// recycled until it has been reaped, and reaping is what this does.
func (h *pidHandle) Wait() (int, error) {
	if h.pidData == noSuchProcessID {
		return -1, unix.ECHILD
	}
	var ws unix.WaitStatus
	for {
		_, err := unix.Wait4(h.pid, &ws, 0, nil)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.EINTR) {
			return -1, err
		}
	}
	return exitCodeFromWaitStatus(ws), nil
}

// exitCodeFromWaitStatus converts a wait status into a shell-style exit code.
func exitCodeFromWaitStatus(ws unix.WaitStatus) int {
	if ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ws.ExitStatus()
}

// Returns a serialized representation of the PIDHandle.
// This string can be passed to NewPIDHandleFromString to recreate
// a PIDHandle that reliably refers to the same process as the original.
func (h *pidHandle) String() (string, error) {
	if len(h.pidData) != 0 {
		return h.pidData, nil
	}

	// Get the start-time of the process and return it as string.
	p, err := process.NewProcess(int32(h.pid))
	if err != nil {
		if errors.Is(err, process.ErrorProcessNotRunning) {
			return noSuchProcessID, nil
		}
		return "", err
	}

	ctime, err := p.CreateTime()
	if err != nil {
		// The process existed, but we cannot get its start-time. There is
		// either an issue with getting it, or the process terminated in the
		// mean-time. We have no way to find out what actually happened, so
		// in this case, we just fallback to an empty string. This will mean
		// that Kill or IsAlive might kill wrong process in rare situation
		// when CreateTime() failed for different reason than the process
		// terminated...
		logrus.Debugf("Getting CreateTime for process (%d) failed: %v", h.pid, err)
		return "", nil
	}

	return startTimePrefix + strconv.FormatInt(ctime, 10), nil
}
