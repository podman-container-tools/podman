//go:build !remote && (linux || freebsd)

package libpod

import (
	stdjson "encoding/json"
	"path/filepath"
	"testing"

	"github.com/opencontainers/go-digest"
	imageSpec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"
	"go.podman.io/image/v5/manifest"
	"go.podman.io/storage"
)

func TestReadLocalImageManifest(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.GetStore(storage.StoreOptions{
		GraphRoot:       filepath.Join(dir, "root"),
		RunRoot:         filepath.Join(dir, "run"),
		GraphDriverName: "vfs",
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := store.Shutdown(true)
		require.NoError(t, err)
	})

	layer := []byte("stored layer blob")
	layerDigest := digest.FromBytes(layer)
	missingDigest := digest.FromString("missing layer blob")
	config, err := stdjson.Marshal(imageSpec.Image{
		Platform: imageSpec.Platform{OS: "linux", Architecture: "amd64"},
		RootFS:   imageSpec.RootFS{Type: "layers", DiffIDs: []digest.Digest{layerDigest, missingDigest}},
	})
	require.NoError(t, err)
	configDigest := digest.FromBytes(config)
	m := manifest.OCI1FromComponents(
		imageSpec.Descriptor{MediaType: imageSpec.MediaTypeImageConfig, Digest: configDigest, Size: int64(len(config))},
		[]imageSpec.Descriptor{
			{MediaType: imageSpec.MediaTypeImageLayer, Digest: layerDigest, Size: int64(len(layer))},
			{MediaType: imageSpec.MediaTypeImageLayer, Digest: missingDigest, Size: 100},
		},
	)
	raw, err := m.Serialize()
	require.NoError(t, err)
	manifestDigest := digest.FromBytes(raw)
	img, err := store.CreateImage("", nil, "", "", &storage.ImageOptions{
		BigData: []storage.ImageBigDataOption{
			{Key: storage.ImageDigestBigDataKey, Data: raw, Digest: manifestDigest},
			{Key: configDigest.String(), Data: config, Digest: configDigest},
			{Key: layerDigest.String(), Data: layer, Digest: layerDigest},
		},
	})
	require.NoError(t, err)

	desc := imageSpec.Descriptor{
		MediaType: imageSpec.MediaTypeImageManifest,
		Digest:    manifestDigest,
		Size:      int64(len(raw)),
	}
	t.Run("missing layers", func(t *testing.T) {
		info, err := readLocalImageManifest(t.Context(), store, nil, img, desc, raw, nil, false)
		require.NoError(t, err)
		require.False(t, info.Available)
		require.EqualValues(t, len(raw)+len(config)+len(layer), info.ContentSize)
		require.Zero(t, info.UnpackedSize)
	})
	t.Run("fallback digest mismatch", func(t *testing.T) {
		other := desc
		other.Digest = digest.FromString("different manifest")
		info, err := readLocalImageManifest(t.Context(), store, nil, img, other, nil, nil, false)
		require.NoError(t, err)
		require.Equal(t, LocalImageManifest{ImageID: img.ID}, info)
	})
}
