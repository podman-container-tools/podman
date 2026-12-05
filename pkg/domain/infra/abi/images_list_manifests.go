//go:build !remote && (linux || freebsd)

package abi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	dockerImage "github.com/moby/moby/api/types/image"
	"github.com/opencontainers/go-digest"
	imageSpec "github.com/opencontainers/image-spec/specs-go/v1"
	"go.podman.io/common/libimage"
	"go.podman.io/image/v5/manifest"
	storageTransport "go.podman.io/image/v5/storage"
	imageTypes "go.podman.io/image/v5/types"
	"go.podman.io/podman/v6/pkg/domain/entities"
	"go.podman.io/storage"
)

type CompatImageListOptions struct {
	entities.ImageListOptions
	IncludeDescriptor bool
	IncludeManifests  bool
}

type CompatImageSummary struct {
	*entities.ImageSummary
	Descriptor *imageSpec.Descriptor         `json:",omitempty"`
	Manifests  []dockerImage.ManifestSummary `json:",omitempty"`
}

func (ir *ImageEngine) ListCompat(ctx context.Context, opts CompatImageListOptions) ([]CompatImageSummary, error) {
	var store storage.Store
	var containersByImage map[string][]string
	if opts.IncludeManifests {
		var err error
		store, err = storage.GetStore(ir.Libpod.StorageConfig())
		if err != nil {
			return nil, err
		}
		containers, err := store.Containers()
		if err != nil {
			return nil, err
		}
		containersByImage = make(map[string][]string)
		for _, ctr := range containers {
			containersByImage[ctr.ImageID] = append(containersByImage[ctr.ImageID], ctr.ID)
		}
	}

	summaries := []CompatImageSummary{}
	if err := ir.listImages(ctx, opts.ImageListOptions, containersByImage, func(img *libimage.Image, summary *entities.ImageSummary) error {
		entry := CompatImageSummary{ImageSummary: summary}
		if opts.IncludeDescriptor || opts.IncludeManifests {
			if err := ir.addImageManifestSummaries(ctx, store, img, &entry, containersByImage, opts); err != nil {
				return fmt.Errorf("summarizing manifests of image %q: %w", img.ID(), err)
			}
		}
		summaries = append(summaries, entry)
		return nil
	}); err != nil {
		return nil, err
	}
	return summaries, nil
}

func (ir *ImageEngine) addImageManifestSummaries(ctx context.Context, store storage.Store, img *libimage.Image, summary *CompatImageSummary, containersByImage map[string][]string, opts CompatImageListOptions) error {
	raw, mediaType, err := img.Manifest(ctx)
	if err != nil {
		return err
	}
	dgst, err := manifest.Digest(raw)
	if err != nil {
		return err
	}
	desc := imageSpec.Descriptor{MediaType: mediaType, Digest: dgst, Size: int64(len(raw))}
	if opts.IncludeDescriptor {
		summary.Descriptor = &desc
	}
	if !opts.IncludeManifests {
		return nil
	}

	if !manifest.MIMETypeIsMultiImage(mediaType) {
		entry := newImageManifestSummary(desc)
		if err := populateLocalManifest(store, img.StorageImage(), &entry, raw, containersByImage[img.ID()], &summary.Size); err != nil {
			return err
		}
		summary.Manifests = []dockerImage.ManifestSummary{entry}
		return nil
	}

	var index imageSpec.Index
	if err := json.Unmarshal(raw, &index); err != nil {
		return err
	}
	sys := ir.Libpod.SystemContext()
	for _, child := range index.Manifests {
		entry := newImageManifestSummary(child)
		locals, err := store.ImagesByDigest(child.Digest)
		if err != nil {
			return err
		}
		for _, local := range locals {
			raw, err := readLocalManifest(ctx, store, sys, local.ID, child.Digest)
			if err != nil {
				return err
			}
			if raw == nil {
				continue
			}
			if err := populateLocalManifest(store, local, &entry, raw, containersByImage[local.ID], nil); err != nil {
				if libimage.ErrorIsImageUnknown(err) {
					continue
				}
				return err
			}
			if entry.Available {
				break
			}
		}
		summary.Manifests = append(summary.Manifests, entry)
	}
	return nil
}

