package manifest

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/docker/go-units"
	"github.com/spf13/cobra"
	"go.podman.io/common/pkg/completion"
	"go.podman.io/common/pkg/report"
	"go.podman.io/podman/v6/cmd/podman/common"
	"go.podman.io/podman/v6/cmd/podman/registry"
	"go.podman.io/podman/v6/cmd/podman/utils"
	"go.podman.io/podman/v6/cmd/podman/validate"
	"go.podman.io/podman/v6/pkg/domain/entities"
)

type listFlagType struct {
	format    string
	noHeading bool
	noTrunc   bool
	quiet     bool
}

// listReporter represents one output row for `podman manifest list`.
// Formatting matches `podman images` (`imageReporter`) so output stays consistent.
type listReporter struct {
	Repository string
	Tag        string
	Digest     string
	summary    entities.ImageSummary
	noTrunc    bool
}

var (
	listCmd = &cobra.Command{
		Use:               "list [options]",
		Aliases:           []string{"ls"},
		Short:             "List manifest lists and image indexes in local storage",
		Long:              "List manifest lists and image indexes stored in local container storage.",
		RunE:              list,
		Args:              validate.NoArgs,
		ValidArgsFunction: completion.AutocompleteNone,
		Example: `podman manifest list
podman manifest list --format json
podman manifest ls
podman manifest ls --format "table {{.ID}} {{.Repository}} {{.Tag}}"`,
	}

	listFlag = listFlagType{}
)

func init() {
	registry.Commands = append(registry.Commands, registry.CliCommand{
		Command: listCmd,
		Parent:  manifestCmd,
	})

	flags := listCmd.Flags()

	formatFlagName := "format"
	flags.StringVar(&listFlag.format, formatFlagName, "table {{.Repository}}\t{{.Tag}}\t{{.ID}}\t{{.Created}}\t{{.Size}}", "Change the output format to JSON or a Go template")
	_ = listCmd.RegisterFlagCompletionFunc(formatFlagName, common.AutocompleteFormat(&listReporter{}))

	flags.BoolVarP(&listFlag.noHeading, "noheading", "n", false, "Do not print column headings")
	flags.BoolVar(&listFlag.noTrunc, "no-trunc", false, "Do not truncate output")
	flags.BoolVarP(&listFlag.quiet, "quiet", "q", false, "Display only manifest list IDs")
}

func (r listReporter) ID() string {
	id := strings.TrimPrefix(r.summary.ID, "sha256:")
	if !r.noTrunc && len(id) >= 12 {
		return id[:12]
	}
	return "sha256:" + id
}

func (r listReporter) created() time.Time {
	return time.Unix(r.summary.Created, 0).UTC()
}

func (r listReporter) Created() string {
	return units.HumanDuration(time.Since(r.created())) + " ago"
}

func (r listReporter) CreatedAt() string {
	return r.created().String()
}

func (r listReporter) CreatedSince() string {
	return r.Created()
}

func (r listReporter) CreatedTime() string {
	return r.CreatedAt()
}

func (r listReporter) Size() string {
	s := units.HumanSizeWithPrecision(float64(r.summary.Size), 3)
	j := strings.LastIndexFunc(s, unicode.IsNumber)
	return s[:j+1] + " " + s[j+1:]
}

func list(cmd *cobra.Command, _ []string) error {
	if listFlag.quiet && cmd.Flags().Changed("format") {
		return errors.New("quiet and format flags cannot be used together")
	}

	summaries, err := registry.ImageEngine().List(cmd.Context(), entities.ImageListOptions{
		Filter: []string{"manifest=true"},
	})
	if err != nil {
		return err
	}

	rows, err := buildManifestRows(summaries, listFlag.noTrunc)
	if err != nil {
		return err
	}

	switch {
	case report.IsJSON(listFlag.format):
		return writeManifestJSON(os.Stdout, rows)
	case listFlag.quiet:
		return writeManifestIDs(os.Stdout, rows)
	default:
		return outputTemplate(cmd, rows)
	}
}

func buildManifestRows(summaries []*entities.ImageSummary, noTrunc bool) ([]listReporter, error) {
	rows := make([]listReporter, 0, len(summaries))
	for _, e := range summaries {
		if len(e.RepoTags) > 0 {
			var tagged, untagged []listReporter
			for _, ref := range e.RepoTags {
				repo, tag, err := utils.TokenRepoTag(ref)
				if err != nil {
					return nil, fmt.Errorf("parsing repository tag: %q: %w", ref, err)
				}
				r := listReporter{
					Repository: repo,
					Tag:        tag,
					Digest:     e.Digest,
					summary:    *e,
					noTrunc:    noTrunc,
				}
				if tag == "<none>" {
					untagged = append(untagged, r)
				} else {
					tagged = append(tagged, r)
				}
			}
			// Only display "<none>" when no tagged name exists in RepoTags,
			// matching `podman images`.
			if len(tagged) > 0 {
				rows = append(rows, tagged...)
			} else {
				rows = append(rows, untagged[0])
			}
		} else {
			rows = append(rows, listReporter{
				Repository: "<none>",
				Tag:        "<none>",
				Digest:     e.Digest,
				summary:    *e,
				noTrunc:    noTrunc,
			})
		}
	}

	// Newest first, matching `podman images`.
	slices.SortStableFunc(rows, func(a, b listReporter) int {
		return cmp.Compare(b.summary.Created, a.summary.Created)
	})

	return rows, nil
}

func writeManifestIDs(w io.Writer, rows []listReporter) error {
	seen := make(map[string]struct{}, len(rows))
	for _, r := range rows {
		id := r.ID()
		if _, found := seen[id]; found {
			continue
		}
		seen[id] = struct{}{}
		if _, err := fmt.Fprintln(w, id); err != nil {
			return err
		}
	}
	return nil
}

func writeManifestJSON(w io.Writer, rows []listReporter) error {
	type jsonManifest struct {
		entities.ImageSummary
		Created    int64
		CreatedAt  string
		Repository string   `json:"Repository,omitempty"`
		Tag        string   `json:"Tag,omitempty"`
		RepoTags   []string `json:",omitempty"`
	}

	out := make([]jsonManifest, 0, len(rows))
	for _, r := range rows {
		m := jsonManifest{
			ImageSummary: r.summary,
			Created:      r.summary.Created,
			CreatedAt:    r.created().Format(time.RFC3339Nano),
			Repository:   r.Repository,
			Tag:          r.Tag,
		}
		// Redundant with Repository and Tag, matching `podman images --format json`.
		m.RepoTags = nil
		out = append(out, m)
	}

	b, err := json.MarshalIndent(out, "", "    ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}

func outputTemplate(cmd *cobra.Command, rows []listReporter) error {
	headers := report.Headers(listReporter{}, map[string]string{
		"ID":           "IMAGE ID",
		"Created":      "CREATED",
		"CreatedAt":    "CREATED AT",
		"CreatedSince": "CREATED",
		"CreatedTime":  "CREATED AT",
		"Size":         "SIZE",
	})

	rpt := report.New(os.Stdout, cmd.Name())
	defer rpt.Flush()

	var err error
	if cmd.Flags().Changed("format") {
		rpt, err = rpt.Parse(report.OriginUser, listFlag.format)
	} else {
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
	return rpt.Execute(rows)
}
