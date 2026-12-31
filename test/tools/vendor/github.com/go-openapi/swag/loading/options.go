// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loading

import (
	"io/fs"
	"net/http"
	"time"

	"github.com/go-openapi/swag/yamlutils"
)

type (
	// Option provides options for loading a file over HTTP or from a file.
	Option func(*options)

	httpOptions struct {
		httpTimeout       time.Duration
		basicAuthUsername string
		basicAuthPassword string
		customHeaders     map[string]string
		client            *http.Client
		negotiate         bool // when true, ask for JSON or YAML and trust the Content-Type of the response
	}

	fileOptions struct {
		fs   fs.ReadFileFS
		root string // when non-empty, local reads are confined to this directory via os.Root
	}

	options struct {
		httpOptions
		fileOptions

		yamlOptions []yamlutils.Option
	}
)

// WithTimeout sets a timeout for the remote file loader.
//
// The default timeout is 30s.
func WithTimeout(timeout time.Duration) Option {
	return func(o *options) {
		o.httpTimeout = timeout
	}
}

// WithBasicAuth sets a basic authentication scheme for the remote file loader.
func WithBasicAuth(username, password string) Option {
	return func(o *options) {
		o.basicAuthUsername = username
		o.basicAuthPassword = password
	}
}

// WithCustomHeaders sets custom headers for the remote file loader.
func WithCustomHeaders(headers map[string]string) Option {
	return func(o *options) {
		if o.customHeaders == nil {
			o.customHeaders = make(map[string]string, len(headers))
		}

		for header, value := range headers {
			o.customHeaders[header] = value
		}
	}
}

// WithHTTPClient overrides the default HTTP client used to fetch a remote file.
//
// By default, [http.DefaultClient] is used.
func WithHTTPClient(client *http.Client) Option {
	return func(o *options) {
		o.client = client
	}
}

// WithFS sets a file system for the local file loader.
//
// If the provided file system is a [fs.ReadFileFS], the ReadFile function is used.
// Otherwise, ReadFile is wrapped using [fs.ReadFile].
//
// By default, the file system is the one provided by the os package.
//
// For example, this may be set to consume from an embedded file system, or a rooted FS.
//
// WithFS and [WithRoot] are mutually exclusive: the last one applied wins.
//
// Security note: a file system built from [os.DirFS] confines paths but does NOT protect
// against symlinks that escape the root. To load from a directory derived from untrusted
// input, prefer [WithRoot], which is symlink-escape resistant.
func WithFS(filesystem fs.FS) Option {
	return func(o *options) {
		o.root = "" // last-wins vs WithRoot
		if rfs, ok := filesystem.(fs.ReadFileFS); ok {
			o.fs = rfs

			return
		}
		o.fs = readFileFS{FS: filesystem}
	}
}

// WithRoot confines local file loading to dir.
//
// Every requested path is resolved within dir. A relative path is resolved against dir; an
// absolute path is rebased onto dir (so a caller that normalizes references to absolute paths,
// such as github.com/go-openapi/spec, still resolves correctly). Any path that would escape dir
// — through ".." traversal, an absolute path pointing outside dir, or a symlink pointing outside
// dir — is rejected. This is built on [os.Root] and is therefore resistant to the symlink
// escapes that a plain [os.DirFS] does not prevent.
//
// WithRoot is the recommended option when loading specs from a location derived from
// untrusted input. It applies to local loading only and has no effect on remote
// (http/https) loading. WithRoot and [WithFS] are mutually exclusive: the last one applied
// wins.
//
// Note: [os.Root] confines path resolution but does not, by itself, protect against
// traversal of mount/bind boundaries, /proc special files, or device files. Point WithRoot
// at a directory that holds only the documents you intend to expose.
func WithRoot(dir string) Option {
	return func(o *options) {
		o.root = dir
		o.fs = nil // last-wins vs WithFS
	}
}

// WithYAMLOptions sets how [YAMLDoc] reads a YAML document, for example with [yamlutils.WithStrict].
//
// The options add to the ones of an earlier WithYAMLOptions. Other loaders ignore them.
func WithYAMLOptions(opts ...yamlutils.Option) Option {
	return func(o *options) {
		o.yamlOptions = append(o.yamlOptions, opts...)
	}
}

// WithContentNegotiation makes the remote loader negotiate the format of the document with the server.
//
// The request then sends an Accept header that asks for JSON first, then YAML (see [AcceptHeader]),
// unless [WithCustomHeaders] already sets one. The format of the document is taken from the
// Content-Type header of the response. The file extension of the URL path is only used when the
// response has no Content-Type, or a generic one such as "text/plain" or "application/octet-stream".
//
// This option changes [JSONDoc], [YAMLDoc] and [JSONReader]: they all return JSON, converting
// the document when it turns out to be YAML, whatever the loader called.
// When neither the header nor the extension tell the format, each loader falls back on its own
// format: JSON for [JSONDoc] and [JSONReader], YAML for [YAMLDoc].
//
// Without this option, the format comes from the file extension only, and local files always do so.
func WithContentNegotiation() Option {
	return func(o *options) {
		o.negotiate = true
	}
}

func optionsWithDefaults(opts []Option) options {
	const defaultTimeout = 30 * time.Second

	o := options{
		// package level defaults
		httpOptions: httpOptions{
			httpTimeout: defaultTimeout,
			client:      http.DefaultClient,
		},
	}

	for _, apply := range opts {
		apply(&o)
	}

	return o
}
