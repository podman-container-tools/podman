//go:build !remote && (linux || freebsd)

package compat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/mux"
	dockerContainer "github.com/moby/moby/api/types/container"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/podman/v6/libpod"
	"go.podman.io/podman/v6/pkg/api/handlers"
)

func TestIncludeImageManifestDescriptor(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    bool
	}{{"1.47", false}, {"1.48", true}, {"1.52", true}, {"", true}} {
		r := httptest.NewRequest(http.MethodGet, "/containers/json", nil)
		if tc.version != "" {
			r = mux.SetURLVars(r, map[string]string{"version": tc.version})
		}
		assert.Equal(t, tc.want, includeImageManifestDescriptor(r), "version=%q", tc.version)
	}
}

func TestContainerImageManifestDescriptorEdgeCases(t *testing.T) {
	var nilRuntime *libpod.Runtime
	assert.Nil(t, containerImageManifestDescriptor(context.Background(), nil, nil, nil))
	assert.Nil(t, nilRuntime.ImageManifestDescriptor(context.Background(), "abc"))
}

func TestImageManifestDescriptorJSONOmitEmpty(t *testing.T) {
	desc := &ocispec.Descriptor{
		MediaType:   ocispec.MediaTypeImageManifest,
		Digest:      digest.FromString("m"),
		Size:        128,
		Platform:    &ocispec.Platform{OS: "linux", Architecture: "amd64"},
		Annotations: map[string]string{"org.opencontainers.image.title": "demo"},
	}
	for i, v := range []any{
		handlers.Container{},
		handlers.Container{Summary: dockerContainer.Summary{ImageManifestDescriptor: desc}},
		handlers.LegacyImageInspect{}, //nolint:staticcheck // Deprecated type kept for compat < v1.52
		handlers.LegacyImageInspect{InspectResponse: dockerContainer.InspectResponse{ImageManifestDescriptor: desc}}, //nolint:staticcheck // Deprecated type kept for compat < v1.52
	} {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		var m map[string]any
		require.NoError(t, json.Unmarshal(b, &m))
		rawDesc, ok := m["ImageManifestDescriptor"]
		assert.Equal(t, i%2 == 1, ok)
		if ok {
			assert.Equal(t, map[string]any{
				"mediaType":   desc.MediaType,
				"digest":      desc.Digest.String(),
				"size":        float64(128),
				"platform":    map[string]any{"os": "linux", "architecture": "amd64"},
				"annotations": map[string]any{"org.opencontainers.image.title": "demo"},
			}, rawDesc)
		}
	}
}
