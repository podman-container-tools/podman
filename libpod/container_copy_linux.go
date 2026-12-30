//go:build !remote

package libpod

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/sirupsen/logrus"
	"go.podman.io/podman/v6/internal/protectedroot"
	"go.podman.io/podman/v6/libpod/define"
	"golang.org/x/sys/unix"
)

// isRunsc reports whether the container uses the gVisor (runsc) runtime.
func (c *Container) isRunsc() bool {
	return c.ociRuntime != nil && (filepath.Base(c.ociRuntime.Name()) == "runsc" || filepath.Base(c.ociRuntime.Path()) == "runsc")
}

// joinMountAndExec executes the specified function `f` inside the container's
// mount and PID namespace.  That allows for having the exact view on the
// container's file system.
//
// Note, if the container is not running `f()` will be executed as is.
func (c *Container) joinMountAndExec(f func() error) error {
	if c.state.State != define.ContainerStateRunning {
		return f()
	}

	// Container's running, so we need to execute `f()` inside its mount NS.
	errChan := make(chan error)
	go func() {
		runtime.LockOSThread()

		// Join the mount and PID NS of the container.
		getFD := func(ns LinuxNS) (*os.File, string, error) {
			nsPath, err := c.namespacePath(ns)
			if err != nil {
				return nil, "", err
			}
			fd, err := os.Open(nsPath)
			return fd, nsPath, err
		}

		mountFD, mountNSPath, err := getFD(MountNS)
		if err != nil {
			errChan <- err
			return
		}
		defer mountFD.Close()

		inHostPidNS, err := c.inHostPidNS()
		if err != nil {
			errChan <- fmt.Errorf("checking inHostPidNS: %w", err)
			return
		}
		var (
			pidFD     *os.File
			pidNSPath string
		)
		if !inHostPidNS {
			pidFD, pidNSPath, err = getFD(PIDNS)
			if err != nil {
				errChan <- err
				return
			}
			defer pidFD.Close()
		}

		if err := unix.Unshare(unix.CLONE_NEWNS); err != nil {
			errChan <- err
			return
		}

		if pidFD != nil {
			if err := unix.Setns(int(pidFD.Fd()), unix.CLONE_NEWPID); err != nil {
				errChan <- err
				return
			}
			logrus.Debugf("Joined PID namespace %q for container %s (PID %d)", pidNSPath, c.ID(), c.state.PID)
		}
		if err := unix.Setns(int(mountFD.Fd()), unix.CLONE_NEWNS); err != nil {
			errChan <- err
			return
		}
		logrus.Debugf("Joined mount namespace %q for container %s (PID %d)", mountNSPath, c.ID(), c.state.PID)

		// Last but not least, execute the workload.
		errChan <- f()
	}()
	return <-errChan
}

func (c *Container) resolveCopyTarget(ctx context.Context, mountPoint protectedroot.PathRoot, containerPath string) (pathResolution, error) {
	// If the container is running, we will execute the copy
	// inside the container's mount namespace so we return a path
	// relative to the container's root.
	if c.state.State == define.ContainerStateRunning {
		return pathResolution{root: "/", path: c.pathAbs(containerPath)}, nil
	}
	return c.resolvePath(ctx, mountPoint, containerPath)
}
