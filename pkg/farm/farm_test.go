package farm

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/podman/v6/pkg/domain/entities"
)

// fakeBuilder is a farm node that only implements FarmNodeInspect, which is
// the only method Schedule uses.
type fakeBuilder struct {
	entities.ImageEngine
	native   []string
	emulated []string
}

func (f *fakeBuilder) FarmNodeInspect(context.Context) (*entities.FarmInspectReport, error) {
	return &entities.FarmInspectReport{
		NativePlatforms:   f.native,
		EmulatedPlatforms: f.emulated,
	}, nil
}

func TestSchedule(t *testing.T) {
	tests := []struct {
		name      string
		builders  map[string]entities.ImageEngine
		platforms []string
		expected  map[string]string
		expectErr string
	}{
		{
			name: "arm64 matches a builder reporting arm64/v8",
			builders: map[string]entities.ImageEngine{
				"node1": &fakeBuilder{native: []string{"linux/arm64/v8"}},
			},
			platforms: []string{"linux/arm64"},
			expected:  map[string]string{"linux/arm64": "node1"},
		},
		{
			name: "aarch64 matches a builder reporting arm64/v8",
			builders: map[string]entities.ImageEngine{
				"node1": &fakeBuilder{native: []string{"linux/arm64/v8"}},
			},
			platforms: []string{"linux/aarch64"},
			expected:  map[string]string{"linux/aarch64": "node1"},
		},
		{
			name: "equivalent platforms are scheduled once",
			builders: map[string]entities.ImageEngine{
				"node1": &fakeBuilder{native: []string{"linux/arm64/v8"}},
			},
			platforms: []string{"linux/arm64", "linux/aarch64"},
			expected:  map[string]string{"linux/arm64": "node1"},
		},
		{
			name: "no builder for the requested platform",
			builders: map[string]entities.ImageEngine{
				"node1": &fakeBuilder{native: []string{"linux/amd64"}},
			},
			platforms: []string{"linux/arm64"},
			expectErr: `no builder capable of building for platform "linux/arm64" available`,
		},
		{
			name: "local builder is preferred without scheduling the platform twice",
			builders: map[string]entities.ImageEngine{
				"node1":                            &fakeBuilder{native: []string{"linux/arm64/v8"}},
				entities.LocalFarmImageBuilderName: &fakeBuilder{native: []string{"linux/arm64/v8"}},
			},
			platforms: []string{"linux/arm64"},
			expected:  map[string]string{"linux/arm64": entities.LocalFarmImageBuilderName},
		},
		{
			name: "arm matches a builder emulating arm/v7",
			builders: map[string]entities.ImageEngine{
				"node1": &fakeBuilder{native: []string{"linux/amd64"}, emulated: []string{"linux/arm/v7"}},
			},
			platforms: []string{"linux/arm"},
			expected:  map[string]string{"linux/arm": "node1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &Farm{builders: tt.builders}
			schedule, err := f.Schedule(t.Context(), tt.platforms)
			if tt.expectErr != "" {
				assert.EqualError(t, err, tt.expectErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expected, schedule.platformBuilders)
		})
	}
}
