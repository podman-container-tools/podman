//go:build !linux

package protectedroot

import (
	"io"
	"os"
)

func (pr PathRoot) openRacy(name string) (*os.File, error) {
	joined, err := pr.Join(name)
	if err != nil {
		return nil, err
	}

	return os.Open(joined)
}

func (pr PathRoot) readFileRacy(name string) ([]byte, error) {
	f, err := pr.openRacy(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return io.ReadAll(f)
}
