// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"github.com/go-openapi/go-yaml/ast"
	"github.com/go-openapi/go-yaml/token"
)

// Option configures a [Parser]. Pass options to [New] or [ParseBytes].
type Option func(p *Parser)

// options holds the settings the [Option] arguments to [New] write.
//
// Nothing writes these after [New] or [Parser.Reset], so every document of a stream is read with the same settings.
// A document's own %YAML version and TAG handles go to the Parser's yamlVersion and tagHandles fields.
type options struct {
	// onComplete receives each node as the parser finishes it. See [WithOnComplete].
	onComplete func(ast.Node)
	// onToken receives every token the scanner cuts. See [WithTokens].
	onToken func(token.Token)

	// chunkSize is the number of tokens in one chunk of the token arena.
	chunkSize int

	// version applies to a document that names no version.
	version YAMLVersion

	// mergeKeys resolves a bare "<<" as a merge key under every version. See [WithMergeKeys].
	mergeKeys bool
	// keepComments records that [WithComments] was passed, so comments reach the tree.
	keepComments         bool
	allowDuplicateMapKey bool
	omitNodePaths        bool
	nodePaths            bool
	jsonCompatible       bool
	jsonSyntax           bool
	laxTags              bool
	laxIndent            bool

	// firstLine numbers the first line of the source, from 1. 0 stands for 1. See [WithFirstLine].
	firstLine int
}

// WithComments keeps a document's comments on the tree.
//
// Without it, the parser drops every comment as it reads the stream.
func WithComments() Option {
	return func(p *Parser) {
		p.opts.keepComments = true
	}
}

// WithAllowDuplicateMapKey lets a document repeat a mapping key.
//
// The parser records a repeated key in the Duplicates of the [ast.MappingNode] either way,
// and by default a load rejects the document with [github.com/go-openapi/go-yaml/errors.ErrDuplicateKey].
// Under this option each repeat is marked [ast.DuplicateKey.Allowed] and the load keeps one entry:
// a decoder filling a Go map keeps the last, a converter writing JSON keeps the first.
// Two keys that share a name and not a node, such as 1 and "1", are marked the same way:
// see [ast.DuplicateKey.NameOnly].
//
// The converter cannot keep the last: [github.com/go-openapi/go-yaml/codec.ToJSONTokens] hands each token to its
// caller as the parse reaches it, so the first value has gone by the time the repeat is read.
// Keeping the last would mean holding back every mapping until it closes.
func WithAllowDuplicateMapKey() Option {
	return func(p *Parser) {
		p.opts.allowDuplicateMapKey = true
	}
}

// AllowsDuplicateMapKey reports whether p runs under [WithAllowDuplicateMapKey].
//
// A [Visitor] on [Parser.Walk] that keeps one of two repeated keys itself needs it:
// [github.com/go-openapi/go-yaml/codec.ToJSONTokens] keeps an own key over a merged key of another kind that
// writes the same JSON member, where by default it returns an error.
func (p *Parser) AllowsDuplicateMapKey() bool {
	return p.opts.allowDuplicateMapKey
}

// WithOmitNodePaths stops [Parser.Parse] recording each node's path in the document.
//
// [ast.Node.GetPath] then returns "".
// [github.com/go-openapi/go-yaml/codec.CommentToMap] keys comments by those paths, so its keys are empty too.
// Use it on a large document whose paths go unread, to save the memory the paths take.
//
// [Parser.Walk] records no path unless [WithNodePaths] is passed. Where both are passed, no path is recorded.
func WithOmitNodePaths() Option {
	return func(p *Parser) {
		p.opts.omitNodePaths = true
	}
}

// WithNodePaths makes [Parser.Walk] record each node's path in the document, as [Parser.Parse] does by default,
// so [ast.Node.GetPath] answers for the nodes a [Visitor] receives.
//
// The paths are a trie of [ast.PathNode] steps, one for every key and sequence element, and the walk keeps them all
// until the parser is [Parser.Reset]: on a 3.6 MiB document they take 3.5 MiB, against 0.5 MiB for the walk itself.
// A visitor that needs only the path of the node in hand can track the keys of the collections it has open instead.
func WithNodePaths() Option {
	return func(p *Parser) {
		p.opts.nodePaths = true
	}
}

