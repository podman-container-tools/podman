// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package ast

import (
	"strings"

	"github.com/go-openapi/go-yaml/token"
)

// KeyIdentity writes what a mapping key resolves to, so that two keys the
// document spelled differently come out the same where 3.2.1.1 makes them one
// key.
//
// The text a document wrote is not the identity. "[a]", "[ a ]", "[a,]" and
// '["a"]' are four spellings of one sequence holding one string, and naming a
// key by its own characters reads them as four keys. Naming it by its first
// token is worse: every sequence key becomes "[", every block scalar key "|-",
// and each collides with every other.
//
// A scalar's identity is its type and that type's canonical spelling, which is
// [token.KeyName]'s rule -- "7" and "007" are one integer and so one key, where
// "1" and "1.0" are an integer and a float and so two. A collection's is its
// kind and the identities of what it holds, in order.
//
// It reads the built node, so it can only be asked once the node is built: a
// key is a run of tokens more often than not, and the parser has none of its
// children while it is still cutting them.
//
// The empty string is no identity at all, which [Unnamed] reports. An alias
// whose anchor the parse could not fill is the case that reaches it.
func KeyIdentity(n Node) string {
	return KeyIdentityWithAnchors(n, nil)
}

// AnchorIdentity returns the identity of the node an anchor names, looked up by
// the anchor's name, and reports whether it holds one.
//
// It names an alias without reading [AliasNode.Target]. A caller that holds the
// anchors -- the parser does, and records each identity as the anchor closes --
// returns the identity in constant time, from a string it already holds.
type AnchorIdentity func(name string) (string, bool)

// KeyIdentityWithAnchors is [KeyIdentity] with an alias named from anchors
// instead of left unnamed.
//
// ⚠️ It never reads [AliasNode.Target], and neither does KeyIdentity. Following
// it expands the alias graph into the identity string, and an alias graph is
// exponential in the document's length: nine anchors each naming the one before
// it nine times is 200 bytes of YAML and 9^9 expansions, which built a **3.7 GB
// string in 9.7 seconds** before this took the target out. maxIdentityDepth is
// no guard, since the depth there is 9 and the width does the damage.
//
// So an alias costs one map lookup whatever it names. anchors may be nil, and
// then an alias contributes nothing and the key goes unnamed, which a caller
// reads with [Unnamed].
func KeyIdentityWithAnchors(n Node, anchors AnchorIdentity) string {
	if anchors == nil {
		return keyIdentity(n, nil)
	}

	return keyIdentity(n, func(alias *AliasNode) (string, bool) { return anchors(anchorName(alias)) })
}

// aliasIdentity returns the identity of the node an alias stands for, and false when the alias goes unnamed.
type aliasIdentity func(*AliasNode) (string, bool)

// keyIdentity returns the identity of n, or the empty string when n or an alias under it goes unnamed.
func keyIdentity(n Node, aliases aliasIdentity) string {
	var b strings.Builder
	if !writeKeyIdentity(&b, n, 0, aliases) {
		return ""
	}

	return b.String()
}

// Unnamed reports whether KeyIdentity gave up on a node.
func Unnamed(identity string) bool { return identity == "" }

