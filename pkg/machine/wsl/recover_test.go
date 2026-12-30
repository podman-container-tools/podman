//go:build windows

package wsl

import (
	"fmt"
	"os"
	"testing"

	winio "github.com/Microsoft/go-winio"
	"github.com/stretchr/testify/require"
	"go.podman.io/podman/v6/pkg/machine/env"
	"go.podman.io/podman/v6/pkg/machine/vmconfigs"
)

// A machine whose API named pipe is still being served must not have its
// proxy restarted.
func TestRecoverAPIForwardingSkipsHealthyProxy(t *testing.T) {
	mc := &vmconfigs.MachineConfig{Name: fmt.Sprintf("machine-recover-%d", os.Getpid())}

	pipeName := env.WithPodmanPrefix(mc.Name)
	listener, err := winio.ListenPipe(`\\.\pipe\`+pipeName, nil)
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()

	require.NoError(t, WSLStubber{}.RecoverAPIForwarding(mc))
}

// When the API named pipe is gone the recovery path must run. It fails
// later in this test because the machine has no runtime directory or
// win-sshproxy binary, which proves the dead-forwarder path was taken
// instead of the healthy early return.
func TestRecoverAPIForwardingAttemptsWhenPipeMissing(t *testing.T) {
	mc := &vmconfigs.MachineConfig{Name: fmt.Sprintf("machine-recover-%d", os.Getpid())}

	err := WSLStubber{}.RecoverAPIForwarding(mc)
	require.Error(t, err)
}
