package crutils

import (
	"archive/tar"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	metadata "github.com/checkpoint-restore/checkpointctl/lib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/podman/v6/internal/protectedroot"
	"go.podman.io/storage/pkg/archive"
	"go.podman.io/storage/pkg/reexec"
)

func TestMain(m *testing.M) {
	if reexec.Init() {
		return
	}
	os.Exit(m.Run())
}

func TestCRCreateRootFsDiffTar(t *testing.T) {
	if (runtime.GOOS == "linux" || runtime.GOOS == "freebsd") && os.Geteuid() != 0 {
		t.Skip("chrootarchive.Tar requires chroot privileges")
	}

	rootDir := t.TempDir()
	const dirName = "podman-container-checkpoint-test"
	dir := filepath.Join(rootDir, dirName)
	require.NoError(t, os.Mkdir(dir, 0o755))
	const addedContents = "new contents"
	const modifiedContents = "updated contents"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "added"), []byte(addedContents), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "modified"), []byte(modifiedContents), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "unchanged"), nil, 0o644))

	mountPoint, err := protectedroot.NewPathRoot(rootDir)
	require.NoError(t, err)
	deletedPath := "/" + dirName + "/deleted"
	// A modified path that does not exist under the root must be skipped.
	missingPath := "/" + dirName + "/missing"
	changes := []archive.Change{
		{Kind: archive.ChangeModify, Path: "/" + dirName},
		{Kind: archive.ChangeAdd, Path: "/" + dirName + "/added"},
		{Kind: archive.ChangeModify, Path: "/" + dirName + "/modified"},
		{Kind: archive.ChangeModify, Path: missingPath},
		{Kind: archive.ChangeDelete, Path: deletedPath},
	}

	dest := t.TempDir()
	files, err := CRCreateRootFsDiffTar(&changes, mountPoint, dest)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{metadata.RootFsDiffTar, metadata.DeletedFilesFile}, files)

	f, err := os.Open(filepath.Join(dest, metadata.RootFsDiffTar))
	require.NoError(t, err)
	defer f.Close()
	tr := tar.NewReader(f)
	contents := make(map[string]string)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		require.NotContains(t, contents, header.Name)
		data, err := io.ReadAll(tr)
		require.NoError(t, err)
		contents[header.Name] = string(data)
	}
	require.Equal(t, map[string]string{
		dirName + "/added":    addedContents,
		dirName + "/modified": modifiedContents,
	}, contents)

	deleted, _, err := metadata.ReadContainerCheckpointDeletedFiles(dest)
	require.NoError(t, err)
	require.Equal(t, []string{deletedPath}, deleted)
}

func TestCRRuntimeIsGVisor(t *testing.T) {
	assert.True(t, CRRuntimeIsGVisor("/usr/local/bin/runsc"))
	assert.True(t, CRRuntimeIsGVisor("runsc"))
	assert.False(t, CRRuntimeIsGVisor("/usr/bin/crun"))
	assert.False(t, CRRuntimeIsGVisor("/usr/bin/runc"))
	assert.False(t, CRRuntimeIsGVisor("/opt/runsc/bin/crun"))
}

func TestCRRuntimeSupportsCheckpointRestoreGVisor(t *testing.T) {
	// runsc is not executed, so support does not depend on its exit status.
	assert.True(t, CRRuntimeSupportsCheckpointRestore("/nonexistent/runsc"))
	assert.False(t, CRRuntimeSupportsCheckpointRestore("/nonexistent/crun"))
}
