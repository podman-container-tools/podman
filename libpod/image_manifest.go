//go:build !remote && (linux || freebsd)

package libpod

import (
	"context"
	stdjson "encoding/json"
	"errors"
	"os"
	"slices"

	"github.com/opencontainers/go-digest"
	imageSpec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/sirupsen/logrus"
	"go.podman.io/common/libimage"
	"go.podman.io/image/v5/manifest"
	storageTransport "go.podman.io/image/v5/storage"
	imageTypes "go.podman.io/image/v5/types"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/storage"
)

// LocalImageManifest describes the content available for a manifest in storage.
type LocalImageManifest struct {
	ImageID        string
	ContentSize    int64
	UnpackedSize   int64
	Available      bool
	Platform       *imageSpec.Platform
	NonImageConfig bool
}

// ReadLocalImageManifest reuses the manifest and size from an image already read.
func (r *Runtime) ReadLocalImageManifest(ctx context.Context, img *libimage.Image, desc imageSpec.Descriptor, raw []byte, imageSize int64) (LocalImageManifest, error) {
	if r.store == nil {
		return LocalImageManifest{}, define.ErrStoreNotInitialized
	}
	return readLocalImageManifest(ctx, r.store, r.SystemContext(), img.StorageImage(), desc, raw, &imageSize, false)
}

// LookupLocalImageManifest looks up a child manifest by digest. If no complete
// copy is available, it reports the copy with the most local content.
func (r *Runtime) LookupLocalImageManifest(ctx context.Context, desc imageSpec.Descriptor, attestation bool) (LocalImageManifest, error) {
	if r.store == nil {
		return LocalImageManifest{}, define.ErrStoreNotInitialized
	}
	images, err := r.store.ImagesByDigest(desc.Digest)
	if err != nil {
		return LocalImageManifest{}, err
	}
	sys := r.SystemContext()
	var best LocalImageManifest
	for _, img := range images {
		info, err := readLocalImageManifest(ctx, r.store, sys, img, desc, nil, nil, attestation)
		if libimage.ErrorIsImageUnknown(err) {
			continue
		}
		if err != nil {
			logrus.Warnf("Skipping local copy of manifest %q in image %q: %v", desc.Digest, img.ID, err)
			continue
		}
		if info.Available {
			return info, nil
		}
		if info.ContentSize > best.ContentSize {
			best = info
		}
	}
	return best, nil
}

