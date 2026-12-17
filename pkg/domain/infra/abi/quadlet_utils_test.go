//go:build !remote && (linux || freebsd)

package abi

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestValidateApplicationName(t *testing.T) {
	tests := []struct {
		name        string
		baseDir     string
		application string
		wantErr     bool
	}{
		{
			name:        "valid simple name",
			baseDir:     "/opt/apps",
			application: "myapp",
			wantErr:     false,
		},
		{
			name:        "valid with dots",
			baseDir:     "/opt/apps",
			application: "my.app.v1",
			wantErr:     false,
		},
		{
			name:        "empty application",
			baseDir:     "/opt/apps",
			application: "",
			wantErr:     true,
		},
		{
			name:        "contains slash",
			baseDir:     "/opt/apps",
			application: "foo/bar",
			wantErr:     true,
		},
		{
			name:        "contains traversal",
			baseDir:     "/opt/apps",
			application: "../etc",
			wantErr:     true,
		},
		{
			name:        "is dot",
			baseDir:     "/opt/apps",
			application: ".",
			wantErr:     true,
		},
		{
			name:        "is dot dot",
			baseDir:     "/opt/apps",
			application: "..",
			wantErr:     true,
		},
		{
			name:        "base dir not absolute",
			baseDir:     "relative/path",
			application: "myapp",
			wantErr:     true,
		},
		{
			name:        "attempt to escape base dir (defense check)",
			baseDir:     "/opt/apps",
			application: "../../etc",
			wantErr:     true,
		},
		{
			name:        "prefix edge case (similar prefix but not subdir)",
			baseDir:     "/opt/app",
			application: "sneaky", // results in /opt/app/sneaky (valid)
			wantErr:     false,
		},
		{
			name:        "name ending with a quadlet extension is invalid",
			baseDir:     "/opt/apps",
			application: "myapp.container",
			wantErr:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateApplicationName(tt.baseDir, tt.application)

			if (err != nil) != tt.wantErr {
				t.Fatalf("expected error=%v, got err=%v", tt.wantErr, err)
			}
		})
	}
}

func TestIsUnitActive(t *testing.T) {
	tests := []struct {
		activeState string
		want        bool
	}{
		// Units that are running or in the process of starting,
		// stopping or reloading are considered active.
		{"active", true},
		{"activating", true},
		{"deactivating", true},
		{"reloading", true},
		// Units that are not running or starting are not active.
		{"inactive", false},
		{"failed", false},
		{"", false},
		{"unknown", false},
	}

	for _, tt := range tests {
		t.Run(tt.activeState, func(t *testing.T) {
			if got := isUnitActive(tt.activeState); got != tt.want {
				t.Errorf("isUnitActive(%q) = %v, want %v", tt.activeState, got, tt.want)
			}
		})
	}
}

func TestQuadletUnitActive(t *testing.T) {
	tests := []struct {
		status string
		want   bool
	}{
		// systemd "ActiveState/SubState" strings for active units.
		{"active/running", true},
		{"active/exited", true},
		{"activating/start", true},
		{"deactivating/stop-sigterm", true},
		{"reloading/reload-signal", true},
		// systemd "ActiveState/SubState" strings for inactive units.
		{"inactive/dead", false},
		{"failed/failed", false},
		// podman-defined statuses.
		{"Not loaded", false},
		{"loaded template", false},
		// Error messages from parsing Quadlet files must not be
		// mistaken for unit statuses.
		{"parsing Quadlet file /foo: invalid option", false},
	}

	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			if got := quadletUnitActive(tt.status); got != tt.want {
				t.Errorf("quadletUnitActive(%q) = %v, want %v", tt.status, got, tt.want)
			}
		})
	}
}

