//go:build !remote

package libpod

import (
	"context"
	"io"

	"go.podman.io/podman/v6/internal/protectedroot"
	"go.podman.io/podman/v6/libpod/define"
)

// On FreeBSD, the container's mounts are in the global mount
// namespace so we can just execute the function directly.
func (c *Container) joinMountAndExec(f func() error) error {
	return f()
}

// Similarly, we can just use resolvePath for both running and stopped
// containers.
func (c *Container) resolveCopyTarget(ctx context.Context, mountPoint protectedroot.PathRoot, containerPath string) (pathResolution, error) {
	return c.resolvePath(ctx, mountPoint, containerPath)
}

// these are the helper function for runsc based systems allowing copy through exec
func (c *Container) useExecForCopy() bool {
	return false
}

func (c *Container) statViaExec(_, _, _ string) (*define.FileInfo, error) {
	return nil, define.ErrOSNotSupported
}

func (c *Container) copyFromArchiveViaExec(_ string, _, _ bool, _ map[string]string, _ io.Reader) (func() error, error) {
	return nil, define.ErrOSNotSupported
}

func (c *Container) copyToArchiveViaExec(_ string, _ io.Writer) (func() error, error) {
	return nil, define.ErrOSNotSupported
}