// WithOnComplete calls fn with each node as the parser finishes it.
//
// Nodes arrive in completion order: a node's children come before the node.
// WithOnComplete is experimental and may change without a deprecation.
func WithOnComplete(fn func(ast.Node)) Option {
	return func(p *Parser) {
		p.opts.onComplete = fn
	}
}

// WithTokens calls fn for every token the scanner cuts, in the order the document writes them.
//
// The tokens tile the source and the nodes do not, so a consumer that rewrites a document reads these and
// names them with the nodes [Parser.Walk] hands over.
// [github.com/go-openapi/go-yaml/transform.Walk] is the worked case: without this it scanned the source a
// second time, which was a tenth of what a transform cost.
//
// fn sees every token, including the comments a parse without [WithComments] drops, and an invalid token
// just before the parse refuses the document.
//
// The token is a copy and outlives the call: its Value and Origin are the source's own bytes, which the
// caller handed in. Nothing here points into the arena the parse recycles.
//
// ⚠️ The scanner runs ahead of the descent, so a token reaches fn before the node standing on it reaches a
// [Visitor]. The distance is what the grouping holds, which follows the document's depth and the key window
// and not its length.
func WithTokens(fn func(token.Token)) Option {
	return func(p *Parser) {
		p.opts.onToken = fn
	}
}

// WithChunkSize sets how many tokens one chunk of the token arena holds.
//
// Left unset, the parser sizes chunks from the length of the document with [tokenarena.SizeFor].
func WithChunkSize(size int) Option {
	return func(p *Parser) {
		p.opts.chunkSize = size
	}
}

// WithYAMLVersion sets the YAML version of a document that names none with a "%YAML" directive.
//
// The version decides how a plain scalar resolves.
// 1.1 reads "0100" as 64, "1_000" as 1000, "1:30" as 90 and "yes" as true, where 1.2 reads 100 and three strings.
// The default is [YAML12].
//
// A "%YAML" directive sets the version for the document it opens, and the next document goes back to v.
func WithYAMLVersion(v YAMLVersion) Option {
	return func(p *Parser) {
		p.opts.version = v
	}
}

// WithMergeKeys resolves a bare "<<" as a merge key under every YAML version.
//
// The merge key, tag:yaml.org,2002:merge, is a YAML 1.1 type.
// Under 1.2 a bare "<<" is an ordinary key spelled "<<", and only "!!merge <<" merges.
// Documents written for 1.1 tools use the bare spelling.
//
// Reading such a document under [YAML11] also changes how plain scalars resolve:
// "0100" becomes 64, "1_000" becomes 1000, "1:30" becomes 90 and "yes" becomes true.
// WithMergeKeys changes the merge key alone, and scalars still resolve under the version in force.
func WithMergeKeys() Option {
	return func(p *Parser) {
		p.opts.mergeKeys = true
	}
}

// WithJSONCompatible rejects a document that has no JSON form.
//
// The parse returns [github.com/go-openapi/go-yaml/errors.ErrNotJSON] for:
//
//   - a sequence or a mapping used as a mapping key, including through an alias such as "? *x";
//   - an infinity or a NaN, for which JSON has no number, unless a tag makes it a string: "!!str .inf" converts to ".inf";
//   - a cycle, such as "&x [ *x ]", since JSON writes a tree in full.
//
// Two keys that YAML tells apart and that write one JSON member name, such as the integer 1 and the string "1",
// are recorded in the Duplicates of the [ast.MappingNode] with JSONNameOnly set.
// The decoder rejects them with ErrNotJSON as well.
//
// Everything else converts. A non-string scalar key is quoted, so "1.5: a" is {"1.5":"a"}.
// An alias to a scalar writes what its anchor wrote, a "<<" merges the mapping it names, and a tag resolves.
//
// [github.com/go-openapi/go-yaml/codec.ToJSON] parses with this option.
// Use it to find out whether a document converts before converting it.
func WithJSONCompatible() Option {
	return func(p *Parser) {
		p.opts.jsonCompatible = true
	}
}

