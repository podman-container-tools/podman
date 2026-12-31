// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loading

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

func (fo fileOptions) ReadFileFunc() func(string) ([]byte, error) {
	if fo.root != "" {
		root := fo.root

		return func(name string) ([]byte, error) {
			// os.Root only accepts paths relative to the root, but callers (and this package's
			// own file:// handling) routinely produce absolute paths. Rebase an absolute path
			// onto the root before handing it to os.Root.
			rel, err := rootRelative(root, name)
			if err != nil {
				return nil, errors.Join(err, ErrLoader)
			}

			r, err := os.OpenRoot(root)
			if err != nil {
				return nil, errors.Join(err, ErrLoader)
			}
			defer func() { _ = r.Close() }()

			return r.ReadFile(rel)
		}
	}

	if fo.fs == nil {
		return os.ReadFile
	}

	return fo.fs.ReadFile
}

// rootRelative expresses name as a path relative to root, so that it can be resolved by os.Root.
//
// A relative name is returned unchanged: os.Root confines it directly (including "../" traversal
// and symlink escapes, which it rejects at open time).
//
// An absolute name is rebased onto root. If it cannot be expressed relative to root — for
// example because it lives on a different volume on Windows — filepath.Rel returns an error,
// which is propagated so the read is rejected rather than silently escaping the root. An
// absolute path that lexically escapes root yields a "../" prefix here and is then rejected by
// os.Root.
func rootRelative(root, name string) (string, error) {
	osName := toOSPath(name)
	if !filepath.IsAbs(osName) {
		return name, nil
	}

	absRoot, err := filepath.Abs(toOSPath(root))
	if err != nil {
		return "", err
	}

	return filepath.Rel(absRoot, osName)
}

// toOSPath converts a slash-separated path to an OS-native path.
//
// On Windows it additionally normalizes the "/C:/dir" form — a leading separator before a drive
// letter — that file URIs and URL-style path normalization (as performed by
// github.com/go-openapi/spec) produce. Without this, filepath.IsAbs does not recognize such a
// path as absolute and os.Root rejects an otherwise in-root target. This mirrors the file://
// drive-letter handling in LoadStrategy, which the os.Root loader bypasses.
func toOSPath(p string) string {
	p = filepath.FromSlash(p)
	if runtime.GOOS == "windows" {
		p = stripLeadingDriveSlash(p)
	}

	return p
}

// stripLeadingDriveSlash removes a leading separator that precedes a Windows drive letter,
// turning "\C:\dir" (from a "/C:/dir" URL path) into "C:\dir". Any other path is returned
// unchanged. It is pure (no OS dependency) so that its logic can be tested on any platform.
func stripLeadingDriveSlash(p string) string {
	if len(p) >= 3 && (p[0] == '/' || p[0] == '\\') && p[2] == ':' && isASCIILetter(p[1]) {
		return p[1:]
	}

	return p
}

func isASCIILetter(b byte) bool {
	return ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

// openLocal opens a local file for streaming. name must already be normalized by [loadStrategy.localPath].
func (fo fileOptions) openLocal(name string) (io.ReadCloser, error) {
	switch fo.localStrategy() {
	case strategyLocalRoot:
		rel, err := rootRelative(fo.root, name)
		if err != nil {
			return nil, errors.Join(err, ErrLoader)
		}

		r, err := os.OpenRoot(fo.root)
		if err != nil {
			return nil, errors.Join(err, ErrLoader)
		}
		// a file opened from an os.Root stays readable after the root is closed
		defer func() { _ = r.Close() }()

		return r.Open(rel)

	case strategyLocalFS, strategyLocalEmbedFS:
		return fo.fs.Open(name)

	case strategyLocalOS, strategyRemote:
		return os.Open(name)

	default:
		return os.Open(name)
	}
}

type readFileFS struct {
	fs.FS
}

func (r readFileFS) ReadFile(name string) ([]byte, error) {
	return fs.ReadFile(r.FS, name)
}
