package subreaper

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// enable sets PR_SET_CHILD_SUBREAPER. It returns a function that clears it, or
// nil if it was already set.
func enable() (func() error, error) {
	var isSubreaper int32
	if err := unix.Prctl(unix.PR_GET_CHILD_SUBREAPER, uintptr(unsafe.Pointer(&isSubreaper)), 0, 0, 0); err != nil {
		return nil, fmt.Errorf("prctl(PR_GET_CHILD_SUBREAPER): %w", err)
	}
	if isSubreaper != 0 {
		return nil, nil
	}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return nil, fmt.Errorf("prctl(PR_SET_CHILD_SUBREAPER, 1): %w", err)
	}
	return func() error {
		if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 0, 0, 0, 0); err != nil {
			return fmt.Errorf("prctl(PR_SET_CHILD_SUBREAPER, 0): %w", err)
		}
		return nil
	}, nil
}
