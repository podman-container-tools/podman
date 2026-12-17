package connection

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	"go.podman.io/common/pkg/config"
	"go.podman.io/podman/v6/cmd/podman/common"
	"go.podman.io/podman/v6/cmd/podman/registry"
	"go.podman.io/podman/v6/cmd/podman/system"
)

// Skip creating engines since this command will obtain connection information to said engines
var renameCmd = &cobra.Command{
	Use:               "rename OLD NEW",
	Aliases:           []string{"mv"},
	Args:              cobra.ExactArgs(2),
	Short:             "Rename \"old\" to \"new\"",
	Long:              `Rename destination for the Podman service from "old" to "new"`,
	ValidArgsFunction: common.AutocompleteSystemConnections,
	RunE:              rename,
	Example: `podman system connection rename laptop devl,
podman system connection mv laptop devl`,
}

func init() {
	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: renameCmd,
		Parent:  system.ConnectionCmd,
	})
}

func rename(_ *cobra.Command, args []string) error {
	return config.EditConnectionConfig(func(cfg *config.ConnectionsFile) error {
		if _, found := cfg.Connection.Connections[args[0]]; !found {
			return fmt.Errorf("%q destination is not defined. See \"podman system connection add ...\" to create a connection", args[0])
		}
		if args[0] == args[1] {
			return nil
		}

		cfg.Connection.Connections[args[1]] = cfg.Connection.Connections[args[0]]
		delete(cfg.Connection.Connections, args[0])

		if cfg.Connection.Default == args[0] {
			cfg.Connection.Default = args[1]
		}

		// Update farms that use the renamed connection
		for k, v := range cfg.Farm.List {
			index := slices.Index(v, args[0])
			if index == -1 {
				continue
			}
			if slices.Contains(v, args[1]) {
				cfg.Farm.List[k] = slices.Delete(v, index, index+1)
			} else {
				v[index] = args[1]
			}
		}

		return nil
	})
}