// WithJSONSyntax rejects a document not written as JSON (RFC 8259), with
// [github.com/go-openapi/go-yaml/errors.ErrNotJSONSyntax].
//
// JSON is almost all YAML, so the parse reads it as it reads any document, and checks each token against JSON's
// grammar as the scanner cuts it. "a: b" is YAML and is rejected, and so are a comment, an anchor, a tag, a single
// quote, a trailing ',', a YAML escape such as "\x41", a number such as "0x1F" or ".5", and a second document.
//
// The source is checked as JSON text: it may hold DEL and code points such as U+FFFF raw in a string, which a YAML
// stream may not, and no control character other than tab, line feed and carriage return.
//
// Every syntax error the parse returns under this option carries ErrNotJSONSyntax, a document that is not YAML
// either included. Errors of other kinds keep their kind: a repeated member name is still recorded in the
// [ast.MappingNode]'s Duplicates, as it is without the option.
//
// This option asks whether a document is written as JSON. [WithJSONCompatible] asks whether a YAML document has
// a JSON form. Use both to read JSON and convert it.
func WithJSONSyntax() Option {
	return func(p *Parser) {
		p.opts.jsonSyntax = true
	}
}

// WithAnchors makes anchors declared outside the stream available to its aliases.
//
// The parser resolves an alias against the anchors of its own document,
// and rejects one that names no anchor with [github.com/go-openapi/go-yaml/errors.ErrUnknownAnchor].
// Pass the [ast.DocumentNode.Anchors] of the parse that declared them.
// [github.com/go-openapi/go-yaml/codec.Decoder] does this for the files given to
// [github.com/go-openapi/go-yaml/codec.ReferenceFiles].
//
// The anchors passed here do not appear in [ast.DocumentNode.Anchors],
// and a document that declares the same name uses its own anchor.
func WithAnchors(anchors map[string]ast.Node) Option {
	return func(p *Parser) {
		p.anchors.declared = anchors
	}
}

// DeclaredAnchors returns the anchors passed with [WithAnchors], or nil when none were.
//
// The map is the caller's own and is not copied, so do not write to it while p reads a stream.
// An alias the parse resolves to one of these has its [ast.AliasNode.Target] set to the node.
// A [Visitor] on [Parser.Walk] needs it to answer such an alias:
// the walk hands over only the stream's own nodes, and a declared anchor is never one of them.
func (p *Parser) DeclaredAnchors() map[string]ast.Node {
	return p.anchors.declared
}

// WithFirstLine numbers the first line of the source n instead of 1.
//
// Use it to parse a part of a longer text: the positions of the nodes and of the errors then give the lines of that
// text. [token.Position.Offset] still counts from the start of the source.
func WithFirstLine(n int) Option {
	return func(p *Parser) {
		p.opts.firstLine = n
	}
}

// WithLaxTags keeps the text of a scalar whose tag does not apply to it, instead of rejecting the document.
//
// The parser records the policy on each [ast.TagNode], and [ast.TagNode.Resolve] applies it,
// so the decoder, the JSON converter and DecodeFromNode read a document the same way.
// By default Resolve returns an error naming the text and the tag, as for "!!int abc".
//
// Under WithLaxTags "!!int abc" reads "abc", "!!bool 7" reads "7" and "!!timestamp not-a-date" reads "not-a-date".
// The tag stays on the node, so a document read under WithLaxTags renders back with its tags.
//
// Two cases stay errors. A tag naming a kind the node is not, such as "!!seq 5", is always rejected.
// A tag the grammar has no production for, such as "!<>", is rejected by the scanner.
func WithLaxTags() Option {
	return func(p *Parser) {
		p.opts.laxTags = true
	}
}

// WithLaxIndent accepts a quoted scalar or a flow collection that continues on a line indented no further than the
// node holding it, as libyaml (go.yaml.in/yaml/v3, gopkg.in/yaml.v2) does.
//
// YAML 1.2 asks every further line of a quoted scalar, and of a flow collection in a block, to be indented past the
// key or the "-" that holds it. Documents written for libyaml do not always follow the rule:
//
//	description: "a value continued
//	on the next line"
//	schema: {
//	  type: string
//	}
//
// The quotes and the brackets still delimit these constructs, so the option changes no value. Plain scalars keep the
// rule, since their indentation is what ends them, and a document marker inside a quoted scalar is still rejected.
func WithLaxIndent() Option {
	return func(p *Parser) {
		p.opts.laxIndent = true
	}
}
