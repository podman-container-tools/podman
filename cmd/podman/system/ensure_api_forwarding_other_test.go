//go:build !windows

package system

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.podman.io/podman/v6/cmd/podman/registry"
)

// The ensure-api-forwarding command is an internal interface for the Windows
// installer and must not be registered on other platforms.
func TestEnsureAPIForwardingCommandAbsent(t *testing.T) {
	for _, c := range registry.Commands {
		if c.Parent == systemCmd && c.Command != nil && c.Command.Use == "ensure-api-forwarding" {
			assert.Fail(t, "ensure-api-forwarding command must not be registered on this platform")
		}
	}
}