func readLocalImageManifest(ctx context.Context, store storage.Store, sys *imageTypes.SystemContext, img *storage.Image, desc imageSpec.Descriptor, raw []byte, imageSize *int64, attestation bool) (LocalImageManifest, error) {
	info := LocalImageManifest{ImageID: img.ID}
	ref, err := storageTransport.Transport.ParseStoreReference(store, "@"+img.ID)
	if err != nil {
		return info, err
	}
	src, err := ref.NewImageSource(ctx, sys)
	if errors.Is(err, storageTransport.ErrNoSuchImage) || libimage.ErrorIsImageUnknown(err) {
		return info, nil
	}
	if err != nil {
		return info, err
	}
	defer src.Close()

	var instance *digest.Digest
	if raw == nil {
		raw, instance, err = readManifestByDigest(ctx, src, desc.Digest)
		if err != nil || raw == nil {
			return info, err
		}
	}
	info.ContentSize = int64(len(raw))
	if manifest.MIMETypeIsMultiImage(desc.MediaType) {
		return info, nil
	}
	m, err := manifest.FromBlob(raw, desc.MediaType)
	if err != nil {
		return info, err
	}
	configInfo := m.ConfigInfo()
	var rawConfig []byte
	if configInfo.Digest != "" {
		rawConfig, err = store.ImageBigData(img.ID, configInfo.Digest.String())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return info, err
		}
		info.ContentSize += int64(len(rawConfig))
	}
	configAvailable := configInfo.Digest == "" || rawConfig != nil

	blobSize, allBlobs, err := storedManifestLayerBlobs(store, img.ID, m.LayerInfos(), desc.Digest, configInfo.Digest)
	if err != nil {
		return info, err
	}
	info.ContentSize += blobSize
	if attestation || desc.ArtifactType != "" {
		info.Available = configAvailable && allBlobs
		return info, nil
	}
	if ociManifest, ok := m.(*manifest.OCI1); ok && ociManifest.Config.MediaType != imageSpec.MediaTypeImageConfig {
		info.NonImageConfig = true
		info.Available = configAvailable && allBlobs
		return info, nil
	}
	if !configAvailable {
		return info, nil
	}

	var platform imageSpec.Platform
	var config *imageSpec.Image
	if rawConfig != nil {
		config = new(imageSpec.Image)
		if err := stdjson.Unmarshal(rawConfig, config); err != nil {
			return info, err
		}
		platform = config.Platform
	} else {
		inspect, err := m.Inspect(nil)
		if err != nil {
			return info, err
		}
		platform = imageSpec.Platform{OS: inspect.Os, Architecture: inspect.Architecture, Variant: inspect.Variant}
	}
	info.Platform = &platform
	if desc.Platform != nil {
		info.Platform = desc.Platform
	}
	if err := checkLocalManifestLayers(ctx, src, instance, config); err != nil {
		logrus.Debugf("Manifest %q of image %q is incomplete: %v", desc.Digest, img.ID, err)
		return info, nil
	}

	var unpackedSize int64
	if imageSize != nil {
		unpackedSize = *imageSize
	} else {
		unpackedSize, err = store.ImageSize(img.ID)
		if err != nil {
			return info, err
		}
	}
	// ImageSize includes both unpacked layers and big data items. The
	// manifest and config for this descriptor are already counted as content.
	for _, name := range img.BigDataNames {
		size, known := img.BigDataSizes[name]
		if !known {
			size, err = store.ImageBigDataSize(img.ID, name)
			if err != nil {
				return info, err
			}
		}
		unpackedSize -= size
	}
	info.Available = true
	info.UnpackedSize = unpackedSize
	return info, nil
}

func readManifestByDigest(ctx context.Context, src imageTypes.ImageSource, dgst digest.Digest) ([]byte, *digest.Digest, error) {
	instance := &dgst
	raw, _, err := src.GetManifest(ctx, instance)
	if errors.Is(err, os.ErrNotExist) {
		// Older images may store the manifest only under the default key.
		instance = nil
		raw, _, err = src.GetManifest(ctx, nil)
	}
	if errors.Is(err, os.ErrNotExist) || libimage.ErrorIsImageUnknown(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	matches, err := manifest.MatchesDigest(raw, dgst)
	if err != nil {
		return nil, nil, err
	}
	if !matches {
		// Treat a different manifest as missing so the caller can try another local image.
		return nil, nil, nil
	}
	return raw, instance, nil
}

// Count stored layer blobs separately from unpacked filesystem layers. Normal
// image pulls can discard the original compressed blobs after unpacking.
func storedManifestLayerBlobs(store storage.Store, imageID string, layers []manifest.LayerInfo, manifestDigest, configDigest digest.Digest) (int64, bool, error) {
	seen := map[digest.Digest]bool{manifestDigest: true, configDigest: true}
	var size int64
	allPresent := true
	for _, layer := range layers {
		if layer.EmptyLayer || seen[layer.Digest] {
			continue
		}
		seen[layer.Digest] = true
		blobSize, err := store.ImageBigDataSize(imageID, layer.Digest.String())
		if errors.Is(err, storage.ErrSizeUnknown) {
			allPresent = false
			continue
		}
		if err != nil {
			return 0, false, err
		}
		size += blobSize
	}
	return size, allPresent, nil
}

func checkLocalManifestLayers(ctx context.Context, src imageTypes.ImageSource, instance *digest.Digest, config *imageSpec.Image) error {
	local, err := src.LayerInfosForCopy(ctx, instance)
	if err != nil {
		return err
	}
	// Schema 1 has no config with diff IDs. LayerInfosForCopy already checks
	// that the store contains the number of layers required by the manifest.
	if config != nil && !slices.EqualFunc(local, config.RootFS.DiffIDs, func(layer imageTypes.BlobInfo, diffID digest.Digest) bool {
		return layer.Digest == diffID
	}) {
		return errors.New("stored layers do not match the image config")
	}
	return nil
}
