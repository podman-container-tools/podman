package artifact

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/docker/go-units"
	imgspecv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/spf13/cobra"
	"go.podman.io/common/pkg/completion"
	libartTypes "go.podman.io/common/pkg/libartifact/types"
	"go.podman.io/common/pkg/report"
	"go.podman.io/image/v5/docker/reference"
	"go.podman.io/podman/v6/cmd/podman/common"
	"go.podman.io/podman/v6/cmd/podman/registry"
	"go.podman.io/podman/v6/cmd/podman/validate"
	"go.podman.io/podman/v6/pkg/domain/entities"
)

var (
	listCmd = &cobra.Command{
		Use:               "ls [options]",
		Aliases:           []string{"list"},
		Short:             "List OCI artifacts",
		Long:              "List OCI artifacts in local store",
		RunE:              list,
		Args:              validate.NoArgs,
		ValidArgsFunction: completion.AutocompleteNone,
		Example:           `podman artifact ls`,
	}
	listFlag = listFlagType{}
)

type listFlagType struct {
	format    string
	noHeading bool
	noTrunc   bool
	quiet     bool
}

type artifactListOutput struct {
	Digest       string
	Repository   string
	Size         string
	sizeBytes    int64
	Tag          string
	created      time.Time
	VirtualSize  string
	virtualBytes int64
}

// Created returns human-readable elapsed time since artifact was created
func (a artifactListOutput) Created() string {
	if a.created.IsZero() {
		return ""
	}
	return units.HumanDuration(time.Since(a.created)) + " ago"
}

// CreatedAt returns the full timestamp string of when the artifact was created
func (a artifactListOutput) CreatedAt() string {
	if a.created.IsZero() {
		return ""
	}
	return a.created.String()
}

var defaultArtifactListOutputFormat = "{{range .}}{{.Repository}}\t{{.Tag}}\t{{.Digest}}\t{{.Created}}\t{{.Size}}\n{{end -}}"

func init() {
	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: listCmd,
		Parent:  artifactCmd,
	})
	flags := listCmd.Flags()
	formatFlagName := "format"
	flags.StringVar(&listFlag.format, formatFlagName, defaultArtifactListOutputFormat, "Format volume output using JSON or a Go template")
	_ = listCmd.RegisterFlagCompletionFunc(formatFlagName, common.AutocompleteFormat(&artifactListOutput{}))
	flags.BoolVarP(&listFlag.noHeading, "noheading", "n", false, "Do not print column headings")
	flags.BoolVar(&listFlag.noTrunc, "no-trunc", false, "Do not truncate output")
	flags.BoolVarP(&listFlag.quiet, "quiet", "q", false, "Display only artifact digests")
}

func list(cmd *cobra.Command, _ []string) error {
	if listFlag.quiet && cmd.Flags().Changed("format") {
		return errors.New("quiet and format flags cannot be used together")
	}

	reports, err := registry.ImageEngine().ArtifactList(cmd.Context(), entities.ArtifactListOptions{})
	if err != nil {
		return err
	}

	artifacts := make([]artifactListOutput, 0)
	for _, lr := range reports {
		var (
			repoName string
			tag      string
		)
		artifactName, err := lr.Artifact.GetName()
		if err != nil {
			// Legacy unnamed entries have no reference name. Show them as
			// <none> instead of failing the whole listing.
			if !errors.Is(err, libartTypes.ErrArtifactUnnamed) {
				return err
			}
			repoName = "<none>"
			tag = "<none>"
		} else {
			repo, err := reference.Parse(artifactName)
			if err != nil {
				return err
			}
			named, ok := repo.(reference.Named)
			if !ok {
				return fmt.Errorf("%q is an invalid artifact name", artifactName)
			}
			repoName = named.Name()
			if tagged, ok := named.(reference.Tagged); ok {
				tag = tagged.Tag()
			}
		}

		// Note: Right now we only support things that are single manifests
		// We should certainly expand this support for things like arch, etc
		// as we move on
		artifactHash := lr.Artifact.Digest.Encoded()[0:12]
		// If the user does not want truncated hashes
		if listFlag.noTrunc {
			artifactHash = lr.Artifact.Digest.Encoded()
		}

		var createdTime time.Time
		createdAnnotation, ok := lr.Manifest.Annotations[imgspecv1.AnnotationCreated]
		if ok {
			createdTime, err = time.Parse(time.RFC3339Nano, createdAnnotation)
			if err != nil {
				return err
			}
		}

		artifacts = append(artifacts, artifactListOutput{
			Digest:       artifactHash,
			Repository:   repoName,
			Size:         units.HumanSize(float64(lr.Artifact.TotalSizeBytes())),
			sizeBytes:    lr.Artifact.TotalSizeBytes(),
			Tag:          tag,
			created:      createdTime,
			VirtualSize:  fmt.Sprintf("%d", lr.Artifact.TotalSizeBytes()),
			virtualBytes: lr.Artifact.TotalSizeBytes(),
		})
	}

	if listFlag.quiet {
		quietOut(artifacts)
		return nil
	}

	switch {
	case report.IsJSON(listFlag.format):
		return writeJSON(artifacts)
	default:
		return writeTemplate(cmd, artifacts)
	}
}

func quietOut(listed []artifactListOutput) {
	for _, a := range listed {
		fmt.Println(a.Digest)
	}
}

func writeJSON(artifacts []artifactListOutput) error {
	type artifact struct {
		Repository string `json:"Repository,omitempty"`
		CreatedAt  string
		Size       int64
		Tag        string `json:"Tag,omitempty"`
		Digest     string
	}

	arti := make([]artifact, 0, len(artifacts))

	for _, e := range artifacts {
		var a artifact
		a.Repository = e.Repository
		a.CreatedAt = e.created.Format(time.RFC3339Nano)
		a.Size = e.sizeBytes
		a.Repository = e.Repository
		a.Tag = e.Tag
		a.Digest = e.Digest

		arti = append(arti, a)
	}

	prettyJSON, err := json.MarshalIndent(arti, "", "    ")
	if err != nil {
		return err
	}
	fmt.Println(string(prettyJSON))
	return nil
}

func writeTemplate(cmd *cobra.Command, artifacts []artifactListOutput) error {
	var err error

	headers := report.Headers(artifactListOutput{}, map[string]string{
		"REPOSITORY": "REPOSITORY",
		"Tag":        "TAG",
		"Created":    "CREATED",
		"Size":       "SIZE",
		"Digest":     "DIGEST",
	})

	rpt := report.New(os.Stdout, cmd.Name())
	defer rpt.Flush()

	switch {
	case cmd.Flag("format").Changed:
		rpt, err = rpt.Parse(report.OriginUser, listFlag.format)
	default:
		rpt, err = rpt.Parse(report.OriginPodman, listFlag.format)
	}
	if err != nil {
		return err
	}

	if rpt.RenderHeaders && !listFlag.noHeading {
		if err := rpt.Execute(headers); err != nil {
			return fmt.Errorf("failed to write report column headers: %w", err)
		}
	}
	return rpt.Execute(artifacts)
}
