//go:build windows

package system

import (
	"github.com/spf13/cobra"
	"go.podman.io/podman/v6/cmd/podman/registry"
	"go.podman.io/podman/v6/cmd/podman/validate"
	"go.podman.io/podman/v6/pkg/machine/shim"
)

// helperRestartCommand restarts API forwarding for running machines whose
// forwarding process was interrupted, for example by an MSI upgrade that
// terminated win-sshproxy while the WSL VM kept running. It is invoked by
// the Windows installer as a post-install action and is not intended for
// manual use.
var helperRestartCommand = &cobra.Command{
	Use:    "restart",
	Short:  "Restart API forwarding for running machines. For internal use by installers.",
	Args:   validate.NoArgs,
	Hidden: true,
	RunE: func(_ *cobra.Command, _ []string) error {
		return shim.RecoverAPIForwarding()
	},
}

func init() {
	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: helperRestartCommand,
		Parent:  helperCmd,
	})
}
