package subreaper

import (
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func isSubreaper(t *testing.T) bool {
	t.Helper()
	var v int32
	require.NoError(t, unix.Prctl(unix.PR_GET_CHILD_SUBREAPER, uintptr(unsafe.Pointer(&v)), 0, 0, 0))
	return v != 0
}

func TestAcquireRefcount(t *testing.T) {
	require.False(t, isSubreaper(t), "test process must not start as a subreaper")

	release1, err := Acquire()
	require.NoError(t, err)
	assert.True(t, isSubreaper(t))

	release2, err := Acquire()
	require.NoError(t, err)

	release1()
	release1() // releasing twice must not drop the other holder
	assert.True(t, isSubreaper(t), "still held by the second caller")

	release2()
	assert.False(t, isSubreaper(t), "released by the last caller")
}

func TestAcquireKeepsPreexistingSubreaper(t *testing.T) {
	require.NoError(t, unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0))
	t.Cleanup(func() { _ = unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 0, 0, 0, 0) })

	release, err := Acquire()
	require.NoError(t, err)
	release()
	assert.True(t, isSubreaper(t), "a subreaper set by someone else must be left alone")
}
