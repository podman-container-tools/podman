// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loading

import (
	"io"
)

// LoadFromFileOrHTTP loads the bytes from a file or a remote http server based on the path passed in.
//
// Security: by default a local path is read with no confinement, so a caller-controlled path
// (including a "file://" URI or an absolute path) may read any file the process can access.
// When the path may derive from untrusted input, confine local loading with [WithRoot].
func LoadFromFileOrHTTP(pth string, opts ...Option) ([]byte, error) {
	data, _, err := optionsWithDefaults(opts).load(pth)

	return data, err
}

// LoadStrategy returns a loader function for a given path or URI.
//
// The load strategy returns the remote load for any path starting with `http`.
// So this works for any URI with a scheme `http` or `https`.
//
// The fallback strategy is to call the local loader.
//
// The local loader takes a local file system path (absolute or relative) as argument,
// or alternatively a `file://...` URI, **without host** (see also below for windows).
//
// There are a few liberalities, initially intended to be tolerant regarding the URI syntax,
// especially on windows.
//
// Before the local loader is called, the given path is transformed:
//   - percent-encoded characters are unescaped
//   - simple paths (e.g. `./folder/file`) are passed as-is
//   - on windows, occurrences of `/` are replaced by `\`, so providing a relative path such a `folder/file` works too.
//
// For paths provided as URIs with the "file" scheme, please note that:
//   - `file://` is simply stripped.
//     This means that the host part of the URI is not parsed at all.
//     For example, `file:///folder/file" becomes "/folder/file`,
//     but `file://localhost/folder/file` becomes `localhost/folder/file` on unix systems.
//     Similarly, `file://./folder/file` yields `./folder/file`.
//   - on windows, `file://...` can take a host so as to specify an UNC share location.
//
// Reminder about windows-specifics:
// - `file://host/folder/file` becomes an UNC path like `\\host\folder\file` (no port specification is supported)
// - `file:///c:/folder/file` becomes `C:\folder\file`
// - `file://c:/folder/file` is tolerated (without leading `/`) and becomes `c:\folder\file`
func LoadStrategy(pth string, local, remote func(string) ([]byte, error), opts ...Option) func(string) ([]byte, error) {
	o := optionsWithDefaults(opts)
	s := o.strategy(pth)
	if s == strategyRemote {
		return remote
	}

	return func(p string) ([]byte, error) {
		name, err := s.localPath(p)
		if err != nil {
			return nil, err
		}

		return local(name)
	}
}

// ReaderFromFileOrHTTP opens a file or a remote document and returns a reader for its content.
//
// It accepts the same paths, URIs and options as [LoadFromFileOrHTTP], but does not read
// the document in memory. Use it to decode a document as a stream, e.g. with [json.Decoder]:
//
//	rdr, err := loading.ReaderFromFileOrHTTP(pth)
//	if err != nil {
//		return err
//	}
//	defer rdr.Close()
//
//	err = json.NewDecoder(rdr).Decode(&doc)
//
// The caller must close the reader. Errors met before the content is available (a missing file,
// an http status other than 200 OK, ...) are returned at once. Other errors come from Read.
//
// For a remote document, the timeout set with [WithTimeout] covers reading the body too.
//
// The reader returns the document as it is stored: use [JSONReader] to get JSON from a YAML document.
//
// Security: see [LoadFromFileOrHTTP].
func ReaderFromFileOrHTTP(pth string, opts ...Option) (io.ReadCloser, error) {
	o := optionsWithDefaults(opts)
	res, err := o.open(pth)
	if err != nil {
		return nil, err
	}

	return res.ReadCloser, nil
}

// open opens the document at pth for streaming.
func (o options) open(pth string) (*resource, error) {
	s := o.strategy(pth)
	if s == strategyRemote {
		return o.openRemote(pth)
	}

	name, err := s.localPath(pth)
	if err != nil {
		return nil, err
	}

	rdr, err := o.openLocal(name)
	if err != nil {
		return nil, err
	}

	return &resource{ReadCloser: rdr}, nil
}

// load reads the whole document at pth, and returns the Content-Type of a remote document.
func (o options) load(pth string) ([]byte, string, error) {
	s := o.strategy(pth)
	if s == strategyRemote {
		res, err := o.openRemote(pth)
		if err != nil {
			return nil, "", err
		}
		defer closeBody(res)

		data, err := io.ReadAll(res)

		return data, res.contentType, err
	}

	name, err := s.localPath(pth)
	if err != nil {
		return nil, "", err
	}

	data, err := o.ReadFileFunc()(name)

	return data, "", err
}
