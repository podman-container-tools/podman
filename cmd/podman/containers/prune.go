package containers

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"go.podman.io/common/pkg/completion"
	"go.podman.io/podman/v6/cmd/podman/common"
	"go.podman.io/podman/v6/cmd/podman/parse"
	"go.podman.io/podman/v6/cmd/podman/registry"
	"go.podman.io/podman/v6/cmd/podman/utils"
	"go.podman.io/podman/v6/cmd/podman/validate"
	"go.podman.io/podman/v6/pkg/domain/entities"
)

var (
	pruneDescription = `podman container prune

	Removes all non running containers, or external storage containers with --external`
	pruneCommand = &cobra.Command{
		Use:               "prune [options]",
		Short:             "Remove all non running containers",
		Long:              pruneDescription,
		RunE:              prune,
		ValidArgsFunction: completion.AutocompleteNone,
		Example:           `podman container prune --external --filter until=24h`,
		Args:              validate.NoArgs,
	}
	force         bool
	pruneExternal bool
	filter        = []string{}
)

func init() {
	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: pruneCommand,
		Parent:  containerCmd,
	})
	flags := pruneCommand.Flags()
	flags.BoolVarP(&force, "force", "f", false, "Do not prompt for confirmation.  The default is false")
	flags.BoolVar(&pruneExternal, "external", false, "Remove containers in storage not controlled by Podman (e.g. Buildah containers)")
	filterFlagName := "filter"
	flags.StringArrayVar(&filter, filterFlagName, []string{}, "Provide filter values (e.g. 'label=<key>=<value>')")
	_ = pruneCommand.RegisterFlagCompletionFunc(filterFlagName, common.AutocompletePruneFilters)
}

func prune(cmd *cobra.Command, _ []string) error {
	var (
		pruneOptions = entities.ContainerPruneOptions{External: pruneExternal}
		err          error
	)
	if !force {
		reader := bufio.NewReader(os.Stdin)
		if pruneExternal {
			fmt.Println("WARNING! This will remove all external containers not controlled by Podman.")
			fmt.Println("Podman cannot tell whether another tool, such as Buildah, is still using them.")
		} else {
			fmt.Println("WARNING! This will remove all non running containers.")
		}
		fmt.Print("Are you sure you want to continue? [y/N] ")
		answer, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		if strings.ToLower(answer)[0] != 'y' {
			return nil
		}
	}

	pruneOptions.Filters, err = parse.FilterArgumentsIntoFilters(filter)
	if err != nil {
		return err
	}
	responses, err := registry.ContainerEngine().ContainerPrune(cmd.Context(), pruneOptions)
	if err != nil {
		return err
	}
	return utils.PrintContainerPruneResults(responses, false)
}
