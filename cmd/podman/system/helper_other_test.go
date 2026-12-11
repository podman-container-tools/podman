//go:build !windows

package system

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.podman.io/podman/v6/cmd/podman/registry"
)

// The helper command group and its subcommands are internal interfaces for
// the Windows installer and must not be registered on other platforms.
func TestHelperCommandsAbsent(t *testing.T) {
	for _, c := range registry.Commands {
		if c.Parent == systemCmd && c.Command != nil && c.Command.Use == "helper" {
			assert.Fail(t, "helper command must not be registered on this platform")
		}
	}
}
