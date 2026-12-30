//go:build !remote && (linux || freebsd)

package abi

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go.podman.io/podman/v6/pkg/domain/entities"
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

func TestCollectQuadlets(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()

	writeQuadlet := func(dir, name string) {
		t.Helper()
		err := os.WriteFile(filepath.Join(dir, name), []byte("[Container]\nImage=docker.io/library/alpine:latest\n"), 0o644)
		if err != nil {
			t.Fatal(err)
		}
	}

	// Two Quadlets with the same name in different search directories, one
	// Quadlet only in the second directory, and a template Quadlet present
	// in both directories.
	writeQuadlet(dirA, "dup.container")
	writeQuadlet(dirB, "dup.container")
	writeQuadlet(dirB, "only-b.container")
	writeQuadlet(dirA, "tmpl@.container")
	writeQuadlet(dirB, "tmpl@.container")

	quadletDirs := []string{dirA, dirB}
	rootDirs := []string{dirA, dirB}

	reports, reportsByService, concreteServiceNames, templateServiceNames := collectQuadlets(quadletDirs, rootDirs)

	// All five Quadlet files are reported, in search path order (each
	// directory in order, files within a directory in lexical order): the
	// Quadlet generator uses the first one it finds for a given name, so
	// the reports must preserve that order.
	wantPaths := []string{
		filepath.Join(dirA, "dup.container"),
		filepath.Join(dirA, "tmpl@.container"),
		filepath.Join(dirB, "dup.container"),
		filepath.Join(dirB, "only-b.container"),
		filepath.Join(dirB, "tmpl@.container"),
	}
	var gotPaths []string
	for _, report := range reports {
		gotPaths = append(gotPaths, report.Path)
	}
	if !slices.Equal(gotPaths, wantPaths) {
		t.Errorf("collectQuadlets reports = %v, want %v", gotPaths, wantPaths)
	}

	// Statuses are not determined here; they are filled in by the caller
	// after querying systemd.
	for _, report := range reports {
		if report.Status != "Not loaded" {
			t.Errorf("report for %q has status %q, want %q", report.Path, report.Status, "Not loaded")
		}
	}

	// Later Quadlets with a name already used by an earlier Quadlet file
	// are shadowed; the first file with a given name is not.
	wantShadowed := []bool{false, false, true, false, true}
	for i, report := range reports {
		if report.Shadowed != wantShadowed[i] {
			t.Errorf("report for %q has Shadowed = %v, want %v", report.Path, report.Shadowed, wantShadowed[i])
		}
	}

	// Each service name is queried only once, even when multiple Quadlets
	// generate it.
	wantConcrete := []string{"dup.service", "only-b.service"}
	if !slices.Equal(concreteServiceNames, wantConcrete) {
		t.Errorf("concreteServiceNames = %v, want %v", concreteServiceNames, wantConcrete)
	}
	wantTemplates := []string{"tmpl@.service"}
	if !slices.Equal(templateServiceNames, wantTemplates) {
		t.Errorf("templateServiceNames = %v, want %v", templateServiceNames, wantTemplates)
	}

	// All Quadlets generating a service name are kept.
	if got := len(reportsByService["dup.service"]); got != 2 {
		t.Errorf("reportsByService[dup.service] has %d entries, want 2", got)
	}
	if got := len(reportsByService["tmpl@.service"]); got != 2 {
		t.Errorf("reportsByService[tmpl@.service] has %d entries, want 2", got)
	}
	if got := len(reportsByService["only-b.service"]); got != 1 {
		t.Errorf("reportsByService[only-b.service] has %d entries, want 1", got)
	}

	// The first report for a duplicated service name is the Quadlet the
	// generator uses.
	dupReports := reportsByService["dup.service"]
	if dupReports[0].Path != filepath.Join(dirA, "dup.container") {
		t.Errorf("first dup.service report = %q, want %q", dupReports[0].Path, filepath.Join(dirA, "dup.container"))
	}
}

