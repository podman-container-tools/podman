//go:build windows

package system

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/podman/v6/cmd/podman/registry"
)

// The helper command group and its subcommands are internal interfaces for
// installers and must stay hidden from help output.
func TestHelperCommandsAreHidden(t *testing.T) {
	assert.True(t, helperCmd.Hidden)
	assert.Equal(t, "helper", helperCmd.Use)
	assert.True(t, helperRestartCommand.Hidden)
	assert.Equal(t, "restart", helperRestartCommand.Use)

	var sawHelper, sawRestart bool
	for _, c := range registry.Commands {
		switch c.Command {
		case helperCmd:
			sawHelper = true
			assert.Same(t, systemCmd, c.Parent)
		case helperRestartCommand:
			sawRestart = true
			assert.Same(t, helperCmd, c.Parent)
		}
	}
	require.True(t, sawHelper, "helper command not registered")
	require.True(t, sawRestart, "helper restart command not registered")
}
