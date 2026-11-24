//go:build linux

package protectedroot

import "testing"

func TestOpenConcurrent(t *testing.T) {
	testOpen(t, PathRoot.OpenConcurrent)
}

func TestOpenConcurrentConfinesLexicalEscape(t *testing.T) {
	testOpenConfinesLexicalEscape(t, PathRoot.OpenConcurrent)
}

func TestOpenConcurrentConfinesSymlinkEscape(t *testing.T) {
	testOpenConfinesSymlinkEscape(t, PathRoot.OpenConcurrent)
}

func TestOpenConcurrentPanicsOnUninitializedValue(t *testing.T) {
	testOpenPanicsOnUninitializedValue(t, PathRoot.OpenConcurrent)
}

func TestReadFileConcurrent(t *testing.T) {
	testReadFile(t, PathRoot.ReadFileConcurrent)
}

func TestReadFileConcurrentConfinesLexicalEscape(t *testing.T) {
	testReadFileConfinesLexicalEscape(t, PathRoot.ReadFileConcurrent)
}

func TestReadFileConcurrentConfinesSymlinkEscape(t *testing.T) {
	testReadFileConfinesSymlinkEscape(t, PathRoot.ReadFileConcurrent)
}

func TestReadFileConcurrentPanicsOnUninitializedValue(t *testing.T) {
	testReadFilePanicsOnUninitializedValue(t, PathRoot.ReadFileConcurrent)
}
