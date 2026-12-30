//go:build !remote && (linux || freebsd)

package libpod

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/sirupsen/logrus"
	buildahDefine "go.podman.io/buildah/define"
	"go.podman.io/buildah/imagebuildah"
	"go.podman.io/common/libimage"
	"go.podman.io/image/v5/docker/reference"
	"go.podman.io/image/v5/manifest"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/libpod/events"
	"go.podman.io/storage"
)

// Runtime API

// RemoveContainersForImageCallback returns a callback that can be used in
// `libimage`.  When forcefully removing images, containers using the image
// should be removed as well unless the request comes from the Docker compat API.
// The callback allows for more graceful removal as we can use the libpod-internal
// removal logic.
func (r *Runtime) RemoveContainersForImageCallback(ctx context.Context, force bool) libimage.RemoveContainerFunc {
	return func(imageID string) error {
		if !r.valid {
			return define.ErrRuntimeStopped
		}
		ctrs, err := r.state.AllContainers(false)
		if err != nil {
			return err
		}
		for _, ctr := range ctrs {
			if ctr.config.RootfsImageID != imageID {
				continue
			}
			var timeout *uint
			if ctr.config.IsInfra {
				pod, err := r.state.Pod(ctr.config.Pod)
				if err != nil {
					return fmt.Errorf("container %s is in pod %s, but pod cannot be retrieved: %w", ctr.ID(), ctr.config.Pod, err)
				}
				if _, err := r.removePod(ctx, pod, true, force, timeout); err != nil {
					return fmt.Errorf("removing image %s: container %s using image could not be removed: %w", imageID, ctr.ID(), err)
				}
			} else {
				opts := ctrRmOpts{
					Force:   force,
					Timeout: timeout,
				}
				if _, _, err := r.removeContainer(ctx, ctr, opts); err != nil {
					return fmt.Errorf("removing image %s: container %s using image could not be removed: %w", imageID, ctr.ID(), err)
				}
			}
		}

		// Need to handle volumes with the image driver
		vols, err := r.state.AllVolumes()
		if err != nil {
			return err
		}
		for _, vol := range vols {
			if vol.config.Driver != define.VolumeDriverImage || vol.config.StorageImageID != imageID {
				continue
			}
			// Do a force removal of the volume, and all containers
			// using it.
			if err := r.RemoveVolume(ctx, vol, true, nil); err != nil {
				return fmt.Errorf("removing image %s: volume %s backed by image could not be removed: %w", imageID, vol.Name(), err)
			}
		}

		// Note that `libimage` will take care of removing any leftover
		// containers from the storage.
		return nil
	}
}

// IsExternalContainerCallback returns a callback that be used in `libimage` to
// figure out whether a given container is an external one.  A container is
// considered external if it is not present in libpod's database.
func (r *Runtime) IsExternalContainerCallback(_ context.Context) libimage.IsExternalContainerFunc {
	// NOTE: pruning external containers is subject to race conditions
	// (e.g., when a container gets removed). To address this and similar
	// races, pruning had to happen inside c/storage.  Containers has to be
	// labeled with "podman/libpod" along with callbacks similar to
	// libimage.
	return func(idOrName string) (bool, error) {
		_, err := r.LookupContainer(idOrName)
		if err == nil {
			return false, nil
		}
		if errors.Is(err, define.ErrNoSuchCtr) {
			return true, nil
		}
		isVol, err := r.state.ContainerIDIsVolume(idOrName)
		if err == nil && !isVol {
			return true, nil
		}
		return false, nil
	}
}

// newImageBuildCompleteEvent creates a new event based on completion of a built image
func (r *Runtime) newImageBuildCompleteEvent(idOrName string) {
	e := events.NewEvent(events.Build)
	e.Type = events.Image
	e.Name = idOrName
	if err := r.eventer.Write(e); err != nil {
		logrus.Errorf("Unable to write build event: %q", err)
	}
}

// Build adds the runtime to the imagebuildah call
func (r *Runtime) Build(ctx context.Context, options buildahDefine.BuildOptions, dockerfiles ...string) (string, reference.Canonical, error) {
	if options.Runtime == "" {
		options.Runtime = r.GetOCIRuntimePath()
	}
	options.NoPivotRoot = r.config.Engine.NoPivotRoot

	// share the network interface between podman and buildah
	options.NetworkInterface = r.network
	id, ref, err := imagebuildah.BuildDockerfiles(ctx, r.store, options, dockerfiles...)
	// Write event for build completion
	r.newImageBuildCompleteEvent(id)
	return id, ref, err
}

