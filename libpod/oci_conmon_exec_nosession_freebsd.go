//go:build !remote

package libpod

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// openPTYMaster opens the master of a new pseudo-terminal. On FreeBSD,
// posix_openpt(2) is a system call, and the slave needs no unlocking.
func openPTYMaster() (*os.File, error) {
	fd, _, errno := unix.Syscall(unix.SYS_POSIX_OPENPT, uintptr(unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC), 0, 0)
	if errno != 0 {
		return nil, fmt.Errorf("posix_openpt: %w", errno)
	}
	return os.NewFile(fd, "/dev/ptmx"), nil
}
