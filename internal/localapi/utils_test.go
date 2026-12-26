//go:build linux || darwin || freebsd

package localapi

import (
	"testing"

	spec "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/podman/v6/pkg/machine/define"
	"go.podman.io/podman/v6/pkg/machine/vmconfigs"
	"go.podman.io/podman/v6/pkg/specgen"
)

func TestIsPathAvailableOnMachine_Unix(t *testing.T) {
	tests := []struct {
		name           string
		mounts         []*vmconfigs.Mount
		vmType         define.VMType
		localPath      string
		wantRemotePath string
		wantFound      bool
	}{
		{
			name: "QEMU - Path within mount",
			mounts: []*vmconfigs.Mount{
				{
					Source: "/home/test",
					Target: "/home/user",
				},
			},
			vmType:         define.QemuVirt,
			localPath:      "/home/test/project/file.txt",
			wantRemotePath: "/home/user/project/file.txt",
			wantFound:      true,
		},
		{
			name: "QEMU - Path exactly at mount point",
			mounts: []*vmconfigs.Mount{
				{
					Source: "/home/test",
					Target: "/mnt/host",
				},
			},
			vmType:         define.QemuVirt,
			localPath:      "/home/test",
			wantRemotePath: "/mnt/host",
			wantFound:      true,
		},
		{
			name: "QEMU - Path not in any mount",
			mounts: []*vmconfigs.Mount{
				{
					Source: "/home/test",
					Target: "/mnt/test",
				},
			},
			vmType:    define.QemuVirt,
			localPath: "/home/another/file.txt",
			wantFound: false,
		},
		{
			name: "QEMU - Multiple mounts, path in second",
			mounts: []*vmconfigs.Mount{
				{
					Source: "/home/first",
					Target: "/mnt/first",
				},
				{
					Source: "/home/second",
					Target: "/mnt/second",
				},
			},
			vmType:         define.QemuVirt,
			localPath:      "/home/second/data",
			wantRemotePath: "/mnt/second/data",
			wantFound:      true,
		},
		{
			name: "QEMU - Nested subdirectory in mount",
			mounts: []*vmconfigs.Mount{
				{
					Source: "/home/test",
					Target: "/home/user",
				},
			},
			vmType:         define.QemuVirt,
			localPath:      "/home/test/deep/nested/path/file.go",
			wantRemotePath: "/home/user/deep/nested/path/file.go",
			wantFound:      true,
		},
		{
			name:      "QEMU - Empty mounts list",
			mounts:    []*vmconfigs.Mount{},
			vmType:    define.QemuVirt,
			localPath: "/home/test/file.txt",
			wantFound: false,
		},
		{
			name: "LibKrun - Path within mount",
			mounts: []*vmconfigs.Mount{
				{
					Source: "/Users/developer/projects",
					Target: "/mnt/projects",
				},
			},
			vmType:         define.LibKrun,
			localPath:      "/Users/developer/projects/myapp/src/main.go",
			wantRemotePath: "/mnt/projects/myapp/src/main.go",
			wantFound:      true,
		},
		{
			name: "AppleHV - Path within mount",
			mounts: []*vmconfigs.Mount{
				{
					Source: "/Users/developer",
					Target: "/home/developer",
				},
			},
			vmType:         define.AppleHvVirt,
			localPath:      "/Users/developer/Documents/code",
			wantRemotePath: "/home/developer/Documents/code",
			wantFound:      true,
		},
		{
			name: "Multiple mounts - first match wins",
			mounts: []*vmconfigs.Mount{
				{
					Source: "/home",
					Target: "/mnt/home",
				},
				{
					Source: "/home/user",
					Target: "/mnt/user",
				},
			},
			vmType:         define.QemuVirt,
			localPath:      "/home/user/file.txt",
			wantRemotePath: "/mnt/home/user/file.txt",
			wantFound:      true,
		},
		{
			name: "QEMU - Ignore file within mount",
			mounts: []*vmconfigs.Mount{
				{
					Source: "/home/test",
					Target: "/mnt/host",
				},
			},
			vmType:         define.QemuVirt,
			localPath:      "/home/test/project/.containerignore",
			wantRemotePath: "/mnt/host/project/.containerignore",
			wantFound:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, found := IsPathAvailableOnMachine(tt.mounts, tt.vmType, tt.localPath)

			assert.Equal(t, tt.wantFound, found, "found flag mismatch")

			if tt.wantFound {
				require.NotNil(t, result, "result should not be nil when found is true")
				assert.Equal(t, tt.wantRemotePath, result.RemotePath, "RemotePath mismatch")
			} else {
				assert.Nil(t, result, "result should be nil when found is false")
			}
		})
	}
}

func TestTranslateSpecgenHostPaths_BootcRemap(t *testing.T) {
	mounts := []*vmconfigs.Mount{
		{Source: "/Users", Target: "/var/mnt/Users"},
		{Source: "/private", Target: "/var/mnt/private"},
	}

	s := &specgen.SpecGenerator{
		ContainerBasicConfig: specgen.ContainerBasicConfig{},
		ContainerStorageConfig: specgen.ContainerStorageConfig{
			Mounts: []spec.Mount{
				{Type: "bind", Source: "/Users/me/proj", Destination: "/app"},
				{Type: "tmpfs", Source: "tmpfs", Destination: "/tmp/x"},
				{Type: "bind", Source: "/not/mounted/here", Destination: "/other"},
			},
			OverlayVolumes: []*specgen.OverlayVolume{
				{Source: "/Users/me/lower", Destination: "/ovl"},
			},
			Volumes: []*specgen.NamedVolume{
				{Name: "myvol", Dest: "/data"},
			},
		},
	}

	TranslateSpecgenHostPaths(mounts, define.AppleHvVirt, s)

	assert.Equal(t, "/var/mnt/Users/me/proj", s.Mounts[0].Source)
	assert.Equal(t, "tmpfs", s.Mounts[1].Source, "tmpfs source must stay")
	assert.Equal(t, "/not/mounted/here", s.Mounts[2].Source, "unmapped bind left as-is")
	assert.Equal(t, "/var/mnt/Users/me/lower", s.OverlayVolumes[0].Source)
	assert.Equal(t, "myvol", s.Volumes[0].Name, "named volume unchanged")
}
