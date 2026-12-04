package images

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"go.podman.io/common/pkg/completion"
	"go.podman.io/common/pkg/report"
	"go.podman.io/podman/v6/cmd/podman/common"
	"go.podman.io/podman/v6/cmd/podman/registry"
	"go.podman.io/podman/v6/pkg/domain/entities"
)

var (
	noHeading            bool
	showTrustDescription = "Display trust policy for the system"
	showTrustCommand     = &cobra.Command{
		Annotations:       map[string]string{registry.EngineMode: registry.ABIMode},
		Use:               "show [options] [REGISTRY]",
		Short:             "Display trust policy for the system",
		Long:              showTrustDescription,
		RunE:              showTrust,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: common.AutocompleteRegistries,
		Example:           "",
	}
)

var (
	showTrustOptions entities.ShowTrustOptions
	showFormat       string
)

// trustReporter lists the fields that --format offers for completion and
// table headers. Keys is left out because 'image trust show' never fills it.
type trustReporter struct {
	Transport      string
	Name           string
	RepoName       string
	Type           string
	GPGId          string
	SignatureStore string
}

func init() {
	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: showTrustCommand,
		Parent:  trustCmd,
	})
	showFlags := showTrustCommand.Flags()
	showFlags.BoolVarP(&showTrustOptions.JSON, "json", "j", false, "Output as json")
	showFlags.StringVar(&showTrustOptions.PolicyPath, "signature-policy", "", "Path to a signature-policy file")
	_ = showTrustCommand.RegisterFlagCompletionFunc("signature-policy", completion.AutocompleteDefault)
	showFlags.BoolVar(&showTrustOptions.Raw, "raw", false, "Output raw policy file")
	showFlags.StringVar(&showTrustOptions.RegistryPath, "registrypath", "", "")
	showFlags.BoolVarP(&noHeading, "noheading", "n", false, "Do not print column headings")
	showFlags.StringVar(&showFormat, "format", "", "Change the output format to JSON or a Go template")
	_ = showTrustCommand.RegisterFlagCompletionFunc("format", common.AutocompleteFormat(&trustReporter{}))
	_ = showFlags.MarkHidden("registrypath")
}

func showTrust(cmd *cobra.Command, args []string) error {
	formatSet := cmd.Flags().Changed("format")
	if formatSet && showTrustOptions.JSON {
		return errors.New("format and json flags cannot be used together")
	}
	if formatSet && showTrustOptions.Raw {
		return errors.New("format and raw flags cannot be used together")
	}

	trustReport, err := registry.ImageEngine().ShowTrust(cmd.Context(), args, showTrustOptions)
	if err != nil {
		return err
	}

	switch {
	case showTrustOptions.Raw:
		fmt.Println(string(trustReport.Raw))
		return nil
	case showTrustOptions.JSON || (formatSet && report.IsJSON(showFormat)):
		b, err := json.MarshalIndent(trustReport.Policies, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	rpt := report.New(os.Stdout, cmd.Name())
	defer rpt.Flush()

	hdrs := report.Headers(trustReporter{}, map[string]string{
		"Transport":      "Transport",
		"RepoName":       "Name",
		"Type":           "Type",
		"GPGId":          "Id",
		"SignatureStore": "Store",
	})
	if formatSet {
		rpt, err = rpt.Parse(report.OriginUser, showFormat)
	} else {
		rpt, err = rpt.Parse(report.OriginPodman,
			"{{range . }}{{.Transport}}\t{{.RepoName}}\t{{.Type}}\t{{.GPGId}}\t{{.SignatureStore}}\n{{end -}}")
	}
	if err != nil {
		return err
	}
	if rpt.RenderHeaders && !noHeading {
		if err := rpt.Execute(hdrs); err != nil {
			return err
		}
	}
	return rpt.Execute(trustReport.Policies)
}
