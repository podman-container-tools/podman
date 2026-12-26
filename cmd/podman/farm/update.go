package farm

import (
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	"go.podman.io/common/pkg/completion"
	"go.podman.io/common/pkg/config"
	"go.podman.io/podman/v6/cmd/podman/common"
	"go.podman.io/podman/v6/cmd/podman/registry"
	"go.podman.io/podman/v6/cmd/podman/validate"
)

var (
	farmUpdateDescription = `Update an existing farm by adding a connection, removing a connection, or changing it to the default farm.`
	updateCommand         = &cobra.Command{
		Use:                "update [options] FARM",
		Short:              "Update an existing farm",
		Long:               farmUpdateDescription,
		PersistentPreRunE:  validate.NoOp,
		RunE:               farmUpdate,
		PersistentPostRunE: validate.NoOp,
		Args:               cobra.ExactArgs(1),
		ValidArgsFunction:  common.AutoCompleteFarms,
		Example: `podman farm update --add con1 farm1
podman farm update --remove con2 farm2
podman farm update --default farm3`,
	}

	// Temporary struct to hold cli values.
	updateOpts = struct {
		Add     []string
		Remove  []string
		Default bool
	}{}
)

func init() {
	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: updateCommand,
		Parent:  farmCmd,
	})
	flags := updateCommand.Flags()

	addFlagName := "add"
	flags.StringSliceVarP(&updateOpts.Add, addFlagName, "a", nil, "add system connection(s) to farm")
	_ = updateCommand.RegisterFlagCompletionFunc(addFlagName, completion.AutocompleteNone)
	removeFlagName := "remove"
	flags.StringSliceVarP(&updateOpts.Remove, removeFlagName, "r", nil, "remove system connection(s) from farm")
	_ = updateCommand.RegisterFlagCompletionFunc(removeFlagName, completion.AutocompleteNone)
	defaultFlagName := "default"
	flags.BoolVarP(&updateOpts.Default, defaultFlagName, "d", false, "set the given farm as the default farm")
}

func farmUpdate(cmd *cobra.Command, args []string) error {
	farmName := args[0]

	defChanged := cmd.Flags().Changed("default")

	if len(updateOpts.Add) == 0 && len(updateOpts.Remove) == 0 && !defChanged {
		return fmt.Errorf("nothing to update for farm %q, please use the --add, --remove, or --default flags to update a farm", farmName)
	}

	err := config.EditConnectionConfig(func(cfg *config.ConnectionsFile) error {
		if len(cfg.Farm.List) == 0 {
			return errors.New("no farms are created at this time, there is nothing to update")
		}

		if _, ok := cfg.Farm.List[farmName]; !ok {
			return fmt.Errorf("cannot update farm, %q farm doesn't exist", farmName)
		}

		if defChanged {
			// Change the default to the given farm if --default=true
			if updateOpts.Default {
				cfg.Farm.Default = farmName
			} else {
				// if --default=false, user doesn't want any farms to be default so clear the DefaultFarm
				cfg.Farm.Default = ""
			}
		}

		if val, ok := cfg.Farm.List[farmName]; ok {
			for _, cRemove := range updateOpts.Remove {
				if !slices.Contains(val, cRemove) {
					return fmt.Errorf("cannot remove from farm, %q is not a connection in the farm", cRemove)
				}
			}

			// Keep the order of the farm's connections: drop the removed
			// ones and append the added ones.
			updatedConnections := make([]string, 0, len(val)+len(updateOpts.Add))
			for _, c := range val {
				if !slices.Contains(updateOpts.Remove, c) && !slices.Contains(updatedConnections, c) {
					updatedConnections = append(updatedConnections, c)
				}
			}

			for _, cAdd := range updateOpts.Add {
				if _, ok := cfg.Connection.Connections[cAdd]; !ok {
					return fmt.Errorf("cannot add to farm, %q is not a system connection", cAdd)
				}
				if !slices.Contains(updatedConnections, cAdd) {
					updatedConnections = append(updatedConnections, cAdd)
				}
			}
			cfg.Farm.List[farmName] = updatedConnections
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Printf("Farm %q updated\n", farmName)
	return nil
}
