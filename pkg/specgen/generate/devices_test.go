//go:build !remote && (linux || freebsd)

package generate

import (
	"testing"

	spec "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/stretchr/testify/require"
)

func TestSplitCDIDevices(t *testing.T) {
	testCases := []struct {
		description   string
		devices       []spec.LinuxDevice
		expectedCDI   []string
		expectedOther []spec.LinuxDevice
	}{
		{
			description:   "no devices",
			expectedOther: []spec.LinuxDevice{},
		},
		{
			description:   "only non-CDI devices",
			devices:       []spec.LinuxDevice{{Path: "/dev/foo"}, {Path: "/dev/bar:/dev/baz:rwm"}},
			expectedOther: []spec.LinuxDevice{{Path: "/dev/foo"}, {Path: "/dev/bar:/dev/baz:rwm"}},
		},
		{
			description:   "only CDI devices",
			devices:       []spec.LinuxDevice{{Path: "example.com/class=a"}, {Path: "example.com/class=b"}},
			expectedCDI:   []string{"example.com/class=a", "example.com/class=b"},
			expectedOther: []spec.LinuxDevice{},
		},
		{
			description:   "mixed devices preserve order",
			devices:       []spec.LinuxDevice{{Path: "/dev/foo"}, {Path: "example.com/class=b"}, {Path: "/dev/bar"}, {Path: "example.com/class=a"}},
			expectedCDI:   []string{"example.com/class=b", "example.com/class=a"},
			expectedOther: []spec.LinuxDevice{{Path: "/dev/foo"}, {Path: "/dev/bar"}},
		},
		{
			description:   "duplicate CDI devices are removed",
			devices:       []spec.LinuxDevice{{Path: "example.com/class=a"}, {Path: "example.com/class=b"}, {Path: "example.com/class=a"}},
			expectedCDI:   []string{"example.com/class=a", "example.com/class=b"},
			expectedOther: []spec.LinuxDevice{},
		},
		{
			description:   "duplicate non-CDI devices are kept",
			devices:       []spec.LinuxDevice{{Path: "/dev/foo"}, {Path: "/dev/foo"}},
			expectedOther: []spec.LinuxDevice{{Path: "/dev/foo"}, {Path: "/dev/foo"}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			cdiDevices, otherDevices := splitCDIDevices(tc.devices)
			require.Equal(t, tc.expectedCDI, cdiDevices)
			require.Equal(t, tc.expectedOther, otherDevices)
		})
	}
}
