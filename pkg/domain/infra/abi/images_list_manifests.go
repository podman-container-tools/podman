//go:build !remote && (linux || freebsd)

package abi

import (
	"context"
	"encoding/json"
	"fmt"

	dockerImage "github.com/moby/moby/api/types/image"
	"github.com/opencontainers/go-digest"
	imageSpec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/sirupsen/logrus"
	"go.podman.io/common/libimage"
	"go.podman.io/image/v5/manifest"
	"go.podman.io/podman/v6/libpod"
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
	var containersByImage map[string][]string
	if opts.IncludeManifests {
		var err error
		containersByImage, err = ir.Libpod.ContainerIDsByImage()
		if err != nil {
			return nil, err
		}
	}

	summaries := []CompatImageSummary{}
	if err := ir.listImages(ctx, opts.ImageListOptions, containersByImage, func(img *libimage.Image, summary *entities.ImageSummary) error {
		entry := CompatImageSummary{ImageSummary: summary}
		if opts.IncludeDescriptor || opts.IncludeManifests {
			if err := ir.addImageManifestSummaries(ctx, img, &entry, containersByImage, opts); err != nil {
				if opts.IncludeManifests {
					return fmt.Errorf("summarizing manifests of image %q: %w", img.ID(), err)
				}
				logrus.Debugf("Skipping descriptor for image %q: %v", img.ID(), err)
			}
		}
		summaries = append(summaries, entry)
		return nil
	}); err != nil {
		return nil, err
	}
	return summaries, nil
}

func (ir *ImageEngine) addImageManifestSummaries(ctx context.Context, img *libimage.Image, summary *CompatImageSummary, containersByImage map[string][]string, opts CompatImageListOptions) error {
	raw, mediaType, err := img.Manifest(ctx)
	if err != nil {
		return err
	}
	dgst := img.StorageImage().BigDataDigests[storage.ImageDigestBigDataKey]
	if dgst == "" {
		dgst, err = manifest.Digest(raw)
		if err != nil {
			return err
		}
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
		info, err := ir.Libpod.ReadLocalImageManifest(ctx, img, desc, raw, summary.Size)
		if err != nil {
			return err
		}
		setLocalManifestInfo(&entry, info, containersByImage)
		summary.Manifests = []dockerImage.ManifestSummary{entry}
		return nil
	}

	var index imageSpec.Index
	if err := json.Unmarshal(raw, &index); err != nil {
		return err
	}
	for _, child := range index.Manifests {
		entry := newImageManifestSummary(child)
		info, err := ir.Libpod.LookupLocalImageManifest(ctx, child, entry.Kind == dockerImage.ManifestKindAttestation)
		if err != nil {
			return err
		}
		setLocalManifestInfo(&entry, info, containersByImage)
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

func setLocalManifestInfo(entry *dockerImage.ManifestSummary, info libpod.LocalImageManifest, containersByImage map[string][]string) {
	entry.Available = info.Available
	entry.Size.Content = info.ContentSize
	entry.Size.Total = info.ContentSize + info.UnpackedSize
	if info.NonImageConfig {
		entry.Kind = dockerImage.ManifestKindUnknown
		entry.ImageData = nil
	} else if info.Platform != nil {
		entry.Kind = dockerImage.ManifestKindImage
		entry.ImageData = &dockerImage.ImageProperties{Platform: *info.Platform}
	}
	if entry.ImageData != nil && info.ImageID != "" {
		entry.ImageData.Containers = containersByImage[info.ImageID]
		entry.ImageData.Size.Unpacked = info.UnpackedSize
	}
}
