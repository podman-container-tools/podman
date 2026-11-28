package subreaper

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// procctl(2) constants, not provided by golang.org/x/sys/unix.
const (
	procctlPPID     = 0
	procReapAcquire = 2
	procReapRelease = 3
)

func procctl(idtype, id, cmd int) error {
	_, _, e1 := unix.Syscall6(unix.SYS_PROCCTL, uintptr(idtype), uintptr(id), uintptr(cmd), 0, 0, 0)
	if e1 != 0 {
		return e1
	}
	return nil
}

// enable makes the process a reaper with PROC_REAP_ACQUIRE. It returns a
// function that releases it, or nil if it already was one.
func enable() (func() error, error) {
	pid := unix.Getpid()
	if err := procctl(procctlPPID, pid, procReapAcquire); err != nil {
		// EBUSY: the process is already a reaper.
		if errors.Is(err, unix.EBUSY) {
			return nil, nil
		}
		return nil, fmt.Errorf("procctl(PROC_REAP_ACQUIRE): %w", err)
	}
	return func() error {
		if err := procctl(procctlPPID, pid, procReapRelease); err != nil {
			return fmt.Errorf("procctl(PROC_REAP_RELEASE): %w", err)
		}
		return nil
	}, nil
}
