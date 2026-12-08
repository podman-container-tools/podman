//go:build !remote

package libpod

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// openPTYMaster opens the master of a new pseudo-terminal, with its slave
// unlocked.
func openPTYMaster() (*os.File, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		master.Close()
		return nil, fmt.Errorf("unlocking PTY: %w", err)
	}
	return master, nil
}
