// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package validate

import (
	"math"
	"strconv"
	"strings"

	"github.com/go-openapi/jsonpointer"
)

// pathSegments holds a validated value's location as a chain of unescaped
// JSON pointer reference tokens. Paths share immutable parent nodes.
//
// Validators extend a location as they descend into properties and array items.
// Keeping the tokens apart until then makes it possible to produce a
// valid [RFC 6901] JSON pointer: a token is escaped when it is rendered, and
// the separator can never be confused with a token that contains one.
//
// The zero value is the location of the document root.
//
// [RFC 6901]: https://datatracker.ietf.org/doc/html/rfc6901
type pathSegments struct {
	tail *pathNode
}

type pathNode struct {
	pathToken

	parent *pathNode
}

// pathToken is one step of a location: the name of a member, or the index of an array element.
//
// An array element may also have a name. An operation addresses its parameters by index,
// but a message is more useful when it names them: the pointer uses the index, the message uses the name.
type pathToken struct {
	name string

	// position is the index of an array element plus one, or 0 for a member.
	// It is converted to a string only when the path is rendered.
	position int32

	// structural marks a token a document needs to address the value, but
	// that messages have never shown: a "properties" between a schema and one
	// of its members, say. It is part of the pointer and absent from the
	// dotted form.
	structural bool

	// cosmetic is the converse: a token messages name but that the document
	// does not address, such as a parameter too broken to be found by name in
	// the array holding it. It is part of the dotted form and absent from the
	// pointer, which then stops at the deepest node the document does contain.
	cosmetic bool
}

// indexToken returns the token of the index'th element of an array, which messages spell as name.
//
// Messages spell the index when name is empty.
func indexToken(index int, name string) pathToken {
	if index >= math.MaxInt32 {
		return pathToken{name: strconv.Itoa(index)}
	}

	return pathToken{name: name, position: int32(index) + 1} //nolint:gosec // the bound is checked above
}

// token returns the unescaped JSON pointer reference token.
func (t pathToken) token() string {
	if t.position == 0 {
		return t.name
	}

	return strconv.Itoa(int(t.position) - 1)
}

// readable renders a token the way a message should spell it.
func (t pathToken) readable() string {
	if t.name != "" {
		return t.name
	}

	return t.token()
}

// isIndex returns true if a token addresses an array element, or a member with a number for a name.
func (t pathToken) isIndex() bool {
	return t.position > 0 || isIndexToken(t.name)
}

// newPathSegments builds a location from a list of unescaped tokens.
func newPathSegments(tokens ...string) pathSegments {
	return rootPath().children(tokens...)
}

// rootPath is the location of the document root.
func rootPath() pathSegments { return pathSegments{} }

// String implements [fmt.Stringer] with the legacy dotted notation, so that a
// location interpolated into a message reads as it always has.
func (p pathSegments) String() string { return p.dotted() }

// child returns the location of a named member of the value at p.
//
// Sibling paths share their parent and have independent final tokens.
func (p pathSegments) child(token string) pathSegments {
	return p.appendToken(pathToken{name: token})
}

// itemAs returns the location of the index'th element of the array at p,
// which messages should spell as name instead.
func (p pathSegments) itemAs(index int, name string) pathSegments {
	return p.appendToken(indexToken(index, name))
}

// structuralChild returns the location of a member a document addresses but
// messages do not name.
func (p pathSegments) structuralChild(token string) pathSegments {
	return p.appendToken(pathToken{name: token, structural: true})
}

// cosmeticChild returns a location that messages spell as a member named token,
// while the pointer stays on p.
func (p pathSegments) cosmeticChild(token string) pathSegments {
	return p.appendToken(pathToken{name: token, cosmetic: true})
}

func (p pathSegments) appendToken(token pathToken) pathSegments {
	return pathSegments{tail: &pathNode{pathToken: p.inherit(token), parent: p.tail}}
}

