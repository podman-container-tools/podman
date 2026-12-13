//go:build !remote && (linux || freebsd)

package libpod

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/common/libimage"
	"go.podman.io/image/v5/manifest"
	"go.podman.io/storage"
)

func Test_generateName(t *testing.T) {
	state, _ := getEmptySqliteState(t)

	r := &Runtime{
		state: state,
	}

	// Test that (*Runtime).generateName returns different names
	// if called twice.
	n1, _ := r.generateName()
	n2, _ := r.generateName()
	assert.NotEqual(t, n1, n2)
}

func TestGraphDriver(t *testing.T) {
	t.Run("store not initialized", func(t *testing.T) {
		r := &Runtime{}
		assert.Empty(t, r.GraphDriver())
	})

	// storage.conf does not have to set a driver: c/storage then selects
	// one when the store is opened, and the configured driver name stays
	// empty.  GraphDriver() has to return the driver that is really in use.
	t.Run("no driver configured", func(t *testing.T) {
		tmpDir := t.TempDir()
		opts := storage.StoreOptions{
			GraphRoot: filepath.Join(tmpDir, "root"),
			RunRoot:   filepath.Join(tmpDir, "runroot"),
			// Do not name a driver, but let c/storage select one
			// that works without privileges.
			GraphDriverPriority: []string{"vfs"},
		}
		store, err := storage.GetStore(opts)
		require.NoError(t, err)
		t.Cleanup(func() {
			_, _ = store.Shutdown(true)
		})
		r := &Runtime{store: store, storageConfig: opts}

		require.Empty(t, r.StorageConfig().GraphDriverName, "no driver is configured")
		driver := r.GraphDriver()
		assert.NotEmpty(t, driver)
		assert.Equal(t, store.GraphDriverName(), driver)

		// The per-image data directory is named after the driver in use.
		// This is where the API service stores uploaded manifest artifacts.
		image, err := store.CreateImage("", nil, "", "", nil)
		require.NoError(t, err)
		require.NoError(t, store.SetImageBigData(image.ID, "key", []byte("data"), nil))
		assert.DirExists(t, filepath.Join(r.GraphRoot(), driver+"-images", image.ID))
		assert.NoDirExists(t, filepath.Join(r.GraphRoot(), r.StorageConfig().GraphDriverName+"-images", image.ID))
	})

	t.Run("driver configured", func(t *testing.T) {
		tmpDir := t.TempDir()
		opts := storage.StoreOptions{
			GraphRoot:       filepath.Join(tmpDir, "root"),
			RunRoot:         filepath.Join(tmpDir, "runroot"),
			GraphDriverName: "vfs",
		}
		store, err := storage.GetStore(opts)
		require.NoError(t, err)
		t.Cleanup(func() {
			_, _ = store.Shutdown(true)
		})
		r := &Runtime{store: store, storageConfig: opts}

		assert.Equal(t, "vfs", r.GraphDriver())
	})
}

