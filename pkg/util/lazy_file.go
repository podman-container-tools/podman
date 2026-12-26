package util

import "os"

// LazyFile is an io.WriteCloser that creates or truncates the file only when
// the first data is written. An existing file is therefore left untouched when
// an operation fails before it produces any output.
type LazyFile struct {
	path string
	file *os.File
}

// NewLazyFile returns a LazyFile for the given path without opening it.
func NewLazyFile(path string) *LazyFile {
	return &LazyFile{path: path}
}

func (l *LazyFile) Write(p []byte) (int, error) {
	if l.file == nil {
		// Use O_WRONLY since opening e.g. /dev/stderr for reading can fail on macOS
		// https://github.com/containers/podman/issues/16870
		file, err := os.OpenFile(l.path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			return 0, err
		}
		l.file = file
	}
	return l.file.Write(p)
}

// Close closes the file if it was opened.
func (l *LazyFile) Close() error {
	if l.file == nil {
		return nil
	}
	return l.file.Close()
}
