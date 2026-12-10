//go:build !remote && (linux || freebsd)

package compat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/podman/v6/pkg/domain/entities"
)

func TestFormatDiskUsageResponse(t *testing.T) {
	now := time.Unix(1700000000, 0)
	df := &entities.SystemDfReport{
		ImagesSize: 1500,
		Images: []*entities.SystemDfImageReport{
			{ImageID: "a", Tag: "v1", Created: now, Size: 1000, SharedSize: 400, UniqueSize: 600, Containers: 1},
			{ImageID: "b", Tag: "latest", Created: now, Size: 900, SharedSize: 400, UniqueSize: 500, Containers: 0},
			{ImageID: "b", Tag: "alias", Created: now, Size: 900, SharedSize: 400, UniqueSize: 500, Containers: 0},
		},
		Containers: []*entities.SystemDfContainerReport{
			{ContainerID: "c1", Names: "run", Image: "a", Created: now, RWSize: 100, Size: 1100, Status: "running"},
			{ContainerID: "c2", Names: "stop", Image: "a", Created: now, RWSize: 200, Size: 1200, Status: "exited"},
		},
		Volumes: []*entities.SystemDfVolumeReport{
			{VolumeName: "v1", Links: 2, Size: 300},
			{VolumeName: "v2", Links: 0, Size: 400, ReclaimableSize: 400},
		},
	}

	tests := []struct {
		name, ver                        string
		verbose, legacy, usage, hasItems bool
	}{
		{"v1.51 legacy only", "1.51", false, true, false, false},
		{"v1.52 default has legacy and usage", "1.52", false, true, true, false},
		{"v1.52 verbose omits legacy", "1.52", true, false, true, true},
		{"v1.53 default omits legacy and items", "1.53", false, false, true, false},
		{"v1.53 verbose includes items", "1.53", true, false, true, true},
		{"unversioned default", "", false, false, true, false},
		{"unversioned verbose", "", true, false, true, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/system/df", nil)
			if tc.ver != "" {
				r = mux.SetURLVars(r, map[string]string{"version": tc.ver})
			}
			raw, err := json.Marshal(formatDiskUsageResponse(r, df, tc.verbose))
			require.NoError(t, err)
			var got map[string]any
			require.NoError(t, json.Unmarshal(raw, &got))

			_, hasLegacy := got["LayersSize"]
			_, hasUsage := got["ImageUsage"]
			assert.Equal(t, tc.legacy, hasLegacy)
			assert.Equal(t, tc.usage, hasUsage)
			if !tc.usage {
				return
			}
			img := got["ImageUsage"].(map[string]any)
			assert.Equal(t, map[string]any{"TotalSize": float64(1500), "TotalCount": float64(2), "ActiveCount": float64(1), "Reclaimable": float64(500)}, map[string]any{"TotalSize": img["TotalSize"], "TotalCount": img["TotalCount"], "ActiveCount": img["ActiveCount"], "Reclaimable": img["Reclaimable"]})
			_, gotItems := img["Items"]
			assert.Equal(t, tc.hasItems, gotItems)

			ctr := got["ContainerUsage"].(map[string]any)
			assert.Equal(t, float64(300), ctr["TotalSize"])
			assert.Equal(t, float64(1), ctr["ActiveCount"])
			assert.Equal(t, float64(200), ctr["Reclaimable"])

			vol := got["VolumeUsage"].(map[string]any)
			assert.Equal(t, float64(700), vol["TotalSize"])
			assert.Equal(t, float64(1), vol["ActiveCount"])
			assert.Equal(t, float64(400), vol["Reclaimable"])
		})
	}
}
