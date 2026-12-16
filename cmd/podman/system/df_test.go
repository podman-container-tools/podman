package system

import (
	"bytes"
	stdjson "encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"go.podman.io/podman/v6/pkg/domain/entities"
)

func TestPrintVerboseFormat(t *testing.T) {
	reports := &entities.SystemDfReport{
		ImagesSize: 4096,
		Images: []*entities.SystemDfImageReport{{
			Repository: "localhost/test",
			Tag:        "latest",
			ImageID:    "image-id",
			Size:       4096,
			SharedSize: 1024,
			UniqueSize: 3072,
		}},
		Containers: []*entities.SystemDfContainerReport{{
			ContainerID: "container-id",
			RWSize:      512,
			Names:       "test-container",
		}},
		Volumes: []*entities.SystemDfVolumeReport{{
			VolumeName: "test-volume",
			Size:       2048,
		}},
	}
	for _, format := range []string{"json", "{{json .}}"} {
		t.Run(format, func(t *testing.T) {
			var output bytes.Buffer
			require.NoError(t, printVerboseFormat(&output, reports, format))
			var result entities.SystemDfReport
			require.NoError(t, stdjson.Unmarshal(output.Bytes(), &result))
			require.Equal(t, *reports, result)
			require.NotContains(t, output.String(), "Images space usage:")
		})
	}

	t.Run("template sees all sections at once", func(t *testing.T) {
		var output bytes.Buffer
		err := printVerboseFormat(&output, reports, `{{range .Images}}{{.Repository}}:{{.UniqueSize}}{{end}} {{range .Containers}}{{.Names}}:{{.RWSize}}{{end}} {{range .Volumes}}{{.VolumeName}}:{{.Size}}{{end}}`)
		require.NoError(t, err)
		require.Equal(t, "localhost/test:3072 test-container:512 test-volume:2048\n", output.String())
	})

	t.Run("image JSON supports Docker image identifiers and virtual size", func(t *testing.T) {
		var output bytes.Buffer
		require.NoError(t, printVerboseFormat(&output, reports, "{{json .Images}}"))
		var images []struct {
			ID          string
			VirtualSize string
			Size        int64
			UniqueSize  int64
		}
		require.NoError(t, stdjson.Unmarshal(output.Bytes(), &images))
		require.Len(t, images, 1)
		require.Equal(t, "sha256:image-id", images[0].ID)
		require.Equal(t, "4.096kB", images[0].VirtualSize)
		require.EqualValues(t, 4096, images[0].Size)
		require.EqualValues(t, 3072, images[0].UniqueSize)
	})

	t.Run("total image size", func(t *testing.T) {
		var output bytes.Buffer
		require.NoError(t, printVerboseFormat(&output, reports, "{{.ImagesSize}}"))
		require.Equal(t, "4096\n", output.String())
	})

	t.Run("already prefixed image ID", func(t *testing.T) {
		var output bytes.Buffer
		prefixed := &entities.SystemDfReport{
			Images: []*entities.SystemDfImageReport{{ImageID: "sha256:image-id"}},
		}
		require.NoError(t, printVerboseFormat(&output, prefixed, "{{range .Images}}{{.ID}}{{end}}"))
		require.Equal(t, "sha256:image-id\n", output.String())
	})

	t.Run("empty report", func(t *testing.T) {
		var output bytes.Buffer
		require.NoError(t, printVerboseFormat(&output, &entities.SystemDfReport{}, "{{json .Images}}"))
		require.Equal(t, "[]\n", output.String())
	})

	t.Run("empty report JSON uses empty arrays", func(t *testing.T) {
		var output bytes.Buffer
		empty := &entities.SystemDfReport{}
		require.NoError(t, printVerboseFormat(&output, empty, "json"))
		require.JSONEq(t, `{"ImagesSize":0,"Images":[],"Containers":[],"Volumes":[]}`, output.String())
		require.Nil(t, empty.Containers)
		require.Nil(t, empty.Volumes)
	})

	t.Run("invalid template", func(t *testing.T) {
		var output bytes.Buffer
		require.Error(t, printVerboseFormat(&output, reports, "{{"))
	})

	t.Run("unknown field", func(t *testing.T) {
		var output bytes.Buffer
		require.Error(t, printVerboseFormat(&output, reports, "{{.Unknown}}"))
	})
}

func TestDfFormatCompletion(t *testing.T) {
	previous := dfOptions
	t.Cleanup(func() { dfOptions = previous })
	complete, ok := dfSystemCommand.GetFlagCompletionFunc("format")
	require.True(t, ok)

	dfOptions.Verbose = true
	suggestions, _ := complete(dfSystemCommand, nil, "{{.")
	for _, field := range []string{"Images", "Containers", "Volumes", "ImagesSize"} {
		require.Contains(t, suggestions, "{{."+field+"}}")
	}
	require.NotContains(t, suggestions, "{{.RawSize}}")

	dfOptions.Verbose = false
	suggestions, _ = complete(dfSystemCommand, nil, "{{.")
	require.Contains(t, suggestions, "{{.RawSize}}")
	require.NotContains(t, suggestions, "{{.Images}}")
}