func newImageManifestSummary(desc imageSpec.Descriptor) dockerImage.ManifestSummary {
	entry := dockerImage.ManifestSummary{
		ID:         desc.Digest.String(),
		Descriptor: desc,
		Kind:       dockerImage.ManifestKindUnknown,
	}
	if desc.Annotations["vnd.docker.reference.type"] == "attestation-manifest" {
		if target, err := digest.Parse(desc.Annotations["vnd.docker.reference.digest"]); err == nil {
			entry.Kind = dockerImage.ManifestKindAttestation
			entry.AttestationData = &dockerImage.AttestationProperties{For: target}
		}
	} else if desc.Platform != nil && desc.ArtifactType == "" && !manifest.MIMETypeIsMultiImage(desc.MediaType) {
		entry.Kind = dockerImage.ManifestKindImage
		entry.ImageData = &dockerImage.ImageProperties{Platform: *desc.Platform}
	}
	return entry
}

func readLocalManifest(ctx context.Context, store storage.Store, sys *imageTypes.SystemContext, id string, dgst digest.Digest) ([]byte, error) {
	ref, err := storageTransport.Transport.ParseStoreReference(store, "@"+id)
	if err != nil {
		return nil, err
	}
	src, err := ref.NewImageSource(ctx, sys)
	if err != nil {
		if errors.Is(err, storageTransport.ErrNoSuchImage) || libimage.ErrorIsImageUnknown(err) {
			return nil, nil
		}
		return nil, err
	}
	defer src.Close()

	raw, _, err := src.GetManifest(ctx, &dgst)
	if libimage.ErrorIsImageUnknown(err) {
		return nil, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return raw, err
	}
	// Older images may store the manifest under one key rather than by digest.
	raw, _, err = src.GetManifest(ctx, nil)
	if errors.Is(err, os.ErrNotExist) || libimage.ErrorIsImageUnknown(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	matches, err := manifest.MatchesDigest(raw, dgst)
	if !matches {
		return nil, err
	}
	return raw, err
}

func populateLocalManifest(store storage.Store, img *storage.Image, entry *dockerImage.ManifestSummary, raw []byte, containers []string, imageSize *int64) error {
	entry.Size.Content = int64(len(raw))
	entry.Size.Total = entry.Size.Content
	if manifest.MIMETypeIsMultiImage(entry.Descriptor.MediaType) {
		return nil
	}
	m, err := manifest.FromBlob(raw, entry.Descriptor.MediaType)
	if err != nil {
		return err
	}
	var config []byte
	if info := m.ConfigInfo(); info.Digest != "" {
		config, err = store.ImageBigData(img.ID, info.Digest.String())
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		entry.Size.Content += int64(len(config))
		entry.Size.Total = entry.Size.Content
	}
	if entry.Kind == dockerImage.ManifestKindAttestation || entry.Descriptor.ArtifactType != "" {
		return nil
	}
	if ociManifest, ok := m.(*manifest.OCI1); ok && ociManifest.Config.MediaType != imageSpec.MediaTypeImageConfig {
		entry.Kind = dockerImage.ManifestKindUnknown
		entry.ImageData = nil
		return nil
	}

	var platform imageSpec.Platform
	switch {
	case entry.Descriptor.Platform != nil:
		platform = *entry.Descriptor.Platform
	case len(config) > 0:
		if err := json.Unmarshal(config, &platform); err != nil {
			return err
		}
	default:
		info, err := m.Inspect(nil)
		if err != nil {
			return err
		}
		platform = imageSpec.Platform{OS: info.Os, Architecture: info.Architecture, Variant: info.Variant}
	}
	var unpackedSize int64
	if imageSize != nil {
		unpackedSize = *imageSize
	} else {
		unpackedSize, err = store.ImageSize(img.ID)
		if err != nil {
			return err
		}
	}
	// ImageSize includes both unpacked layers and big data items. The
	// manifest and config for this descriptor are already counted as content.
	for _, name := range img.BigDataNames {
		size, known := img.BigDataSizes[name]
		if !known {
			size, err = store.ImageBigDataSize(img.ID, name)
			if err != nil {
				return err
			}
		}
		unpackedSize -= size
	}
	entry.Kind = dockerImage.ManifestKindImage
	entry.Available = true
	entry.ImageData = &dockerImage.ImageProperties{Platform: platform, Containers: containers}
	entry.ImageData.Size.Unpacked = unpackedSize
	entry.Size.Total += unpackedSize
	return nil
}
