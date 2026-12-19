//go:build windows

package system

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/podman/v6/cmd/podman/registry"
)

// The ensure-api-forwarding command is an internal interface for installers
// and must stay hidden from help output.
func TestEnsureAPIForwardingCommandIsHidden(t *testing.T) {
	assert.True(t, ensureAPIForwardingCommand.Hidden)
	assert.Equal(t, "ensure-api-forwarding", ensureAPIForwardingCommand.Use)

	var sawCommand bool
	for _, c := range registry.Commands {
		switch c.Command {
		case ensureAPIForwardingCommand:
			sawCommand = true
			assert.Same(t, systemCmd, c.Parent)
		}
	}
	require.True(t, sawCommand, "ensure-api-forwarding command not registered")
}
