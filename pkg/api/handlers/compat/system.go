//go:build !remote && (linux || freebsd)

package compat

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/moby/moby/api/types/build"
	dockerContainer "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	dockerSystem "github.com/moby/moby/api/types/system"
	"github.com/moby/moby/api/types/volume"
	"go.podman.io/podman/v6/libpod"
	"go.podman.io/podman/v6/pkg/api/handlers"
	"go.podman.io/podman/v6/pkg/api/handlers/utils"
	"go.podman.io/podman/v6/pkg/api/handlers/utils/apiutil"
	api "go.podman.io/podman/v6/pkg/api/types"
	"go.podman.io/podman/v6/pkg/domain/entities"
	"go.podman.io/podman/v6/pkg/domain/infra/abi"
)

type diskUsageCompat struct {
	*handlers.LegacyDiskUsage
	handlers.DiskUsage
}

func GetDiskUsage(w http.ResponseWriter, r *http.Request) {
	query := struct {
		Verbose bool `schema:"verbose"`
	}{}
	if err := utils.GetDecoder(r).Decode(&query, r.URL.Query()); err != nil {
		utils.Error(w, http.StatusBadRequest, fmt.Errorf("failed to parse parameters for %s: %w", r.URL.String(), err))
		return
	}

	_, needLegacyErr := apiutil.SupportedVersion(r, "<1.53.0")
	options := entities.SystemDfOptions{Verbose: query.Verbose || needLegacyErr == nil}
	runtime := r.Context().Value(api.RuntimeKey).(*libpod.Runtime)
	ic := abi.ContainerEngine{Libpod: runtime}
	df, err := ic.SystemDf(r.Context(), options)
	if err != nil {
		utils.InternalServerError(w, err)
		return
	}

	utils.WriteResponse(w, http.StatusOK, formatDiskUsageResponse(r, df, query.Verbose))
}

func formatDiskUsageResponse(r *http.Request, df *entities.SystemDfReport, verbose bool) any {
	ctnrs := make([]dockerContainer.Summary, len(df.Containers))
	for i, o := range df.Containers {
		t := dockerContainer.Summary{
			ID:         o.ContainerID,
			Names:      []string{o.Names},
			Image:      o.Image,
			ImageID:    o.Image,
			Command:    strings.Join(o.Command, " "),
			Created:    o.Created.Unix(),
			Ports:      nil,
			SizeRw:     o.RWSize,
			SizeRootFs: o.Size,
			Labels:     map[string]string{},
			State:      dockerContainer.ContainerState(o.Status),
			Status:     o.Status,
			HostConfig: struct {
				NetworkMode string            `json:",omitempty"`
				Annotations map[string]string `json:",omitempty"`
			}{},
			NetworkSettings: nil,
			Mounts:          nil,
		}
		ctnrs[i] = t
	}

	vols := make([]volume.Volume, len(df.Volumes))
	for i, o := range df.Volumes {
		t := volume.Volume{
			CreatedAt:  "",
			Driver:     "",
			Labels:     map[string]string{},
			Mountpoint: "",
			Name:       o.VolumeName,
			Options:    nil,
			Scope:      "local",
			Status:     nil,
			UsageData: &volume.UsageData{
				RefCount: int64(o.Links),
				Size:     o.Size,
			},
		}
		vols[i] = t
	}

	imgs_base := make([]image.Summary, len(df.Images))
	for i, o := range df.Images {
		imgs_base[i] = image.Summary{
			Containers:  int64(o.Containers),
			Created:     o.Created.Unix(),
			ID:          o.ImageID,
			Labels:      map[string]string{},
			ParentID:    "",
			RepoDigests: nil,
			RepoTags:    []string{o.Tag},
			SharedSize:  o.SharedSize,
			Size:        o.Size,
		}
	}

	buildLegacy := func(needVirtual bool) handlers.LegacyDiskUsage { //nolint:staticcheck // LegacyDiskUsage is deprecated but kept for Docker API compat <= v1.52
		legacy := make([]handlers.LegacyImageSummary, len(imgs_base))
		for i := range imgs_base {
			legacy[i] = handlers.LegacyImageSummary{Summary: imgs_base[i]}
			if needVirtual {
				legacy[i].VirtualSize = df.Images[i].Size - df.Images[i].UniqueSize
			}
		}
		return handlers.LegacyDiskUsage{ //nolint:staticcheck // LegacyDiskUsage is deprecated but kept for Docker API compat <= v1.52
			LayersSize: df.ImagesSize,         //nolint:staticcheck // we still have to support older API versions which set this
			Images:     legacy,                //nolint:staticcheck // we still have to support older API versions which set this
			Containers: ctnrs,                 //nolint:staticcheck // we still have to support older API versions which set this
			Volumes:    vols,                  //nolint:staticcheck // we still have to support older API versions which set this
			BuildCache: []build.CacheRecord{}, //nolint:staticcheck // we still have to support older API versions which set this
		}
	}

	// Legacy response.
	if _, err := apiutil.SupportedVersion(r, "<1.52.0"); err == nil {
		_, virtualErr := apiutil.SupportedVersion(r, "<1.44.0")
		return buildLegacy(virtualErr == nil)
	}

	imgUsage := &image.DiskUsage{TotalSize: df.ImagesSize}
	seenImages := make(map[string]struct{}, len(df.Images))
	for _, o := range df.Images {
		if _, seen := seenImages[o.ImageID]; seen {
			continue
		}
		seenImages[o.ImageID] = struct{}{}
		imgUsage.TotalCount++
		switch {
		case o.Containers > 0:
			imgUsage.ActiveCount++
		case o.Containers == 0 && o.Size >= 0 && o.SharedSize >= 0:
			imgUsage.Reclaimable += o.Size - o.SharedSize
		}
	}

	ctrUsage := &dockerContainer.DiskUsage{TotalCount: int64(len(df.Containers))}
	for _, o := range df.Containers {
		ctrUsage.TotalSize += o.RWSize
		switch dockerContainer.ContainerState(o.Status) {
		case dockerContainer.StateRunning, dockerContainer.StatePaused, dockerContainer.StateRestarting:
			ctrUsage.ActiveCount++
		default:
			ctrUsage.Reclaimable += o.RWSize
		}
	}

	volUsage := &volume.DiskUsage{TotalCount: int64(len(df.Volumes))}
	for _, o := range df.Volumes {
		if o.Size >= 0 {
			volUsage.TotalSize += o.Size
		}
		if o.Links > 0 {
			volUsage.ActiveCount++
		} else if o.Size >= 0 {
			volUsage.Reclaimable += o.Size
		}
	}

	if verbose {
		imgUsage.Items = imgs_base
		ctrUsage.Items = ctnrs
		volUsage.Items = vols
	}

	usage := handlers.DiskUsage{DiskUsage: dockerSystem.DiskUsage{
		ImageUsage:      imgUsage,
		ContainerUsage:  ctrUsage,
		VolumeUsage:     volUsage,
		BuildCacheUsage: &build.DiskUsage{},
	}}

	// API v1.52 returns both legacy and structured usage fields unless verbose=1 is set.
	if _, err := apiutil.SupportedVersion(r, "<1.53.0"); err == nil && !verbose {
		legacy := buildLegacy(false)
		return diskUsageCompat{LegacyDiskUsage: &legacy, DiskUsage: usage}
	}
	return usage
}