func TestRuntimeImageManifestDescriptor(t *testing.T) {
	tmpDir := t.TempDir()
	store, err := storage.GetStore(storage.StoreOptions{
		GraphRoot:       filepath.Join(tmpDir, "root"),
		RunRoot:         filepath.Join(tmpDir, "runroot"),
		GraphDriverName: "vfs",
	})
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = store.Shutdown(true) })

	libimg, err := libimage.RuntimeFromStore(store, nil)
	require.NoError(t, err)
	r := &Runtime{store: store, libimageRuntime: libimg}

	rawCfg := []byte(`{"os":"linux","architecture":"arm64","variant":"v8","rootfs":{"type":"layers"}}`)
	cfgDigest := digest.FromBytes(rawCfg)
	rawManifest, err := json.Marshal(ocispec.Manifest{
		MediaType:   ocispec.MediaTypeImageManifest,
		Config:      ocispec.Descriptor{MediaType: ocispec.MediaTypeImageConfig, Digest: cfgDigest, Size: int64(len(rawCfg))},
		Annotations: map[string]string{"from-manifest": "1"},
	})
	require.NoError(t, err)
	manifestDigest := digest.FromBytes(rawManifest)

	rawIndex, err := json.Marshal(ocispec.Index{
		MediaType: ocispec.MediaTypeImageIndex,
		Manifests: []ocispec.Descriptor{{
			MediaType:   ocispec.MediaTypeImageManifest,
			Digest:      manifestDigest,
			Size:        int64(len(rawManifest)),
			Annotations: map[string]string{"org.opencontainers.image.ref.name": "latest"},
		}},
	})
	require.NoError(t, err)
	indexDigest := digest.FromBytes(rawIndex)

	img, err := store.CreateImage(cfgDigest.Encoded(), nil, "", "", nil)
	require.NoError(t, err)
	require.NoError(t, store.SetImageBigData(img.ID, cfgDigest.String(), rawCfg, manifest.Digest))
	require.NoError(t, store.SetImageBigData(img.ID, storage.ImageDigestBigDataKey, rawManifest, manifest.Digest))
	require.NoError(t, store.SetImageBigData(img.ID, storage.ImageDigestManifestBigDataNamePrefix+"-"+manifestDigest.String(), rawManifest, manifest.Digest))
	require.NoError(t, store.SetImageBigData(img.ID, storage.ImageDigestManifestBigDataNamePrefix+"-"+indexDigest.String(), rawIndex, manifest.Digest))

	got := r.ImageManifestDescriptor(context.Background(), img.ID)
	require.Equal(t, &ocispec.Descriptor{
		MediaType: ocispec.MediaTypeImageManifest,
		Digest:    manifestDigest,
		Size:      int64(len(rawManifest)),
		Platform:  &ocispec.Platform{OS: "linux", Architecture: "arm64", Variant: "v8"},
		Annotations: map[string]string{
			"from-manifest":                     "1",
			"org.opencontainers.image.ref.name": "latest",
		},
	}, got)

	// Stored descriptor on Container returns a defensive copy and survives missing runtime.
	ctr := &Container{config: &ContainerConfig{ContainerRootFSConfig: ContainerRootFSConfig{RootfsImageManifestDescriptor: got}}}
	cloned := ctr.ImageManifestDescriptor()
	require.Equal(t, got, cloned)
	cloned.Annotations["mutated"] = "true"
	assert.NotContains(t, ctr.ImageManifestDescriptor().Annotations, "mutated")

	// Missing config blob must not panic and should omit Platform cleanly.
	osName, arch, variant := readImageManifestPlatform(store, "nonexistent", rawManifest, ocispec.MediaTypeImageManifest)
	assert.Empty(t, osName)
	assert.Empty(t, arch)
	assert.Empty(t, variant)
}

func TestBuildImageManifestDescriptor(t *testing.T) {
	raw := []byte(`{"schemaVersion":2}`)
	rawWithAnn := []byte(`{"schemaVersion":2,"annotations":{"org.opencontainers.image.title":"demo"}}`)
	for _, tc := range []struct {
		name, mediaType, os, arch, variant string
		raw                                []byte
		annotations                        map[string]string
		wantPlat                           *ocispec.Platform
		wantAnn                            map[string]string
	}{
		{"oci with manifest annotations", ocispec.MediaTypeImageManifest, "linux", "arm64", "v8", rawWithAnn, nil, &ocispec.Platform{OS: "linux", Architecture: "arm64", Variant: "v8"}, map[string]string{"org.opencontainers.image.title": "demo"}},
		{"explicit annotations", ocispec.MediaTypeImageManifest, "linux", "amd64", "", raw, map[string]string{"k": "v"}, &ocispec.Platform{OS: "linux", Architecture: "amd64"}, map[string]string{"k": "v"}},
		{"docker v2s2", manifest.DockerV2Schema2MediaType, "linux", "amd64", "", raw, nil, &ocispec.Platform{OS: "linux", Architecture: "amd64"}, nil},
		{"no platform", ocispec.MediaTypeImageManifest, "", "", "", raw, map[string]string{}, nil, nil},
		{"oci index", ocispec.MediaTypeImageIndex, "linux", "amd64", "", raw, nil, nil, nil},
		{"docker list", manifest.DockerV2ListMediaType, "linux", "amd64", "", raw, nil, nil, nil},
		{"empty raw", ocispec.MediaTypeImageManifest, "linux", "amd64", "", nil, nil, nil, nil},
		{"empty mediaType", "", "linux", "amd64", "", raw, nil, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildImageManifestDescriptor(tc.raw, tc.mediaType, tc.os, tc.arch, tc.variant, tc.annotations)
			require.NoError(t, err)
			if tc.name == "oci index" || tc.name == "docker list" || tc.name == "empty raw" || tc.name == "empty mediaType" {
				assert.Nil(t, got)
				return
			}
			require.Equal(t, &ocispec.Descriptor{
				MediaType:   tc.mediaType,
				Digest:      digest.FromBytes(tc.raw),
				Size:        int64(len(tc.raw)),
				Platform:    tc.wantPlat,
				Annotations: tc.wantAnn,
			}, got)
		})
	}
}