// inherit passes down what a parent token says about addressability: nothing
// below a token the document does not address is addressable either, so the
// pointer has to stop at the same place.
func (p pathSegments) inherit(token pathToken) pathToken {
	if p.tail != nil && p.tail.cosmetic {
		token.cosmetic = true
	}

	return token
}

// children returns the location of a chain of named members below p.
func (p pathSegments) children(tokens ...string) pathSegments {
	nodes := make([]pathNode, len(tokens))
	for i, token := range tokens {
		nodes[i] = pathNode{
			parent:    p.tail,
			pathToken: p.inherit(pathToken{name: token}),
		}
		p.tail = &nodes[i]
	}

	return p
}

// item returns the location of the index'th element of the array at p.
func (p pathSegments) item(index int) pathSegments {
	return p.appendToken(indexToken(index, ""))
}

// isEmpty tells if p locates the document root.
func (p pathSegments) isEmpty() bool { return p.tail == nil }

// len counts the tokens of p. It walks the whole path.
func (p pathSegments) len() int {
	count := 0
	for n := p.tail; n != nil; n = n.parent {
		count++
	}

	return count
}

// last returns the trailing meaningful token, or an empty string at the
// document root.
//
// Structural tokens are skipped: they say how a document addresses the value,
// not what the value is, and the callers here are asking the latter.
func (p pathSegments) last() string {
	if token, ok := p.meaningfulAt(0); ok {
		return token
	}

	return ""
}

// beforeLast returns the meaningful token before the trailing one, or an empty
// string when p holds fewer than two of them.
func (p pathSegments) beforeLast() string {
	if token, ok := p.meaningfulAt(1); ok {
		return token
	}

	return ""
}

// meaningfulAt returns the nth token from the end, counting only the tokens a
// message would show.
func (p pathSegments) meaningfulAt(n int) (string, bool) {
	seen := 0
	for node := p.tail; node != nil; node = node.parent {
		if node.structural {
			continue
		}

		if seen == n {
			return node.token(), true
		}

		seen++
	}

	return "", false
}

// trimIndexes returns p without its trailing array index tokens.
//
// It answers "what is this value inside of", disregarding how deep into an
// array it sits: the items of an example are still an example.
func (p pathSegments) trimIndexes() pathSegments {
	for p.tail != nil && p.tail.isIndex() {
		p.tail = p.tail.parent
	}

	return p
}

// isIndexToken tells if a token addresses an array element rather than a member.
func isIndexToken(token string) bool {
	if token == "" {
		return false
	}

	for _, r := range token {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

// dotted renders the location in the legacy dot-separated notation, e.g.
// "definitions.Pet.friends.0.name".
//
// Tokens are emitted verbatim: a token containing a dot is indistinguishable
// from a separator. This notation is kept because it is what surfaces as the
// name of a validation error, and API consumers of go-swagger servers see it.
// Use [pathSegments.pointer] whenever the location needs to be unambiguous.
func (p pathSegments) dotted() string {
	readable := make([]string, p.len())
	start := len(readable)
	for n := p.tail; n != nil; n = n.parent {
		if n.structural {
			continue
		}
		start--
		readable[start] = n.readable()
	}

	return strings.Join(readable[start:], ".")
}

// pointer renders the location as an RFC 6901 JSON pointer, e.g.
// "/definitions/Pet/friends/0/name". The document root renders as "".
func (p pathSegments) pointer() string {
	// Cosmetic tokens always form a suffix.
	// Size the buffer for the addressable part of the path only.
	for p.tail != nil && p.tail.cosmetic {
		p.tail = p.tail.parent
	}

	// Note: if we need further performance here, we can optimize this.
	tokens := make([]string, p.len())

	// Store escaped tokens in document order and count the separators.
	size := len(tokens)
	last := len(tokens) - 1
	for n := p.tail; n != nil; n = n.parent {
		escaped := jsonpointer.Escape(n.token())
		tokens[last] = escaped
		last--
		size += len(escaped)
	}

	var w strings.Builder
	w.Grow(size)
	for _, token := range tokens {
		w.WriteByte('/')
		w.WriteString(token)
	}

	return w.String()
}
