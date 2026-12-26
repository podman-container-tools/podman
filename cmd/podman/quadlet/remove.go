package quadlet

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"go.podman.io/podman/v6/cmd/podman/common"
	"go.podman.io/podman/v6/cmd/podman/registry"
	"go.podman.io/podman/v6/cmd/podman/utils"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/pkg/domain/entities"
)

var (
	quadletRmDescription = `Remove one or more installed Quadlets from the current user`

	quadletRmCmd = &cobra.Command{
		Use:               "rm [options] [QUADLET|APPLICATION...]",
		Short:             "Remove Quadlets",
		Long:              quadletRmDescription,
		RunE:              rm,
		Args:              rmArgs,
		ValidArgsFunction: common.AutocompleteQuadlets,
		Example: `podman quadlet rm test.container
podman quadlet rm --force mysql.container
podman quadlet rm --all --reload-systemd=false
podman quadlet rm --recursive app`,
	}

	removeOptions entities.QuadletRemoveOptions
)

func rmFlags(cmd *cobra.Command) {
	flags := cmd.Flags()

	flags.BoolVarP(&removeOptions.Force, "force", "f", false, "Remove active quadlets")
	flags.BoolVarP(&removeOptions.All, "all", "a", false, "Remove all Quadlets for the current user")
	flags.BoolVarP(&removeOptions.Ignore, "ignore", "i", false, "Do not error for Quadlets that do not exist")
	flags.BoolVar(&removeOptions.ReloadSystemd, "reload-systemd", true, "Reload systemd after removal")
	flags.BoolVar(&removeOptions.Recursive, "recursive", false, "Remove all Quadlets belonging to the specified application and its directory")
	flags.StringVar(&removeOptions.Application, "application", "", "Only remove the Quadlet that belongs to the specified application; use to disambiguate Quadlet names that match multiple Quadlet files")
}

// rmArgs validates the arguments of `podman quadlet rm`. Like other removal
// commands, --all must not be combined with Quadlet or application names or
// with --application, and at least one name is required otherwise.
func rmArgs(_ *cobra.Command, args []string) error {
	if removeOptions.All {
		if len(args) > 0 {
			return errors.New("no arguments are needed with --all")
		}
		if removeOptions.Application != "" {
			return errors.New("--application cannot be used with --all")
		}
		return nil
	}
	if len(args) < 1 {
		return errors.New("at least one quadlet file must be selected")
	}
	return nil
}

func init() {
	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: quadletRmCmd,
		Parent:  quadletCmd,
	})
	rmFlags(quadletRmCmd)
}

func rm(cmd *cobra.Command, args []string) error {
	// Consistent with other removal commands, --force implies --ignore.
	if removeOptions.Force {
		removeOptions.Ignore = true
	}

	var errs utils.OutputErrors
	removeReport, err := registry.ContainerEngine().QuadletRemove(cmd.Context(), args, removeOptions)
	if err != nil {
		errs = append(errs, fmt.Errorf("unable to remove Quadlet: %w", err))
	}
	// We can get a report back even if err != nil if systemd reload failed
	if removeReport != nil {
		for _, rq := range removeReport.Removed {
			fmt.Println(rq)
		}
		for quadlet, quadletErr := range removeReport.Errors {
			// Consistent with other removal commands, removing a
			// non-existent Quadlet or application exits with code 1.
			if errors.Is(quadletErr, define.ErrNoSuchQuadlet) {
				registry.SetExitCode(1)
			}
			errs = append(errs, fmt.Errorf("unable to remove Quadlet %s: %w", quadlet, quadletErr))
		}
		if err == nil && len(removeReport.Errors) > 0 {
			errs = append(errs, errors.New("some quadlets could not be removed"))
		}
	}
	return errs.PrintErrors()
}