// writeKeyIdentity appends n's identity to b, and reports whether it had one.
//
// depth bounds the descent: an alias may name a collection that holds the
// alias, and "&a [ *a ]" is a document the parser reads.
func writeKeyIdentity(b *strings.Builder, n Node, depth int, aliases aliasIdentity) bool {
	if n == nil || depth > maxIdentityDepth || b.Len() > maxIdentityBytes {
		return false
	}

	switch nn := n.(type) {
	case *MappingKeyNode:
		return writeKeyIdentity(b, nn.Value, depth, aliases)
	case *AnchorNode:
		// The anchor names the node; it does not change what the node is.
		return writeKeyIdentity(b, nn.Value, depth, aliases)
	case *AliasNode:
		// The anchor's own identity, taken when the anchor closed. Reading
		// Target instead walks the anchored subtree again, once per alias
		// naming it, which is the amplification KeyIdentityWithAnchors
		// describes.
		if aliases == nil {
			return false
		}
		identity, known := aliases(nn)
		if !known {
			return false
		}
		// Inside a collection, the identity counts towards the cap before it is copied. Otherwise each key naming one
		// long anchor would hold a copy of it. An alias that is the whole key is named whatever its length.
		if depth > 0 && b.Len()+len(identity) > maxIdentityBytes {
			return false
		}
		b.WriteString(identity)

		return true
	case *TagNode:
		return writeTaggedIdentity(b, nn, depth, aliases)
	case *SequenceNode:
		b.WriteString("seq(")
		for i, v := range nn.Values {
			if i > 0 {
				b.WriteByte(',')
			}
			if !writeKeyIdentity(b, v, depth+1, aliases) {
				return false
			}
		}
		b.WriteByte(')')

		return true
	case *MappingNode:
		return writeEntriesIdentity(b, nn.Values, depth, aliases)
	case *MappingValueNode:
		// A mapping written as one entry, which is how "{a: 1}" arrives where
		// the braces hold a single pair.
		return writeEntriesIdentity(b, []*MappingValueNode{nn}, depth, aliases)
	}

	// A scalar, named by the walk every reader of a key shares. Reading the
	// token here instead named a block scalar after its "|-" header, and a
	// "<<" the core schema leaves a string as a key of kind other.
	name, kind, named := scalarKeyNameAt(n, depth, nil)
	if !named {
		return false
	}
	writeScalarIdentity(b, CanonicalKeyName(name, kind), kind)

	return true
}

// writeEntriesIdentity writes a mapping's identity from its entries.
func writeEntriesIdentity(b *strings.Builder, entries []*MappingValueNode, depth int, aliases aliasIdentity) bool {
	b.WriteString("map(")
	for i, e := range entries {
		if i > 0 {
			b.WriteByte(',')
		}
		if e == nil || !writeKeyIdentity(b, e.Key, depth+1, aliases) {
			return false
		}
		b.WriteByte(':')
		if !writeKeyIdentity(b, e.Value, depth+1, aliases) {
			return false
		}
	}
	b.WriteByte(')')

	return true
}

// writeTaggedIdentity writes the identity of a node under a tag.
//
// A tag names the type, so it names the identity: "!!str 1" is the string and
// "1" is the integer, and the two are two keys. A tag the schema does not
// resolve leaves the node to be named by its own value.
func writeTaggedIdentity(b *strings.Builder, n *TagNode, depth int, aliases aliasIdentity) bool {
	name, kind, tagged := TaggedKeyName(n)
	if !tagged {
		// A tag the schema does not resolve, or one naming a kind -- !!seq,
		// !!map. The identity is the tagged node's own.
		return writeKeyIdentity(b, n.Value, depth, aliases)
	}
	writeScalarIdentity(b, CanonicalKeyName(name, kind), kind)

	return true
}

// writeScalarIdentity writes a scalar's kind and canonical spelling.
//
// The kind is written too, so that the string "1" and the integer 1 do not
// share an identity: 3.2.1.1 makes them two keys.
func writeScalarIdentity(b *strings.Builder, name string, kind token.KeyKind) {
	b.WriteString(kind.String())
	b.WriteByte('/')
	b.WriteString(name)
}

// maxIdentityDepth bounds the descent.
const maxIdentityDepth = 64

// maxIdentityBytes caps how long an identity may grow, and a key that reaches
// it goes unnamed.
//
// The depth bound alone does not hold: an alias graph is exponential in the
// document's *width*, not its depth. Nine anchors each naming the one before it
// nine times is 9^9 expansions from 200 bytes of YAML.
//
// A key too big to name is simply not compared, so a repeat of one goes
// unreported. That is the quiet direction and the safe one: the loud failure
// would be naming two different keys alike and refusing a valid document.
const maxIdentityBytes = 4096

// anchorName is the name an alias writes.
func anchorName(n *AliasNode) string {
	if n == nil || n.Value == nil {
		return ""
	}
	tk := n.Value.GetToken()
	if tk == nil {
		return ""
	}

	return tk.Value
}
