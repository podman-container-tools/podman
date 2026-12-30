package quadlet

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRootlessUIDSymlink(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	users := filepath.Join(base, "users")
	private := filepath.Join(base, "private")
	shared := filepath.Join(base, "shared")
	for _, dir := range []string{users, private, shared} {
		require.NoError(t, os.Mkdir(dir, 0o755))
	}
	uid := filepath.Join(users, "1000")
	require.NoError(t, os.Symlink(private, uid))
	require.NoError(t, os.Symlink(shared, filepath.Join(users, "common")))

	paths := NewSearchPaths(true)
	roots := []string{users}
	AppendSubPaths(paths, users, true, GetNonNumericFilter(roots))
	require.Equal(t, []string{users, shared}, paths.GetSortedPaths())

	AppendSubPaths(paths, uid, true, GetUserLevelFilter(roots))
	require.Equal(t, []string{users, shared, private}, paths.GetSortedPaths())
}
