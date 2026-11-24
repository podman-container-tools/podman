//go:build linux

package protectedroot

import (
	"io"
	"os"

	"github.com/cyphar/filepath-securejoin/pathrs-lite"
)

// OpenConcurrent opens the file for reading with TOCTOU-safe resolution
// confined to the root. It is only available on Linux. The caller must close
// the returned file.
func (pr PathRoot) OpenConcurrent(name string) (*os.File, error) {
	pr.ensureInitialized()

	file, err := pathrs.OpenInRoot(pr.path, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	return pathrs.Reopen(file, os.O_RDONLY)
}

func (pr PathRoot) openRacy(name string) (*os.File, error) {
	return pr.OpenConcurrent(name)
}

// ReadFileConcurrent reads the entire file with TOCTOU-safe resolution
// confined to the root. It is equivalent to OpenConcurrent followed by
// io.ReadAll and closing the file. It is only available on Linux.
func (pr PathRoot) ReadFileConcurrent(name string) ([]byte, error) {
	f, err := pr.OpenConcurrent(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return io.ReadAll(f)
}

func (pr PathRoot) readFileRacy(name string) ([]byte, error) {
	return pr.ReadFileConcurrent(name)
}