func TestGetQuadletApplication(t *testing.T) {
	const (
		adminDir  = "/etc/containers/systemd"
		distroDir = "/usr/share/containers/systemd"
		configDir = "/home/user/.config/containers/systemd"
		usersDir  = adminDir + "/users"
		uidDir    = usersDir + "/1000"
	)

	rootfulRoots := []string{"/run/containers/systemd", adminDir, distroDir}
	rootlessRoots := []string{"/run/user/1000/containers/systemd", configDir, usersDir, uidDir}

	tests := []struct {
		name     string
		rootDirs []string
		quadlet  string
		want     string
	}{
		{name: "quadlet in root directory", rootDirs: rootfulRoots, quadlet: adminDir + "/foo.container", want: ""},
		{name: "quadlet in application directory", rootDirs: rootfulRoots, quadlet: adminDir + "/myapp/foo.container", want: "myapp"},
		{name: "quadlet nested in application directory", rootDirs: rootfulRoots, quadlet: adminDir + "/myapp/sub/foo.container", want: "myapp"},
		{name: "quadlet in distro directory", rootDirs: rootfulRoots, quadlet: distroDir + "/myapp/foo.container", want: "myapp"},
		{name: "quadlet not in any root directory", rootDirs: rootfulRoots, quadlet: "/opt/foo.container", want: ""},
		{name: "sibling with matching prefix", rootDirs: rootfulRoots, quadlet: adminDir + "-users/myapp/foo.container", want: ""},
		{name: "rootless quadlet in config directory", rootDirs: rootlessRoots, quadlet: configDir + "/foo.container", want: ""},
		{name: "rootless quadlet in config application", rootDirs: rootlessRoots, quadlet: configDir + "/myapp/foo.container", want: "myapp"},
		{name: "rootless quadlet in users directory", rootDirs: rootlessRoots, quadlet: usersDir + "/myapp/foo.container", want: "myapp"},
		{name: "rootless quadlet in own UID directory", rootDirs: rootlessRoots, quadlet: uidDir + "/foo.container", want: ""},
		{name: "rootless quadlet in application in own UID directory", rootDirs: rootlessRoots, quadlet: uidDir + "/myapp/foo.container", want: "myapp"},
		// Note: GetUnitDirs never returns directories for other users'
		// UID directories, so the helper is never called with paths
		// below them in practice; the application name is simply the
		// first component of the path relative to the deepest root.
		{name: "rootless quadlet in another user UID directory", rootDirs: rootlessRoots, quadlet: usersDir + "/2000/myapp/foo.container", want: "2000"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := getQuadletApplication(tt.rootDirs, tt.quadlet)
			if got != tt.want {
				t.Errorf("getQuadletApplication(%q) = %q, want %q", tt.quadlet, got, tt.want)
			}
		})
	}
}

func TestGetQuadlets(t *testing.T) {
	dir := t.TempDir()

	writeFile := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("[Container]\nImage=foo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mkdir := func(path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	writeFile(filepath.Join(dir, "top.container"))
	writeFile(filepath.Join(dir, "ignored.txt"))
	mkdir(filepath.Join(dir, "myapp"))
	writeFile(filepath.Join(dir, "myapp", "nested.container"))
	// Files in drop-in directories are not Quadlets and must not be
	// returned.
	mkdir(filepath.Join(dir, "top.container.d"))
	writeFile(filepath.Join(dir, "top.container.d", "dropin.container"))

	got := getQuadlets(dir)
	want := []string{filepath.Join(dir, "top.container")}
	if !slices.Equal(got, want) {
		t.Errorf("getQuadlets(%q) = %v, want %v", dir, got, want)
	}

	// Subdirectories are not scanned; the caller is expected to pass every
	// directory it wants to search, as GetUnitDirs does.
	got = getQuadlets(filepath.Join(dir, "myapp"))
	want = []string{filepath.Join(dir, "myapp", "nested.container")}
	if !slices.Equal(got, want) {
		t.Errorf("getQuadlets(%q) = %v, want %v", filepath.Join(dir, "myapp"), got, want)
	}

	// Missing directories are not an error.
	if got := getQuadlets(filepath.Join(dir, "does-not-exist")); len(got) != 0 {
		t.Errorf("getQuadlets on missing directory = %v, want empty", got)
	}
}