// ImageManifestDescriptor resolves the OCI descriptor (including platform,
// variant, and manifest or parent-index annotations) for a concrete
// platform-specific image in local storage.
func (r *Runtime) ImageManifestDescriptor(ctx context.Context, imageID string) *ocispec.Descriptor {
	if r == nil || r.libimageRuntime == nil || imageID == "" {
		return nil
	}
	img, _, err := r.libimageRuntime.LookupImage(imageID, nil)
	if err != nil {
		logrus.Debugf("Failed to look up image %s for manifest descriptor: %v", imageID, err)
		return nil
	}
	rawManifest, mediaType, err := img.Manifest(ctx)
	if err != nil {
		logrus.Debugf("Failed to read manifest for image %s: %v", imageID, err)
		return nil
	}
	if len(rawManifest) == 0 || mediaType == "" || manifest.MIMETypeIsMultiImage(mediaType) {
		return nil
	}
	osName, arch, variant := readImageManifestPlatform(r.store, img.ID(), rawManifest, mediaType)
	desc, err := buildImageManifestDescriptor(rawManifest, mediaType, osName, arch, variant, nil)
	if err != nil || desc == nil {
		if err != nil {
			logrus.Debugf("Failed to build manifest descriptor for image %s: %v", imageID, err)
		}
		return nil
	}
	if idxAnn := parentIndexAnnotations(r.store, img.StorageImage(), desc.Digest); len(idxAnn) > 0 {
		if desc.Annotations == nil {
			desc.Annotations = maps.Clone(idxAnn)
		} else {
			maps.Copy(desc.Annotations, idxAnn)
		}
	}
	return desc
}

func readImageManifestPlatform(store storage.Store, imageID string, rawManifest []byte, mediaType string) (string, string, string) {
	parsed, err := manifest.FromBlob(rawManifest, mediaType)
	if err != nil {
		return "", "", ""
	}
	if cfgDigest := parsed.ConfigInfo().Digest; cfgDigest != "" {
		if store == nil {
			return "", "", ""
		}
		if rawCfg, err := store.ImageBigData(imageID, cfgDigest.String()); err == nil {
			var cfg ocispec.Image
			if json.Unmarshal(rawCfg, &cfg) == nil {
				return cfg.OS, cfg.Architecture, cfg.Variant
			}
		}
		return "", "", ""
	}
	// Schema 1 manifests have no separate config blob, so Inspect(nil) is safe.
	if info, err := parsed.Inspect(nil); err == nil && info != nil {
		return info.Os, info.Architecture, info.Variant
	}
	return "", "", ""
}

func parentIndexAnnotations(store storage.Store, storageImg *storage.Image, manifestDigest digest.Digest) map[string]string {
	if store == nil || storageImg == nil {
		return nil
	}
	prefix := storage.ImageDigestManifestBigDataNamePrefix + "-"
	selfKey := prefix + manifestDigest.String()
	for _, key := range storageImg.BigDataNames {
		if !strings.HasPrefix(key, prefix) || key == selfKey {
			continue
		}
		rawIndex, err := store.ImageBigData(storageImg.ID, key)
		if err != nil || !manifest.MIMETypeIsMultiImage(manifest.GuessMIMEType(rawIndex)) {
			continue
		}
		var index ocispec.Index
		if json.Unmarshal(rawIndex, &index) != nil {
			continue
		}
		for _, child := range index.Manifests {
			if child.Digest == manifestDigest && len(child.Annotations) > 0 {
				return child.Annotations
			}
		}
	}
	return nil
}

// buildImageManifestDescriptor constructs an OCI descriptor from a single-platform
// image manifest blob, platform fields, and optional annotations.
func buildImageManifestDescriptor(rawManifest []byte, mediaType, osName, arch, variant string, annotations map[string]string) (*ocispec.Descriptor, error) {
	// Only populate when a concrete platform-specific manifest is known, not a multi-image index.
	if len(rawManifest) == 0 || mediaType == "" || manifest.MIMETypeIsMultiImage(mediaType) {
		return nil, nil
	}
	dgst, err := manifest.Digest(rawManifest)
	if err != nil {
		return nil, err
	}
	var platform *ocispec.Platform
	if osName != "" || arch != "" {
		platform = &ocispec.Platform{OS: osName, Architecture: arch, Variant: variant}
	}
	if len(annotations) == 0 && mediaType == ocispec.MediaTypeImageManifest {
		var ociManifest ocispec.Manifest
		if err := json.Unmarshal(rawManifest, &ociManifest); err == nil {
			annotations = ociManifest.Annotations
		}
	}
	var descAnnotations map[string]string
	if len(annotations) > 0 {
		descAnnotations = maps.Clone(annotations)
	}
	return &ocispec.Descriptor{
		MediaType:   mediaType,
		Digest:      dgst,
		Size:        int64(len(rawManifest)),
		Platform:    platform,
		Annotations: descAnnotations,
	}, nil
}
