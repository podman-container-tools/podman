//go:build !remote && linux

package generate

import (
	"testing"

	"github.com/opencontainers/runtime-tools/generate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/common/pkg/config"
	"go.podman.io/podman/v6/pkg/specgen"
)

func TestSecurityConfigureGeneratorCapsLabel(t *testing.T) {
	tests := []struct {
		name    string
		label   string
		capAdd  []string
		capDrop []string
		want    []string
	}{
		{"label only", "chown,kill", nil, nil, []string{"CAP_CHOWN", "CAP_KILL"}},
		{"cap-add extends the label", "chown,kill", []string{"NET_ADMIN"}, nil, []string{"CAP_CHOWN", "CAP_KILL", "CAP_NET_ADMIN"}},
		{"empty label, no cap-add", "", nil, nil, []string{}},
		{"empty label with cap-add", "", []string{"NET_ADMIN"}, nil, []string{"CAP_NET_ADMIN"}},
		{"cap-add already in the label", "chown,kill", []string{"kill"}, nil, []string{"CAP_CHOWN", "CAP_KILL"}},
		{"cap-drop removes a label capability", "chown,kill", nil, []string{"kill"}, []string{"CAP_CHOWN"}},
		{"cap-drop all removes every label capability", "chown,kill", nil, []string{"all"}, []string{}},
		{"cap-add and cap-drop together", "chown,kill", []string{"NET_ADMIN"}, []string{"chown"}, []string{"CAP_KILL", "CAP_NET_ADMIN"}},
		{"cap-drop of a capability outside the label", "chown,kill", nil, []string{"setuid"}, []string{"CAP_CHOWN", "CAP_KILL"}},
		{"label capability outside the default set, added with cap-add", "sys_admin", []string{"SYS_ADMIN"}, nil, []string{"CAP_SYS_ADMIN"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rtc, err := config.Default()
			require.NoError(t, err)
			g, err := generate.New("linux")
			require.NoError(t, err)

			s := specgen.NewSpecGenerator("alpine", false)
			s.Labels = map[string]string{"io.containers.capabilities": tt.label}
			s.CapAdd = tt.capAdd
			s.CapDrop = tt.capDrop
			s.SeccompProfilePath = "unconfined"

			require.NoError(t, securityConfigureGenerator(s, &g, nil, rtc))
			assert.ElementsMatch(t, tt.want, g.Config.Process.Capabilities.Bounding)
			assert.ElementsMatch(t, tt.want, g.Config.Process.Capabilities.Effective)
		})
	}
}

func TestSecurityConfigureGeneratorCapsLabelFallback(t *testing.T) {
	bounding := func(label map[string]string) []string {
		rtc, err := config.Default()
		require.NoError(t, err)
		g, err := generate.New("linux")
		require.NoError(t, err)

		s := specgen.NewSpecGenerator("alpine", false)
		s.Labels = label
		s.SeccompProfilePath = "unconfined"

		require.NoError(t, securityConfigureGenerator(s, &g, nil, rtc))
		return g.Config.Process.Capabilities.Bounding
	}

	defaults := bounding(nil)
	require.NotEmpty(t, defaults)

	// A label capability that is neither a default nor added with --cap-add is
	// refused, and the container keeps the default set.
	got := bounding(map[string]string{"io.containers.capabilities": "sys_admin"})
	assert.NotContains(t, got, "CAP_SYS_ADMIN")
	assert.ElementsMatch(t, defaults, got)
}
