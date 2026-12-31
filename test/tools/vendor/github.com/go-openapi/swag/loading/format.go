// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loading

import (
	"mime"
	"net/url"
	"strings"
)

// AcceptHeader is the Accept header sent by the remote loader when [WithContentNegotiation] is set.
//
// It asks for JSON first, then YAML, and accepts any other media type last: many servers
// (e.g. raw.githubusercontent.com) serve documents as "text/plain".
const AcceptHeader = "application/json, application/yaml;q=0.9, application/x-yaml;q=0.8, text/yaml;q=0.8, */*;q=0.1"

// Format is the serialization format of a document.
type Format uint8

const (
	// FormatUnknown tells that the format could not be detected.
	FormatUnknown Format = iota
	// FormatJSON is the JSON format.
	FormatJSON
	// FormatYAML is the YAML format.
	FormatYAML
)

// String returns "json", "yaml" or "unknown".
func (f Format) String() string {
	switch f {
	case FormatJSON:
		return "json"
	case FormatYAML:
		return "yaml"
	case FormatUnknown:
		return "unknown"
	default:
		return "unknown"
	}
}

// FormatFromContentType returns the format of a document from a Content-Type header value.
//
// JSON media types are "application/json", "text/json" and any type with the "+json" suffix
// (e.g. "application/openapi+json", "application/vnd.oai.openapi+json").
//
// YAML media types are "application/yaml" (RFC 9512), "application/x-yaml", "text/yaml",
// "text/x-yaml", "application/vnd.oai.openapi" and any type with the "+yaml" suffix.
//
// Any other media type, such as "text/plain", returns [FormatUnknown].
func FormatFromContentType(contentType string) Format {
	if contentType == "" {
		return FormatUnknown
	}

	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return FormatUnknown
	}

	switch mediaType {
	case "application/json", "text/json", "application/x-json":
		return FormatJSON
	case "application/yaml", "application/x-yaml", "text/yaml", "text/x-yaml",
		"application/vnd.oai.openapi": // registered by the OpenAPI initiative for YAML
		return FormatYAML
	}

	switch {
	case strings.HasSuffix(mediaType, "+json"):
		return FormatJSON
	case strings.HasSuffix(mediaType, "+yaml"):
		return FormatYAML
	default:
		return FormatUnknown
	}
}

// FormatFromPath returns the format of a document from the file extension of a path or URL,
// using [JSONMatcher] and [YAMLMatcher].
//
// The query and fragment of an http or https URL are ignored, so "https://host/spec.yaml?raw=true"
// is YAML.
func FormatFromPath(pth string) Format {
	if hasHTTPScheme(pth) {
		if u, err := url.Parse(pth); err == nil {
			pth = u.Path
		}
	}

	switch {
	case YAMLMatcher(pth):
		return FormatYAML
	case JSONMatcher(pth):
		return FormatJSON
	default:
		return FormatUnknown
	}
}

// detectFormat returns the format of the document loaded from pth.
//
// With content negotiation, the Content-Type of the response comes first, and the extension of the path last.
// Without it, only the extension counts. When neither tells the format, it returns fallback.
func (o options) detectFormat(pth, contentType string, fallback Format) Format {
	if o.negotiate {
		if f := FormatFromContentType(contentType); f != FormatUnknown {
			return f
		}
	}

	if f := FormatFromPath(pth); f != FormatUnknown {
		return f
	}

	return fallback
}
