//go:build !remote && (linux || freebsd)

package libpod

import (
	"reflect"
	"testing"

	"go.podman.io/image/v5/manifest"
	"go.podman.io/podman/v6/libpod/define"
)

func TestHealthConfigToProbeCommand(t *testing.T) {
	tests := []struct {
		name string
		test []string
		want []string
	}{
		{
			name: "shell command split by kube play",
			test: []string{define.HealthConfigTestCmdShell, "curl", "-f", "http://localhost:8080/health", "||", "exit", "1"},
			want: []string{"/bin/sh", "-c", "curl -f http://localhost:8080/health || exit 1"},
		},
		{
			name: "shell command in one element",
			test: []string{define.HealthConfigTestCmdShell, "echo healthy"},
			want: []string{"/bin/sh", "-c", "echo healthy"},
		},
		{
			name: "exec command remains separate",
			test: []string{define.HealthConfigTestCmd, "curl", "-f", "http://localhost:8080/health"},
			want: []string{"curl", "-f", "http://localhost:8080/health"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			probe := healthConfigToProbe(&manifest.Schema2HealthConfig{Test: tc.test})
			if probe == nil || probe.Exec == nil {
				t.Fatal("expected an exec probe")
			}
			if !reflect.DeepEqual(probe.Exec.Command, tc.want) {
				t.Fatalf("command = %#v, want %#v", probe.Exec.Command, tc.want)
			}
		})
	}
}
