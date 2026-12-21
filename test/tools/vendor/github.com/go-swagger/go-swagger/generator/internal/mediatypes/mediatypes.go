// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package mediatypes

import (
	"regexp"
	"strings"
)

// JSON is the serializer name of JSON media types.
const JSON = "json"

const multipartForm = "multipartform"

type matcher struct {
	rex  *regexp.Regexp
	name string
}

// matchers map media types to serializer names. The first match wins.
var matchers = []matcher{
	{rex: regexp.MustCompile("application/.*json"), name: JSON},
	{rex: regexp.MustCompile("application/.*yaml"), name: "yaml"},
	{rex: regexp.MustCompile("application/.*protobuf"), name: "protobuf"},
	{rex: regexp.MustCompile("application/.*capnproto"), name: "capnproto"},
	{rex: regexp.MustCompile("application/.*thrift"), name: "thrift"},
	{rex: regexp.MustCompile("(?:application|text)/.*xml"), name: "xml"},
	{rex: regexp.MustCompile("text/.*markdown"), name: "markdown"},
	{rex: regexp.MustCompile("text/.*html"), name: "html"},
	{rex: regexp.MustCompile("text/.*csv"), name: "csv"},
	{rex: regexp.MustCompile("text/.*tsv"), name: "tsv"},
	{rex: regexp.MustCompile("text/.*javascript"), name: "js"},
	{rex: regexp.MustCompile("text/.*css"), name: "css"},
	{rex: regexp.MustCompile("text/.*plain"), name: "txt"},
	{rex: regexp.MustCompile("application/.*octet-stream"), name: "bin"},
	{rex: regexp.MustCompile("application/.*tar"), name: "tar"},
	{rex: regexp.MustCompile("application/.*gzip"), name: "gzip"},
	{rex: regexp.MustCompile("application/.*gz"), name: "gzip"},
	{rex: regexp.MustCompile("application/.*raw-stream"), name: "bin"},
	{rex: regexp.MustCompile("application/x-www-form-urlencoded"), name: "urlform"},
	{rex: regexp.MustCompile("application/javascript"), name: "txt"},
	{rex: regexp.MustCompile("multipart/form-data"), name: multipartForm},
	{rex: regexp.MustCompile("image/.*"), name: "bin"},
	{rex: regexp.MustCompile("audio/.*"), name: "bin"},
	{rex: regexp.MustCompile("application/pdf"), name: "bin"},
}

var knownProducers = map[string]string{
	JSON:          "runtime.JSONProducer()",
	"yaml":        "yamlpc.YAMLProducer()",
	"xml":         "runtime.XMLProducer()",
	"txt":         "runtime.TextProducer()",
	"bin":         "runtime.ByteStreamProducer()",
	"csv":         "runtime.CSVProducer()",
	"urlform":     "runtime.DiscardProducer",
	multipartForm: "runtime.DiscardProducer",
}

var knownConsumers = map[string]string{
	JSON:          "runtime.JSONConsumer()",
	"yaml":        "yamlpc.YAMLConsumer()",
	"xml":         "runtime.XMLConsumer()",
	"txt":         "runtime.TextConsumer()",
	"bin":         "runtime.ByteStreamConsumer()",
	"csv":         "runtime.CSVConsumer()",
	"urlform":     "runtime.ByteStreamConsumer()",
	multipartForm: "runtime.ByteStreamConsumer()",
}

// textOnly lists the serializers whose runtime consumers fill only a string, a byte stream or an
// [encoding.TextUnmarshaler]. CSV is not one of them: [runtime.CSVConsumer] fills a [][]string.
var textOnly = map[string]bool{
	"txt":         true,
	"html":        true,
	"markdown":    true,
	"js":          true,
	"css":         true,
	"bin":         true,
	"tar":         true,
	"gzip":        true,
	"urlform":     true,
	multipartForm: true,
}

// IsTextOnly reports whether mediaType is a well-known media type whose runtime consumer cannot decode an
// object, an array or a map, such as text/plain or application/octet-stream.
//
// It returns false for an unknown media type, which may have a custom consumer.
func IsTextOnly(mediaType string) bool {
	name, ok := Name(mediaType)

	return ok && textOnly[name]
}

// Name returns the serializer name of a well-known media type, such as "json" or "yaml".
//
// It returns false when mediaType matches no known serializer.
func Name(mediaType string) (string, bool) {
	for _, m := range matchers {
		if m.rex.MatchString(mediaType) {
			return m.name, true
		}
	}

	return "", false
}

// Consumer returns the Go expression that builds the runtime consumer for a serializer name.
func Consumer(name string) (string, bool) {
	c, ok := knownConsumers[name]

	return c, ok
}

// Producer returns the Go expression that builds the runtime producer for a serializer name.
func Producer(name string) (string, bool) {
	p, ok := knownProducers[name]

	return p, ok
}

// Import returns the alias and the path of the package that a [Consumer] or [Producer] expression needs.
//
// The generated code needs these imports written out: the formatter never adds one.
func Import(implementation string) (alias, path string, ok bool) {
	switch {
	case strings.HasPrefix(implementation, "yamlpc."):
		return "yamlpc", "github.com/go-openapi/runtime/yamlpc", true
	case strings.HasPrefix(implementation, "runtime."):
		return "runtime", "github.com/go-openapi/runtime", true
	default:
		return "", "", false
	}
}

const mimeParamParts = 2

// MIME returns the MIME type of a media type, without its parameters.
func MIME(mediaType string) string {
	return strings.SplitN(mediaType, ";", mimeParamParts)[0]
}

// Parameters returns the parameters of a media type: the text after the first ";", or "" when there is none.
func Parameters(mediaType string) string {
	parts := strings.SplitN(mediaType, ";", mimeParamParts)
	if len(parts) < mimeParamParts {
		return ""
	}

	return parts[1]
}
