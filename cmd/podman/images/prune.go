package images

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/docker/go-units"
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
	pruneDescription = `Removes dangling or unused images from local storage.`
	pruneCmd         = &cobra.Command{
		Use:               "prune [options]",
		Args:              validate.NoArgs,
		Short:             "Remove unused images",
		Long:              pruneDescription,
		RunE:              prune,
		ValidArgsFunction: completion.AutocompleteNone,
		Example:           `podman image prune`,
	}

	pruneOpts     = entities.ImagePruneOptions{}
	force         bool
	filter        = []string{}
	reservedSpace string
	maxUsedSpace  string
	minFreeSpace  string
)

func init() {
	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: pruneCmd,
		Parent:  buildxCmd,
	})

	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: pruneCmd,
		Parent:  imageCmd,
	})

	flags := pruneCmd.Flags()
	flags.BoolVarP(&pruneOpts.All, "all", "a", false, "Remove all images not in use by containers, not just dangling ones")
	flags.BoolVarP(&pruneOpts.BuildCache, "build-cache", "", false, "Remove persistent build cache created by --mount=type=cache")
	flags.BoolVarP(&pruneOpts.External, "external", "", false, "Remove images even when they are used by external containers (e.g., by build containers)")
	flags.BoolVarP(&force, "force", "f", false, "Do not prompt for confirmation")

	filterFlagName := "filter"
	flags.StringArrayVar(&filter, filterFlagName, []string{}, "Provide filter values (e.g. 'label=<key>=<value>')")
	_ = pruneCmd.RegisterFlagCompletionFunc(filterFlagName, common.AutocompletePruneFilters)

	reservedSpaceFlagName := "reserved-space"
	flags.StringVar(&reservedSpace, reservedSpaceFlagName, "", "Amount of disk space to keep for prunable images (e.g. '10GB')")
	_ = pruneCmd.RegisterFlagCompletionFunc(reservedSpaceFlagName, completion.AutocompleteNone)

	maxUsedSpaceFlagName := "max-used-space"
	flags.StringVar(&maxUsedSpace, maxUsedSpaceFlagName, "", "Maximum amount of disk space prunable images may use (e.g. '20GB')")
	_ = pruneCmd.RegisterFlagCompletionFunc(maxUsedSpaceFlagName, completion.AutocompleteNone)

	minFreeSpaceFlagName := "min-free-space"
	flags.StringVar(&minFreeSpace, minFreeSpaceFlagName, "", "Target amount of free disk space after pruning (e.g. '5GB')")
	_ = pruneCmd.RegisterFlagCompletionFunc(minFreeSpaceFlagName, completion.AutocompleteNone)

	pruneCmd.MarkFlagsMutuallyExclusive("build-cache", reservedSpaceFlagName)
	pruneCmd.MarkFlagsMutuallyExclusive("build-cache", maxUsedSpaceFlagName)
	pruneCmd.MarkFlagsMutuallyExclusive("build-cache", minFreeSpaceFlagName)
}

func prune(cmd *cobra.Command, _ []string) error {
	for _, s := range []struct {
		flag string
		val  string
		dest *int64
	}{
		{"reserved-space", reservedSpace, &pruneOpts.ReservedSpace},
		{"max-used-space", maxUsedSpace, &pruneOpts.MaxUsedSpace},
		{"min-free-space", minFreeSpace, &pruneOpts.MinFreeSpace},
	} {
		if s.val == "" {
			continue
		}
		size, err := units.RAMInBytes(s.val)
		if err != nil {
			return fmt.Errorf("invalid value for --%s: %w", s.flag, err)
		}
		*s.dest = size
	}

	if !force {
		reader := bufio.NewReader(os.Stdin)
		fmt.Printf("%s", createPruneWarningMessage(pruneOpts))
		answer, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		if strings.ToLower(answer)[0] != 'y' {
			return nil
		}
	}
	filterMap, err := parse.FilterArgumentsIntoFilters(filter)
	if err != nil {
		return err
	}
	for k, v := range filterMap {
		for _, val := range v {
			pruneOpts.Filter = append(pruneOpts.Filter, fmt.Sprintf("%s=%s", k, val))
		}
	}
	results, err := registry.ImageEngine().Prune(cmd.Context(), pruneOpts)
	if err != nil {
		return err
	}

	return utils.PrintImagePruneResults(results, false)
}

func createPruneWarningMessage(pruneOpts entities.ImagePruneOptions) string {
	question := "Are you sure you want to continue? [y/N] "
	var limits string
	if pruneOpts.ReservedSpace != 0 || pruneOpts.MaxUsedSpace != 0 || pruneOpts.MinFreeSpace != 0 {
		limits = "Only enough of them to satisfy the space limits will be removed, oldest first.\n"
	}
	if pruneOpts.All {
		return "WARNING! This command removes all images without at least one container associated with them.\n" + limits + question
	}
	return "WARNING! This command removes all dangling images.\n" + limits + question
}
