//go:build windows

package system

import (
	"github.com/spf13/cobra"
	"go.podman.io/podman/v6/cmd/podman/registry"
	"go.podman.io/podman/v6/cmd/podman/validate"
)

// helperCmd groups hidden commands invoked by installers and other internal
// tooling. It is not shown in help output.
var helperCmd = &cobra.Command{
	Use:   "helper",
	Short: "Internal helper commands",
	RunE:  validate.SubCommandExists,
	// Skip creating engines; helper subcommands manage host processes
	// directly and must not require a running Podman API.
	PersistentPreRunE:  validate.NoOp,
	PersistentPostRunE: validate.NoOp,
	Hidden:             true,
}

func init() {
	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: helperCmd,
		Parent:  systemCmd,
	})
}
