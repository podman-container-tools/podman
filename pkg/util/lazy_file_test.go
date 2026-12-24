package util

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLazyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	require.NoError(t, os.WriteFile(path, []byte("old content"), 0o600))

	// Nothing written, the existing file must be kept
	f := NewLazyFile(path)
	require.NoError(t, f.Close())
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "old content", string(content))

	// The first write truncates, later ones append
	f = NewLazyFile(path)
	for _, s := range []string{"new", " data"} {
		_, err = f.Write([]byte(s))
		require.NoError(t, err)
	}
	require.NoError(t, f.Close())
	content, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "new data", string(content))

	// Open errors are returned by Write
	f = NewLazyFile(filepath.Join(path, "not-a-dir"))
	_, err = f.Write([]byte("x"))
	require.Error(t, err)
	require.NoError(t, f.Close())
}
