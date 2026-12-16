//go:build !remote && linux

package libpod

import (
	"testing"

	"github.com/opencontainers/runtime-spec/specs-go"
	"github.com/stretchr/testify/assert"
)

func TestDeviceCgroupRulesFromSpec(t *testing.T) {
	deviceNode := specs.LinuxDevice{Type: "c", Major: 1, Minor: 3}

	tests := []struct {
		name     string
		spec     *specs.Spec
		expected []string
	}{
		{
			name:     "nil spec",
			spec:     nil,
			expected: nil,
		},
		{
			name:     "no resources",
			spec:     &specs.Spec{Linux: &specs.Linux{}},
			expected: nil,
		},
		{
			name: "explicit wildcard rule preserved",
			spec: &specs.Spec{Linux: &specs.Linux{Resources: &specs.LinuxResources{
				Devices: []specs.LinuxDeviceCgroup{
					{Allow: false, Type: "", Access: "rwm"}, // default deny wildcard
					{Allow: true, Type: "c", Access: "rwm"},
				},
			}}},
			expected: []string{"c *:* rwm"},
		},
		{
			name: "explicit concrete rule preserved",
			spec: &specs.Spec{Linux: &specs.Linux{Resources: &specs.LinuxResources{
				Devices: []specs.LinuxDeviceCgroup{
					{Allow: true, Type: "c", Major: new(int64(42)), Minor: new(int64(7)), Access: "rw"},
				},
			}}},
			expected: []string{"c 42:7 rw"},
		},
		{
			name: "device node permission excluded",
			spec: &specs.Spec{
				Linux: &specs.Linux{
					Devices: []specs.LinuxDevice{deviceNode},
					Resources: &specs.LinuxResources{
						Devices: []specs.LinuxDeviceCgroup{
							{Allow: false, Type: "", Access: "rwm"},
							{Allow: true, Type: "c", Major: new(int64(1)), Minor: new(int64(3)), Access: "rwm"},
							{Allow: true, Type: "c", Access: "rwm"},
						},
					},
				},
			},
			expected: []string{"c *:* rwm"},
		},
		{
			name: "explicit rule overlapping device node with different access preserved",
			spec: &specs.Spec{
				Linux: &specs.Linux{
					Devices: []specs.LinuxDevice{deviceNode},
					Resources: &specs.LinuxResources{
						Devices: []specs.LinuxDeviceCgroup{
							{Allow: true, Type: "c", Major: new(int64(1)), Minor: new(int64(3)), Access: "rwm"}, // auto --device
							{Allow: true, Type: "c", Major: new(int64(1)), Minor: new(int64(3)), Access: "r"},   // explicit
						},
					},
				},
			},
			expected: []string{"c 1:3 r"},
		},
		{
			name: "explicit rule identical to device node permission preserved",
			spec: &specs.Spec{
				Linux: &specs.Linux{
					Devices: []specs.LinuxDevice{deviceNode},
					Resources: &specs.LinuxResources{
						Devices: []specs.LinuxDeviceCgroup{
							{Allow: true, Type: "c", Major: new(int64(1)), Minor: new(int64(3)), Access: "rwm"}, // auto --device
							{Allow: true, Type: "c", Major: new(int64(1)), Minor: new(int64(3)), Access: "rwm"}, // explicit duplicate
						},
					},
				},
			},
			expected: []string{"c 1:3 rwm"},
		},
		{
			name: "duplicate device nodes consume duplicate auto rules",
			spec: &specs.Spec{
				Linux: &specs.Linux{
					Devices: []specs.LinuxDevice{deviceNode, deviceNode},
					Resources: &specs.LinuxResources{
						Devices: []specs.LinuxDeviceCgroup{
							{Allow: true, Type: "c", Major: new(int64(1)), Minor: new(int64(3)), Access: "rwm"},
							{Allow: true, Type: "c", Major: new(int64(1)), Minor: new(int64(3)), Access: "rwm"},
						},
					},
				},
			},
			expected: nil,
		},
		{
			name: "multiple explicit rules preserved in order",
			spec: &specs.Spec{Linux: &specs.Linux{Resources: &specs.LinuxResources{
				Devices: []specs.LinuxDeviceCgroup{
					{Allow: true, Type: "c", Major: new(int64(42)), Minor: nil, Access: "rwm"},
					{Allow: true, Type: "b", Major: nil, Minor: new(int64(8)), Access: "rw"},
				},
			}}},
			expected: []string{"c 42:* rwm", "b *:8 rw"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rules := deviceCgroupRulesFromSpec(tt.spec)
			var got []string
			for _, r := range rules {
				got = append(got, formatDeviceCgroupRule(r))
			}
			assert.Equal(t, tt.expected, got)
		})
	}
}
