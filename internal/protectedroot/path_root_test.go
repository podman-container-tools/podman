package protectedroot

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewPathRoot(t *testing.T) {
	path := "/var/lib/containers/storage/overlay/abc/merged"
	pr, err := NewPathRoot(path)
	assert.NoError(t, err)
	assert.Equal(t, path, pr.path)
}

func TestNewPathRootRejectsEmpty(t *testing.T) {
	_, err := NewPathRoot("")
	assert.Error(t, err)
}

func TestNewOptionalPathRoot(t *testing.T) {
	path := "/var/lib/containers/storage/overlay/abc/merged"
	pr, err := NewOptionalPathRoot(path)
	assert.NoError(t, err)
	require.NotNil(t, pr)
	assert.Equal(t, path, pr.path)
}

func TestNewOptionalPathRootReturnsNilForEmpty(t *testing.T) {
	pr, err := NewOptionalPathRoot("")
	assert.NoError(t, err)
	assert.Nil(t, pr)
}

func TestJoin(t *testing.T) {
	root := t.TempDir()
	pr, err := NewPathRoot(root)
	require.NoError(t, err)

	joined, err := pr.Join("a/b/c")
	assert.NoError(t, err)
	assert.Equal(t, filepath.Join(root, "a/b/c"), joined)
}

func TestJoinConfinesLexicalEscape(t *testing.T) {
	root := t.TempDir()
	pr, err := NewPathRoot(root)
	require.NoError(t, err)

	escaped, err := pr.Join("../../../../etc/passwd")
	assert.NoError(t, err)
	assert.NotEqual(t, filepath.Join(root, "../../../../etc/passwd"), escaped)
	assert.Equal(t, filepath.Join(root, "etc/passwd"), escaped)
}

func TestJoinConfinesSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	pr, err := NewPathRoot(root)
	require.NoError(t, err)
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "escape")))

	joined, err := pr.Join("escape/passwd")
	assert.NoError(t, err)
	assert.NotEqual(t, filepath.Join(outside, "passwd"), joined)
	// On Windows, SecureJoin drops the volume name when re-rooting an absolute
	// symlink target. Strip it manually so filepath.Join yields the same path.
	outsideWithoutVolume := outside[len(filepath.VolumeName(outside)):]
	assert.Equal(t, filepath.Join(root, outsideWithoutVolume, "passwd"), joined)
}

func TestJoinPanicsOnUninitializedValue(t *testing.T) {
	var pr PathRoot
	assert.Panics(t, func() { _, _ = pr.Join("a") })
}

func TestOpenOSRootPanicsOnUninitializedValue(t *testing.T) {
	var pr PathRoot
	assert.Panics(t, func() { _, _ = pr.OpenOSRoot() })
}

func TestOpenRacy(t *testing.T) {
	testOpen(t, PathRoot.OpenRacy)
}

func TestOpenRacyConfinesLexicalEscape(t *testing.T) {
	testOpenConfinesLexicalEscape(t, PathRoot.OpenRacy)
}

func TestOpenRacyConfinesSymlinkEscape(t *testing.T) {
	testOpenConfinesSymlinkEscape(t, PathRoot.OpenRacy)
}

func TestOpenRacyPanicsOnUninitializedValue(t *testing.T) {
	testOpenPanicsOnUninitializedValue(t, PathRoot.OpenRacy)
}

type openFunc func(PathRoot, string) (*os.File, error)

func testOpen(t *testing.T, open openFunc) {
	t.Helper()

	root := t.TempDir()
	pr, err := NewPathRoot(root)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "a/b"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a/b/c"), []byte("contents"), 0o600))
	expected, err := os.Stat(filepath.Join(root, "a/b/c"))
	require.NoError(t, err)

	f, err := open(pr, "a/b/c")
	require.NoError(t, err)
	defer f.Close()

	info, err := f.Stat()
	require.NoError(t, err)
	assert.True(t, os.SameFile(expected, info))
}

func testOpenConfinesLexicalEscape(t *testing.T, open openFunc) {
	t.Helper()

	root := t.TempDir()
	pr, err := NewPathRoot(root)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "etc"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "etc/passwd"), []byte("re-rooted"), 0o600))
	expected, err := os.Stat(filepath.Join(root, "etc/passwd"))
	require.NoError(t, err)

	f, err := open(pr, "../../../../etc/passwd")
	require.NoError(t, err)
	defer f.Close()

	info, err := f.Stat()
	require.NoError(t, err)
	assert.True(t, os.SameFile(expected, info))
}