func TestCollectQuadletsInvalidQuadlet(t *testing.T) {
	dir := t.TempDir()
	// A Quadlet file that cannot be parsed must still be reported, with
	// its error as status, and must not end up in the service name lists.
	err := os.WriteFile(filepath.Join(dir, "broken.container"), []byte("this is not a unit file\n===\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}

	reports, reportsByService, concreteServiceNames, templateServiceNames := collectQuadlets([]string{dir}, []string{dir})

	if len(reports) != 1 {
		t.Fatalf("collectQuadlets reported %d Quadlets, want 1", len(reports))
	}
	if reports[0].Status == "" || reports[0].Status == "Not loaded" {
		t.Errorf("invalid Quadlet status = %q, want an error message", reports[0].Status)
	}
	if len(reportsByService) != 0 || len(concreteServiceNames) != 0 || len(templateServiceNames) != 0 {
		t.Errorf("invalid Quadlet must not contribute service names, got reports=%v concrete=%v templates=%v", reportsByService, concreteServiceNames, templateServiceNames)
	}
}

func TestCollectQuadletsShadowing(t *testing.T) {
	const invalidContent = "this is not a unit file\n===\n"
	const validContent = "[Container]\nImage=docker.io/library/alpine:latest\n"

	writeFile := func(t *testing.T, dir, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// findReport returns the report for the given path.
	findReport := func(t *testing.T, reports []*entities.ListQuadlet, path string) *entities.ListQuadlet {
		t.Helper()
		for _, report := range reports {
			if report.Path == path {
				return report
			}
		}
		t.Fatalf("no report found for %q", path)
		return nil
	}

	t.Run("invalid quadlet does not shadow a later valid one", func(t *testing.T) {
		dirA := t.TempDir()
		dirB := t.TempDir()
		writeFile(t, dirA, "dup.container", invalidContent)
		writeFile(t, dirB, "dup.container", validContent)

		// Like the Quadlet generator, an invalid Quadlet file does not
		// count as the first valid file with its name; the generator
		// skips it and uses a later file with the same name.
		reports, _, _, _ := collectQuadlets([]string{dirA, dirB}, []string{dirA, dirB})
		if len(reports) != 2 {
			t.Fatalf("collectQuadlets reported %d Quadlets, want 2", len(reports))
		}
		if report := findReport(t, reports, filepath.Join(dirA, "dup.container")); report.Shadowed {
			t.Errorf("invalid Quadlet in first directory must not be marked as shadowed")
		}
		if report := findReport(t, reports, filepath.Join(dirB, "dup.container")); report.Shadowed {
			t.Errorf("valid Quadlet in later directory must not be marked as shadowed by an invalid Quadlet")
		}
	})

	t.Run("valid quadlet shadows a later invalid one", func(t *testing.T) {
		dirA := t.TempDir()
		dirB := t.TempDir()
		writeFile(t, dirA, "dup.container", validContent)
		writeFile(t, dirB, "dup.container", invalidContent)

		reports, _, _, _ := collectQuadlets([]string{dirA, dirB}, []string{dirA, dirB})
		if len(reports) != 2 {
			t.Fatalf("collectQuadlets reported %d Quadlets, want 2", len(reports))
		}
		if report := findReport(t, reports, filepath.Join(dirA, "dup.container")); report.Shadowed {
			t.Errorf("valid Quadlet in first directory must not be marked as shadowed")
		}
		// The later Quadlet is shadowed even though it is invalid; it
		// carries its error status as well.
		report := findReport(t, reports, filepath.Join(dirB, "dup.container"))
		if !report.Shadowed {
			t.Errorf("invalid Quadlet in later directory must be marked as shadowed")
		}
		if report.Status == "" || report.Status == "Not loaded" {
			t.Errorf("invalid Quadlet status = %q, want an error message", report.Status)
		}
	})

	t.Run("three copies shadow all but the first valid one", func(t *testing.T) {
		dirA := t.TempDir()
		dirB := t.TempDir()
		dirC := t.TempDir()
		writeFile(t, dirA, "dup.container", invalidContent)
		writeFile(t, dirB, "dup.container", invalidContent)
		writeFile(t, dirC, "dup.container", validContent)

		dirs := []string{dirA, dirB, dirC}
		reports, _, _, _ := collectQuadlets(dirs, dirs)
		if len(reports) != 3 {
			t.Fatalf("collectQuadlets reported %d Quadlets, want 3", len(reports))
		}
		// Neither invalid Quadlet shadows the valid one; the valid one
		// is the first valid file with this name.
		for _, dir := range dirs {
			if report := findReport(t, reports, filepath.Join(dir, "dup.container")); report.Shadowed {
				t.Errorf("Quadlet in %q must not be marked as shadowed", dir)
			}
		}
	})
}
