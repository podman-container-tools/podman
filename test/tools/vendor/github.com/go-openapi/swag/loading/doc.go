// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package loading provides tools to load a file from http or from a local file system.
//
// # Loading
//
// [LoadFromFileOrHTTP] reads a whole document in memory. [ReaderFromFileOrHTTP] opens it as a
// stream instead, e.g. for a [encoding/json.Decoder].
//
// [JSONDoc] and [YAMLDoc] load a document as JSON, converting YAML. [JSONReader] does the same as a stream.
//
// # Chains of loaders
//
// [LoaderChain] tries a list of [DocLoader], each selected by a [DocMatcher] such as [YAMLMatcher].
// [LoaderWithOptions] binds options to a loader.
//
// # Formats
//
// By default, the format of a document (JSON or YAML) comes from its file extension.
// Use [WithContentNegotiation] to ask a remote server for JSON or YAML, and to take the format
// from the Content-Type header of its response.
//
// # Security
//
// By default, the local loader reads any path the process can access, including absolute
// paths and "file://" URIs (for example "file:///etc/passwd"). Applications that pass
// untrusted input to [LoadFromFileOrHTTP], [JSONDoc] (or to downstream consumers such as
// go-openapi/loads) must confine local loading to a trusted directory.
//
// Use [WithRoot] to do so: it resolves every requested path relative to a chosen directory
// and rejects anything that escapes it, including via symlink. It is built on [os.Root]
// and is therefore safer than passing an [os.DirFS] to [WithFS], which does not block
// symlink escapes.
//
// Remote loading uses a standard [net/http] client.
// By default it follows redirects and performs no destination filtering — exactly like [net/http.DefaultClient].
//
// A caller-controlled URL may therefore reach internal services or cloud metadata endpoints
// (server-side request forgery).
//
// This package does not, and should not, embed a network policy:
// when the URL may derive from untrusted input, supply a restricted client with
// [WithHTTPClient] whose transport rejects unwanted destinations at dial time — which also
// covers redirects and DNS rebinding.
// See the example on [LoadFromFileOrHTTP].
package loading