func testOpenConfinesSymlinkEscape(t *testing.T, open openFunc) {
	t.Helper()

	root := t.TempDir()
	pr, err := NewPathRoot(root)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "etc"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "etc/passwd"), []byte("re-rooted"), 0o600))
	symlinkTarget, err := filepath.Abs("/etc")
	require.NoError(t, err)
	require.NoError(t, os.Symlink(symlinkTarget, filepath.Join(root, "escape")))
	expected, err := os.Stat(filepath.Join(root, "etc/passwd"))
	require.NoError(t, err)

	f, err := open(pr, "/escape/passwd")
	require.NoError(t, err)
	defer f.Close()

	info, err := f.Stat()
	require.NoError(t, err)
	assert.True(t, os.SameFile(expected, info))
}

func testOpenPanicsOnUninitializedValue(t *testing.T, open openFunc) {
	t.Helper()

	var pr PathRoot
	assert.Panics(t, func() { _, _ = open(pr, "a") })
}

func TestReadFileRacy(t *testing.T) {
	testReadFile(t, PathRoot.ReadFileRacy)
}

func TestReadFileRacyConfinesLexicalEscape(t *testing.T) {
	testReadFileConfinesLexicalEscape(t, PathRoot.ReadFileRacy)
}

func TestReadFileRacyConfinesSymlinkEscape(t *testing.T) {
	testReadFileConfinesSymlinkEscape(t, PathRoot.ReadFileRacy)
}

func TestReadFileRacyPanicsOnUninitializedValue(t *testing.T) {
	testReadFilePanicsOnUninitializedValue(t, PathRoot.ReadFileRacy)
}

type readFileFunc func(PathRoot, string) ([]byte, error)

func testReadFile(t *testing.T, readFile readFileFunc) {
	t.Helper()

	root := t.TempDir()
	pr, err := NewPathRoot(root)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "a/b"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a/b/c"), []byte("contents"), 0o600))

	contents, err := readFile(pr, "a/b/c")
	assert.NoError(t, err)
	assert.Equal(t, []byte("contents"), contents)
}

func testReadFileConfinesLexicalEscape(t *testing.T, readFile readFileFunc) {
	t.Helper()

	root := t.TempDir()
	pr, err := NewPathRoot(root)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "etc"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "etc/passwd"), []byte("re-rooted"), 0o600))

	contents, err := readFile(pr, "../../../../etc/passwd")
	assert.NoError(t, err)
	assert.Equal(t, []byte("re-rooted"), contents)
}

func testReadFileConfinesSymlinkEscape(t *testing.T, readFile readFileFunc) {
	t.Helper()

	root := t.TempDir()
	pr, err := NewPathRoot(root)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "etc"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "etc/passwd"), []byte("re-rooted"), 0o600))
	symlinkTarget, err := filepath.Abs("/etc")
	require.NoError(t, err)
	require.NoError(t, os.Symlink(symlinkTarget, filepath.Join(root, "escape")))

	contents, err := readFile(pr, "/escape/passwd")
	assert.NoError(t, err)
	assert.Equal(t, []byte("re-rooted"), contents)
}

func testReadFilePanicsOnUninitializedValue(t *testing.T, readFile readFileFunc) {
	t.Helper()

	var pr PathRoot
	assert.Panics(t, func() { _, _ = readFile(pr, "a") })
}

func TestPathWithoutProtection(t *testing.T) {
	path := "/var/lib/containers/storage/overlay/abc/merged"
	pr, err := NewPathRoot(path)
	assert.NoError(t, err)
	assert.Equal(t, path, pr.PathWithoutProtection())
}

func TestPathWithoutProtectionPanicsOnUninitializedValue(t *testing.T) {
	var pr PathRoot
	assert.Panics(t, func() { pr.PathWithoutProtection() })
}

func TestFormat(t *testing.T) {
	path := "/var/lib/containers/storage/overlay/abc/merged"
	pr, err := NewPathRoot(path)
	require.NoError(t, err)

	assert.Equal(t, path, fmt.Sprintf("%s", pr))
	assert.Equal(t, path, fmt.Sprintf("%v", pr))
}

func TestMarshalJSON(t *testing.T) {
	path := "/var/lib/containers/storage/overlay/abc/merged"
	pr, err := NewPathRoot(path)
	require.NoError(t, err)

	data, err := json.Marshal(pr)
	require.NoError(t, err)
	assert.Equal(t, `"`+path+`"`, string(data))
}

func TestMarshalJSONPanicsOnUninitializedValue(t *testing.T) {
	var pr PathRoot
	assert.Panics(t, func() { _, _ = pr.MarshalJSON() })
}

func TestUnmarshalJSON(t *testing.T) {
	path := "/var/lib/containers/storage/overlay/abc/merged"

	var pr PathRoot
	require.NoError(t, json.Unmarshal([]byte(`"`+path+`"`), &pr))
	assert.Equal(t, path, pr.PathWithoutProtection())
}

func TestUnmarshalJSONRejectsEmpty(t *testing.T) {
	var pr PathRoot
	assert.Error(t, json.Unmarshal([]byte(`""`), &pr))
}
