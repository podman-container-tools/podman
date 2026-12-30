package machine

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeBootcMountTarget(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"/Users", "/var/mnt/Users"},
		{"/private", "/var/mnt/private"},
		{"/var/folders", "/var/folders"},
		{"/var/folders/xx/T", "/var/folders/xx/T"},
		{"/var/mnt/data", "/var/mnt/data"},
		{"/mnt/data", "/var/mnt/data"},
		{"/home", "/var/home"},
		{"/home/alice", "/var/home/alice"},
		{"/home/alice/src", "/var/home/alice/src"},
		{"/var/home/alice", "/var/home/alice"},
		{"/localTHING", "/var/mnt/localTHING"},
		{"/etc/containers", "/etc/containers"},
		{"/etc/containers/certs.d", "/etc/containers/certs.d"},
		{"/opt/foo", "/var/mnt/opt/foo"},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, NormalizeBootcMountTarget(c.in), "in=%q", c.in)
	}
}

func TestIsExpectedBootcDefaultRemap(t *testing.T) {
	assert.True(t, isExpectedBootcDefaultRemap("/Users"))
	assert.True(t, isExpectedBootcDefaultRemap("/Users/me"))
	assert.True(t, isExpectedBootcDefaultRemap("/private"))
	assert.True(t, isExpectedBootcDefaultRemap("/private/tmp"))
	assert.False(t, isExpectedBootcDefaultRemap("/opt/foo"))
	assert.False(t, isExpectedBootcDefaultRemap("/localTHING"))
	assert.False(t, isExpectedBootcDefaultRemap("/mnt/data"))
}

func TestBootcMountTargetNeedsIgnitionDir(t *testing.T) {
	assert.True(t, BootcMountTargetNeedsIgnitionDir("/var/mnt/Users"))
	assert.True(t, BootcMountTargetNeedsIgnitionDir("/var/mnt/data"))
	assert.True(t, BootcMountTargetNeedsIgnitionDir("/var/folders"))
	assert.True(t, BootcMountTargetNeedsIgnitionDir("/var/folders/xx"))
	assert.False(t, BootcMountTargetNeedsIgnitionDir("/Users"))
	assert.False(t, BootcMountTargetNeedsIgnitionDir("/mnt/data"))
	assert.False(t, BootcMountTargetNeedsIgnitionDir("/etc/containers"))
}

func TestGenerateSystemDFilesForVirtiofsMountsWhereAsIs(t *testing.T) {
	mounts := []VirtIoFs{
		NewVirtIoFsMount("/Users", "/var/mnt/Users", false),
		NewVirtIoFsMount("/host/data", "/var/mnt/data", false),
		NewVirtIoFsMount("/var/folders", "/var/folders", false),
	}

	units, dirs, err := GenerateSystemDFilesForVirtiofsMounts(mounts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assert.Len(t, units, 3)
	assert.Len(t, dirs, 3)
	assert.Equal(t, "/var/mnt/Users", dirs[0].Path)
	assert.Equal(t, "/var/mnt/data", dirs[1].Path)
	assert.Equal(t, "/var/folders", dirs[2].Path)

	cases := []struct {
		wantName  string
		wantWhere string
	}{
		{"var-mnt-Users.mount", "/var/mnt/Users"},
		{"var-mnt-data.mount", "/var/mnt/data"},
		{"var-folders.mount", "/var/folders"},
	}

	for i, c := range cases {
		u := units[i]
		assert.Equal(t, c.wantName, u.Name, "unit[%d].Name", i)
		assert.Nil(t, u.Enabled, "unit[%d].Enabled must be unset (use WithUnitWantedBy)", i)
		if assert.NotNil(t, u.Contents, "unit[%d].Contents", i) {
			assert.Contains(t, *u.Contents, "Where="+c.wantWhere, "unit[%d] missing Where=", i)
		}
	}
}

func TestGenerateSystemDFilesForVirtiofsMountsReadOnly(t *testing.T) {
	tests := []struct {
		name         string
		mounts       []VirtIoFs
		wantReadOnly []bool
	}{
		{
			name: "read-only volume mount specifies ro option",
			mounts: []VirtIoFs{
				NewVirtIoFsMount("/host/ro-dir", "/var/mnt/ro-dir", true),
			},
			wantReadOnly: []bool{true},
		},
		{
			name: "read-write volume mount omits ro option",
			mounts: []VirtIoFs{
				NewVirtIoFsMount("/host/rw-dir", "/var/mnt/rw-dir", false),
			},
			wantReadOnly: []bool{false},
		},
		{
			name: "mixed read-only and read-write mounts correctly reflect options",
			mounts: []VirtIoFs{
				NewVirtIoFsMount("/host/ro-dir", "/var/mnt/ro-dir", true),
				NewVirtIoFsMount("/host/rw-dir", "/var/mnt/rw-dir", false),
			},
			wantReadOnly: []bool{true, false},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			units, dirs, err := GenerateSystemDFilesForVirtiofsMounts(tt.mounts)
			assert.NoError(t, err)

			assert.Len(t, units, len(tt.mounts))
			assert.Len(t, dirs, len(tt.mounts))
			for i, isReadOnly := range tt.wantReadOnly {
				u := units[i]
				assert.NotNil(t, u.Contents)
				assert.Equal(t, tt.mounts[i].Target, dirs[i].Path)
				if isReadOnly {
					assert.Contains(t, *u.Contents, "Options=context=\"system_u:object_r:nfs_t:s0\",ro")
				} else {
					assert.Contains(t, *u.Contents, "Options=context=\"system_u:object_r:nfs_t:s0\"")
					assert.NotContains(t, *u.Contents, ",ro")
				}
			}
		})
	}
}
