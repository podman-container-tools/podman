// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package strfmt

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"net/url"
	"unicode/utf8"
)

// Binary represents the binary format: any sequence of octets, as the transport carries it.
//
// Binary holds the octets themselves. It never decodes base64: a value that travels as base64 text has the byte format
// ([Base64]). In a URL or an urlencoded form, the octets are percent-encoded by the transport and decoded before they
// reach a Binary; in a multipart form, they are the raw part content. To encode or decode a URL value yourself, use
// [Binary.PathEscape] and [Binary.UnescapePath] for a path segment, [Binary.QueryEscape] and [Binary.UnescapeQuery]
// for a query or form value.
//
// A JSON string can only carry valid UTF-8, so [Binary.MarshalJSON] returns an error for other octets. Use the byte
// format to send arbitrary octets in JSON.
//
// swagger:strfmt binary.
type Binary []byte

// MarshalText returns a copy of the octets.
func (b Binary) MarshalText() ([]byte, error) {
	return append([]byte(nil), b...), nil
}

// UnmarshalText copies data into b, unchanged.
func (b *Binary) UnmarshalText(data []byte) error {
	*b = append(Binary(nil), data...)

	return nil
}

// String returns the octets as a string, unchanged.
func (b Binary) String() string {
	return string(b)
}

// Bytes returns the binary bytes verbatim.
func (b Binary) Bytes() []byte {
	return []byte(b)
}

// PathEscape returns b percent-encoded for one URL path segment, as [url.PathEscape] does.
//
// Every octet outside the unreserved set is escaped, including '/'. Use [Binary.UnescapePath] to decode it.
func (b Binary) PathEscape() string {
	return url.PathEscape(string(b))
}

// QueryEscape returns b percent-encoded for a URL query or an application/x-www-form-urlencoded value, as
// [url.QueryEscape] does: a space becomes '+'. Use [Binary.UnescapeQuery] to decode it.
func (b Binary) QueryEscape() string {
	return url.QueryEscape(string(b))
}

// UnescapePath sets b from a percent-encoded path segment, as [url.PathUnescape] does. A '+' stays a '+'.
//
// It returns an error wrapping [ErrFormat] for a malformed escape such as "%zz", and leaves b unchanged.
func (b *Binary) UnescapePath(s string) error {
	v, err := url.PathUnescape(s)
	if err != nil {
		return fmt.Errorf("strfmt.Binary: %w: %w", err, ErrFormat)
	}
	*b = Binary(v)

	return nil
}

// UnescapeQuery sets b from a percent-encoded query or form value, as [url.QueryUnescape] does: a '+' becomes a space.
//
// It returns an error wrapping [ErrFormat] for a malformed escape such as "%zz", and leaves b unchanged.
func (b *Binary) UnescapeQuery(s string) error {
	v, err := url.QueryUnescape(s)
	if err != nil {
		return fmt.Errorf("strfmt.Binary: %w: %w", err, ErrFormat)
	}
	*b = Binary(v)

	return nil
}

// MarshalJSON returns b as a JSON string.
//
// It returns an error wrapping [ErrFormat] when b is not valid UTF-8: [json.Marshal] would replace such octets with
// U+FFFD.
func (b Binary) MarshalJSON() ([]byte, error) {
	if !utf8.Valid(b) {
		return nil, fmt.Errorf("strfmt.Binary is not valid UTF-8 and cannot be a JSON string, use the byte format (base64) instead: %w", ErrFormat)
	}

	return json.Marshal(string(b))
}

// UnmarshalJSON sets b from a JSON string.
func (b *Binary) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	*b = Binary(s)

	return nil
}

// Scan reads a value from a database driver: a []byte or a string, copied unchanged.
func (b *Binary) Scan(raw any) error {
	switch v := raw.(type) {
	case []byte:
		*b = append(Binary(nil), v...)
	case string:
		*b = Binary(v)
	default:
		return fmt.Errorf("cannot sql.Scan() strfmt.Binary from: %#v: %w", v, ErrFormat)
	}

	return nil
}

// Value returns the octets as a []byte database driver value.
func (b Binary) Value() (driver.Value, error) {
	return []byte(b), nil
}

// DeepCopyInto copies the receiver and writes its value into out.
func (b *Binary) DeepCopyInto(out *Binary) {
	*out = append(Binary(nil), *b...)
}

// DeepCopy copies the receiver into a new Binary.
func (b *Binary) DeepCopy() *Binary {
	if b == nil {
		return nil
	}
	out := new(Binary)
	b.DeepCopyInto(out)

	return out
}
