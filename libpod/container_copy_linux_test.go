//go:build !remote && linux

package libpod

import (
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseStatOutput(t *testing.T) {
	t.Run("broken symlink empty target", func(t *testing.T) {
		info, err := parseStatOutput("/tmp/broken", "symbolic link|15|777|1700000002\n\x00")
		require.NoError(t, err)
		assert.Equal(t, fs.ModeSymlink|0o777, info.Mode)
		assert.Equal(t, "/tmp/broken", info.LinkTarget)
	})

	t.Run("trailing space preserved", func(t *testing.T) {
		info, err := parseStatOutput("/tmp/trail ", "regular file|6|644|1700000003\n\x00/tmp/trail \n")
		require.NoError(t, err)
		assert.Equal(t, "trail ", info.Name)
		assert.Equal(t, "/tmp/trail ", info.LinkTarget)
	})

	t.Run("directory with dot", func(t *testing.T) {
		info, err := parseStatOutput("/tmp/.", "directory|4096|1777|1700000001\n\x00/tmp\n")
		require.NoError(t, err)
		assert.True(t, info.IsDir)
		assert.Equal(t, ".", info.Name)
		assert.Equal(t, "/tmp/.", info.LinkTarget)
	})

	t.Run("missing delimiter", func(t *testing.T) {
		_, err := parseStatOutput("/bad", "garbage")
		assert.Error(t, err)
	})
}

func TestApplyRename(t *testing.T) {
	rename := map[string]string{"old": "new"}
	assert.Equal(t, "new", applyRename("./old", rename))
	assert.Equal(t, "new/sub/file.txt", applyRename("old/sub/file.txt", rename))
	assert.Equal(t, "other.txt", applyRename("other.txt", rename))
}

func TestExecTarCommandRootExcludes(t *testing.T) {
	assert.Equal(t,
		[]string{"tar", "-cf", "-", "--exclude=dev", "--exclude=proc", "--exclude=sys", "-C", "/", "."},
		execTarCommand("/", "/"),
	)
}
