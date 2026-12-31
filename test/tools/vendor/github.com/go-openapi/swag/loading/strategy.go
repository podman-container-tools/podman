// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loading

import (
	"embed"
	"net/url"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// loadStrategy tells where a document comes from, and so how its path is normalized and how it is read.
type loadStrategy uint8

const (
	// strategyLocalOS reads from the OS file system, with no confinement (the default).
	strategyLocalOS loadStrategy = iota
	// strategyLocalFS reads from an [fs.FS] set with [WithFS].
	strategyLocalFS
	// strategyLocalEmbedFS reads from an [embed.FS] set with [WithFS].
	strategyLocalEmbedFS
	// strategyLocalRoot reads from the OS file system, confined to the directory set with [WithRoot].
	strategyLocalRoot
	// strategyRemote fetches over http or https.
	strategyRemote
)

// strategy selects the load strategy for pth.
//
// Any absolute URL with an http or https scheme is remote. Everything else is local, and the
// options tell which local file system serves it.
func (o options) strategy(pth string) loadStrategy {
	if hasHTTPScheme(pth) {
		return strategyRemote
	}

	return o.localStrategy()
}

// localStrategy selects the local load strategy from the options alone.
func (fo fileOptions) localStrategy() loadStrategy {
	switch {
	case fo.root != "":
		return strategyLocalRoot
	case fo.fs == nil:
		return strategyLocalOS
	default:
		if _, isEmbedFS := fo.fs.(embed.FS); isEmbedFS {
			return strategyLocalEmbedFS
		}

		return strategyLocalFS
	}
}

// hasHTTPScheme reports whether pth is an absolute URL with an http or https scheme,
// selecting the remote loader. The comparison is case-insensitive, as URL schemes are.
//
// Requiring the "://" separator (rather than a bare "http" prefix) avoids misrouting a
// local file whose name merely starts with "http" (e.g. "httpbin.json") to the remote loader.
func hasHTTPScheme(pth string) bool {
	for _, scheme := range [...]string{"http://", "https://"} {
		if len(pth) >= len(scheme) && strings.EqualFold(pth[:len(scheme)], scheme) {
			return true
		}
	}

	return false
}

// localPath turns a path or "file://" URI into the name that the local loader of strategy s expects.
//
// See [LoadStrategy] for the rules.
func (s loadStrategy) localPath(p string) (string, error) {
	upth, err := url.PathUnescape(p)
	if err != nil {
		return "", err
	}

	// crude processing: trim the file:// prefix. This leaves full URIs with a host with a (mostly) unexpected result
	cpth, hasPrefix := strings.CutPrefix(upth, "file://")

	switch s {
	case strategyLocalEmbedFS:
		// embed.FS always uses "/" as separator, even on windows, and rejects leading "./" or "/".
		return strings.TrimLeft(filepath.ToSlash(cpth), "./"), nil

	case strategyLocalFS, strategyLocalRoot:
		// other fs.FS (e.g. os.DirFS) and os.Root loaders also use "/" on every platform,
		// so they must not go through the windows-native file:// preprocessing.
		//
		// Path confinement is enforced by the loader, not here: the os.Root loader rebases
		// absolute in-root paths and rejects escaping paths ("..", out-of-root absolute,
		// escaping symlinks); an fs.FS loader rejects what its file system does not allow.
		return filepath.ToSlash(cpth), nil

	case strategyLocalOS, strategyRemote:
		fallthrough
	default:
		if !hasPrefix || runtime.GOOS != "windows" {
			// regular file path provided: just normalize slashes
			return filepath.FromSlash(cpth), nil
		}

		return windowsFileURIPath(upth)
	}
}

// windowsFileURIPath converts a "file://" URI to a windows path, supporting drive letters and UNC shares.
func windowsFileURIPath(upth string) (string, error) {
	u, err := url.Parse(filepath.ToSlash(upth))
	if err != nil {
		return "", err
	}

	if u.Host != "" {
		// assume UNC name (volume share)
		// NOTE: UNC port not yet supported

		// when the "host" segment is a drive letter:
		// file://C:/folder/... => C:\folder
		upth = path.Clean(strings.Join([]string{u.Host, u.Path}, `/`))
		if !strings.HasSuffix(u.Host, ":") && u.Host[0] != '.' {
			// tolerance: if we have a leading dot, this can't be a host
			// file://host/share/folder\... ==> \\host\share\path\folder
			upth = "//" + upth
		}
	} else {
		// no host, let's figure out if this is a drive letter
		upth = strings.TrimPrefix(upth, `file://`)
		first, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
		if strings.HasSuffix(first, ":") {
			// drive letter in the first segment:
			// file:///c:/folder/... ==> strip the leading slash
			upth = strings.TrimPrefix(upth, `/`)
		}
	}

	return filepath.FromSlash(upth), nil
}
