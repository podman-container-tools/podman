//go:build !remote && (linux || freebsd)

package abi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// multiQuadletSrc is a .quadlets file with two quadlet sections and
// no trailing newline.
const multiQuadletSrc = "# FileName=one\n[Container]\nContainerName=one\nImage=localhost/one:latest\n\n---\n\n# FileName=two\n[Container]\nContainerName=two\nImage=localhost/two:latest"

func TestParseMultiQuadletFileTrailingNewline(t *testing.T) {
	for _, tt := range []struct {
		name   string
		source string
	}{
		{name: "source ends with newline", source: multiQuadletSrc + "\n"},
		{name: "source without trailing newline", source: multiQuadletSrc},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srcFile := filepath.Join(t.TempDir(), "t.quadlets")
			require.NoError(t, os.WriteFile(srcFile, []byte(tt.source), 0o644))

			sections, err := parseMultiQuadletFile(srcFile)
			require.NoError(t, err)
			require.Len(t, sections, 2)

			for _, section := range sections {
				assert.True(t, strings.HasSuffix(section.content, "\n"),
					"section %q does not end with a newline", section.name)
				assert.False(t, strings.HasSuffix(section.content, "\n\n"),
					"section %q ends with more than one newline", section.name)
			}
		})
	}
}

func TestParseMultiQuadletFileDuplicateFileName(t *testing.T) {
	// Two sections with the same FileName would be installed to the same
	// destination; the parser must reject them up front.
	src := "# FileName=one\n[Container]\nImage=localhost/one:latest\n\n---\n\n# FileName=two\n[Container]\nImage=localhost/two:latest\n\n---\n\n# FileName=one\n[Container]\nImage=localhost/three:latest\n"
	srcFile := filepath.Join(t.TempDir(), "t.quadlets")
	require.NoError(t, os.WriteFile(srcFile, []byte(src), 0o644))

	_, err := parseMultiQuadletFile(srcFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate FileName")
	assert.Contains(t, err.Error(), "section 3")
	assert.Contains(t, err.Error(), "section 1")
}

func TestFindShadowingQuadlet(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	// Application subdirectories of dirA, both containing a Quadlet with
	// the same name.
	require.NoError(t, os.MkdirAll(filepath.Join(dirA, "app-one"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dirA, "app-two"), 0o755))

	writeQuadlet := func(dir, name string) {
		t.Helper()
		err := os.WriteFile(filepath.Join(dir, name), []byte("[Container]\nImage=docker.io/library/alpine:latest\n"), 0o644)
		require.NoError(t, err)
	}

	// The Quadlet generator searches the directories returned by
	// GetUnitDirs in order and uses the first Quadlet file it finds for a
	// given name; later ones are ignored.
	t.Setenv("QUADLET_UNIT_DIRS", dirA+":"+dirB)

	writeQuadlet(dirA, "dup.container")
	writeQuadlet(dirB, "dup.container")
	writeQuadlet(dirB, "only-b.container")
	writeQuadlet(filepath.Join(dirA, "app-one"), "app-dup.container")
	writeQuadlet(filepath.Join(dirA, "app-two"), "app-dup.container")
	writeQuadlet(dirA, "topdup.container")
	writeQuadlet(filepath.Join(dirA, "app-one"), "topdup.container")

	tests := []struct {
		name          string
		installedPath string
		want          string
	}{
		{
			name:          "installed Quadlet is shadowed by a Quadlet in an earlier directory",
			installedPath: filepath.Join(dirB, "dup.container"),
			want:          filepath.Join(dirA, "dup.container"),
		},
		{
			name:          "installed Quadlet is the first one found",
			installedPath: filepath.Join(dirA, "dup.container"),
			want:          "",
		},
		{
			name:          "no other Quadlet with the same name exists",
			installedPath: filepath.Join(dirB, "only-b.container"),
			want:          "",
		},
		{
			name:          "Quadlet in an application is shadowed by the same application in an earlier directory",
			installedPath: filepath.Join(dirA, "app-two", "app-dup.container"),
			want:          filepath.Join(dirA, "app-one", "app-dup.container"),
		},
		{
			name:          "Quadlet in an application is shadowed by a top-level Quadlet in the same directory",
			installedPath: filepath.Join(dirA, "app-one", "topdup.container"),
			want:          filepath.Join(dirA, "topdup.container"),
		},
		{
			name:          "top-level Quadlet is not shadowed by a Quadlet in an application",
			installedPath: filepath.Join(dirA, "topdup.container"),
			want:          "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := findShadowingQuadlet(tt.installedPath); got != tt.want {
				t.Errorf("findShadowingQuadlet(%q) = %q, want %q", tt.installedPath, got, tt.want)
			}
		})
	}
}

func TestMultiQuadletFileInstallTrailingNewline(t *testing.T) {
	// The parser trims each section and adds a trailing newline, so the
	// installed files end up identical regardless of whether the source
	// ends with a newline; test both to pin the behavior for source
	// files that lack a trailing newline.
	for _, tt := range []struct {
		name   string
		source string
	}{
		{name: "source ends with newline", source: multiQuadletSrc + "\n"},
		{name: "source without trailing newline", source: multiQuadletSrc},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srcFile := filepath.Join(t.TempDir(), "t.quadlets")
			require.NoError(t, os.WriteFile(srcFile, []byte(tt.source), 0o644))

			sections, err := parseMultiQuadletFile(srcFile)
			require.NoError(t, err)
			require.Len(t, sections, 2)

			installDir := t.TempDir()
			ic := &ContainerEngine{}
			for _, section := range sections {
				dest, err := installMultiQuadletSection(context.Background(), ic, section, installDir, false)
				require.NoError(t, err)

				data, err := os.ReadFile(dest)
				require.NoError(t, err)
				assert.True(t, strings.HasSuffix(string(data), "\n"),
					"installed %q does not end with a newline", section.name)
				assert.False(t, strings.HasSuffix(string(data), "\n\n"),
					"installed %q ends with more than one newline", section.name)
			}
		})
	}
}
