// SPDX-FileCopyrightText: Copyright 2026 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package codec

import (
	"bytes"
	"fmt"
	"iter"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/go-openapi/go-yaml/ast"
	"github.com/go-openapi/go-yaml/codec/internal/astutils"
	"github.com/go-openapi/go-yaml/codec/internal/codecutils"
	yamlerrors "github.com/go-openapi/go-yaml/errors"
	"github.com/go-openapi/go-yaml/internal/limits"
	"github.com/go-openapi/go-yaml/internal/merges"
	"github.com/go-openapi/go-yaml/internal/nocopy"
	"github.com/go-openapi/go-yaml/internal/parserpool"
	"github.com/go-openapi/go-yaml/parser"
	"github.com/go-openapi/go-yaml/token"
)

// JSONTokenKind gives the kind of a [JSONToken].
//
// A JSON document is made of nine kinds of token once its separators are left out. They are enough for a reader that
// colors by kind, indexes by key or records positions. No YAML feature reaches the tokens: no tags, anchors, styles
// or comments.
type JSONTokenKind uint8

const (
	// JSONInvalid is the zero value. No token handed over has this kind.
	JSONInvalid JSONTokenKind = iota
	// JSONObjectStart opens a mapping: "{".
	JSONObjectStart
	// JSONObjectEnd closes a mapping: "}".
	JSONObjectEnd
	// JSONArrayStart opens a sequence: "[".
	JSONArrayStart
	// JSONArrayEnd closes a sequence: "]".
	JSONArrayEnd
	// JSONKey holds a mapping key, as the string that names a JSON member.
	JSONKey
	// JSONString holds a string value, decoded.
	JSONString
	// JSONNumber holds a number value, as the digits JSON writes it with.
	JSONNumber
	// JSONBool holds true or false, in [JSONToken.Bool].
	JSONBool
	// JSONNull stands for null.
	JSONNull
)

// String returns the bracket a collection token writes, such as "{", or the name of any other kind, such as "key"
// or "number". It returns "invalid" for [JSONInvalid].
func (k JSONTokenKind) String() string {
	switch k {
	case JSONObjectStart:
		return "{"
	case JSONObjectEnd:
		return "}"
	case JSONArrayStart:
		return "["
	case JSONArrayEnd:
		return "]"
	case JSONKey:
		return "key"
	case JSONString:
		return "string"
	case JSONNumber:
		return "number"
	case JSONBool:
		return "bool"
	case JSONNull:
		return "null"
	default:
		return "invalid"
	}
}

// JSONToken is one token of the JSON that holds the same values as a YAML document.
//
// Value holds the text of a key, a string or a number, and is empty for the other kinds. A number keeps its digits
// instead of a parsed float, so a value that JSON can carry whole is not rounded. Bool holds true or false, and counts
// only when Kind is [JSONBool].
//
// A token's Value stays valid as long as the source does: the scanner returns either a window into the document or a
// string of its own, never a view of a buffer it reuses. The nodes of a walk, by contrast, are valid only until Leave
// returns.
//
// No token stands for a "," or a ":". An object is a [JSONObjectStart], its
// members as a [JSONKey] and a value each, then a [JSONObjectEnd].
type JSONToken struct {
	// Value is the text of a key, a string or a number, and empty otherwise.
	Value string
	// At gives the position of the token's first byte in the source. Offset is a
	// 0-based byte index, so src[At.Offset():] begins at the token, and Line
	// and Column count from 1 with Column counting characters.
	//
	// A block collection writes no "}" or "]", so its closer takes the position just past the last byte the
	// collection encloses.
	At token.Position
	// Kind gives the kind of the token.
	Kind JSONTokenKind
	// Bool is the value of a [JSONBool].
	Bool bool
}

// JSONTokens converts a YAML document to JSON tokens, and tracks the position of the conversion while it reads.
//
// Build one with [ToJSONTokens] and range over [JSONTokens.Tokens]. [JSONTokens.Depth] and [JSONTokens.Path] describe
// the token the range is on, and [JSONTokens.Err] returns the error that stopped it.
type JSONTokens struct {
	src  []byte
	opts []parser.Option
	err  error

	// budget caps the number of tokens one document may make. A value of 0 sets no cap.
	// A later document of the stream is converted and dropped, and its tokens count against the cap too.
	// An alias writes again everything its anchor names, so a document a few hundred bytes long can name
	// more values than memory holds.
	budget int
	// bounded caps the values and the text written for aliases over the whole stream, as [ToJSON] needs: it has no
	// caller to stop the range. See limits.Values and limits.Text.
	bounded bool
	// oneDocument makes a stream of more than one document an error, instead of converting only its first.
	oneDocument bool

	// depth counts the objects and arrays open around the current token.
	// A closing token has the depth it returns to.
	depth int
	// frames holds one jsonPathFrame per open collection. Together they give the path to the current token.
	frames []jsonPathFrame
}

// Budget caps the number of tokens one document may hand over, and returns the receiver so that the call fits in the
// range statement.
//
// Each alias hands over everything its anchor names again, so a document of a few hundred bytes can name more values
// than memory holds. The depth limit and the size of a scalar do not bound that, and Budget does. Set it for input you
// did not write.
//
// The token past the budget stops the conversion with an error matching
// [github.com/go-openapi/go-yaml/errors.ErrNotJSON], at that token's position.
// The decoder and [ToJSON] bound aliases differently, with ErrExcessiveAliasing, and the two do not match.
//
// A budget of 0, which is the default, does not bound it.
func (s *JSONTokens) Budget(tokens int) *JSONTokens {
	s.budget = tokens

	return s
}

// OneDocument makes a stream of more than one document an error, and returns the receiver so that the call fits in
// the range statement.
//
// Without it, the conversion hands over the first document of a stream, as [Unmarshal] decodes the first, and reads
// the others without handing them over. Use OneDocument when you build one JSON value, so that a second document is an
// error and not silently dropped.
//
// A "%YAML" or "%TAG" line does not count as a document of its own.
func (s *JSONTokens) OneDocument() *JSONTokens {
	s.oneDocument = true

	return s
}

// Err returns the error that stopped the conversion, or nil.
//
// A range over [JSONTokens.Tokens] ends without a sign on an error, as a lexer does, so call Err after the loop.
func (s *JSONTokens) Err() error { return s.err }

// Depth counts the objects and arrays open around the token just handed over.
//
// An opening [JSONObjectStart] or [JSONArrayStart] counts the collection it opens.
// A root scalar is at depth 0. A root object's opener, its keys and its values are at 1,
// and a collection nested in it is at 2 from its opener on.
//
// A closing [JSONObjectEnd] or [JSONArrayEnd] has the depth it returns to, not the depth it closes,
// so the opener and the closer of one collection have different depths.
func (s *JSONTokens) Depth() int { return s.depth }

// Path returns the RFC 6901 JSON pointer to the token just handed over.
//
// A key and its value share one pointer, the pointer of the member. The document's outermost value has the pointer "".
// Path builds the pointer from the open collections when it is called, so the conversion keeps no pointer between
// calls.
func (s *JSONTokens) Path() string { return string(s.AppendPath(nil)) }

// AppendPath appends [JSONTokens.Path] to dst and returns the result, so that a caller can reuse one buffer.
func (s *JSONTokens) AppendPath(dst []byte) []byte {
	for _, f := range s.frames {
		if !f.named {
			continue
		}
		dst = append(dst, '/')
		if f.array {
			dst = strconv.AppendInt(dst, int64(f.index), 10)

			continue
		}
		dst = codecutils.AppendPointerToken(dst, f.key)
	}

	return dst
}

// Tokens iterates the tokens of the first document, in the order JSON writes them, and stops at the first error.
//
// Breaking out of the range stops the parse. [JSONTokens.Depth] and [JSONTokens.Path] describe the token the loop body
// is running on, so call them inside the loop.
func (s *JSONTokens) Tokens() iter.Seq[JSONToken] {
	return func(yield func(JSONToken) bool) {
		s.err = nil
		s.depth = 0
		s.frames = s.frames[:0]

		t := &jsonTokener{state: s, yield: yield, peek: -1}
		opts := append(append([]parser.Option{}, s.opts...),
			parser.WithOmitNodePaths(), parser.WithJSONCompatible())

		p := parserpool.Take(opts...)
		t.allowRepeats = p.AllowsDuplicateMapKey()
		if _, err := p.Walk(s.src, t); err != nil && s.err == nil {
			s.err = err
		}
		if s.err == nil {
			// A token's Value is a slice of src or a string of its own, never the parser's memory. A range that
			// breaks early ends the walk without an error, and returns the parser too.
			parserpool.Put(p, s.src)
		}
		if s.err == nil && !t.stopped && t.handed == 0 {
			// The first document holds no node. The stream is empty, or the document
			// has nothing between its markers. Both read as a null, as they do
			// through [ToJSON]. The null takes the position of the start of the
			// source, because a document that wrote nothing has no other position.
			// Every token of a stream then carries a position.
			//
			// The walk may have ended in a later document, and emit hands nothing
			// over from a later document. This null belongs to the first, so ended
			// is reset first.
			t.ended = false
			t.emit(JSONToken{Kind: JSONNull, At: token.Position{Line: 1, Column: 1}})
		}
		if s.err != nil {
			// The parser attaches the source to its own errors. The conversion's errors, such as a name-only pair
			// or the budget, learn it here, so they print the lines around their position too.
			s.err = yamlerrors.WithSource(s.err, yamlerrors.Source{Text: nocopy.String(s.src), FirstLine: 1})
		}
	}
}

// jsonPathFrame records one collection on the path to the current token. It holds the key of the member being
// read, or the index of the element.
//
// named reports whether the frame has a key or an index yet. A collection's opening token takes the collection's
// own pointer, not the pointer of one of its members. An unnamed frame therefore writes no segment: "{" at the root
// has the pointer "" and the "[" of "tags" has "/tags".
type jsonPathFrame struct {
	key   string
	index int
	array bool
	named bool
	// wantsKey reports whether an object frame expects a member name next.
	// An object alternates key and value, but the parse can hand over two values for one entry:
	// it reads "&!" as an anchor and a second node. wellFormed checks the alternation for that reason.
	wantsKey bool
}

// jsonTokener hands a document over as JSON tokens while the walk reaches each part of it.
//
// Its memory grows with the document's shape, not its length. It holds the collections still open, the key pending in
// each, and the tokens brought in by each "<<". A mapping's own key takes precedence over a merged one, so
// closeMapping applies the merge when the mapping closes, reading the mapping's own keys through
// parser.Closing.HoldsKey. The merge is the one part of the conversion that cannot be handed over as it goes.
type jsonTokener struct {
	state *JSONTokens
	yield func(JSONToken) bool

	// written records the keys written to the mappings open in maps, with their kind and position. Each frame owns
	// the records from its keyBase, and closeMapping drops them. See mergeClash.
	written []keyRecord
	// allowRepeats records that the parse runs under parser.WithAllowDuplicateMapKey.
	allowRepeats bool

	// stopped records that the range body asked to stop, or that the conversion failed.
	stopped bool
	// count counts the tokens handed over so far, against JSONTokens.budget.
	// handed counts those of them that reached the range body instead of a collected run.
	count  int
	handed int
	// built counts the values written for an alias over the whole stream, when JSONTokens.bounded is set. Unlike
	// count, it includes the tokens that are never handed over, and not the keys nor the closing brackets.
	built int
	// text counts the bytes of the keys and the scalars written for an alias, as built counts the values.
	text aliasText
	// outermost is the token of the alias being written out, the first of expanding, for the error past the budget.
	outermost *token.Token
	// merged counts the entries read by "<<" keys over the whole stream, and meter measures them. A chain of merges
	// multiplies them without making a token, so JSONTokens.budget does not bound them. See limits.Merges.
	merged int
	meter  *astutils.AliasMeter

	// firstDoc holds the index of the document to convert. A "%YAML" or "%TAG" line is a document of its own
	// in the File's Docs, ahead of the one it applies to. The document to convert is therefore the first one past
	// the directives.
	// ended records that the walk is outside firstDoc. rooted records that a root value has opened.
	// extraRoot holds a second root value until it hands something over.
	firstDoc int
	ended    bool
	// doc holds the index of the document the walk is in. count restarts at 0 when doc changes.
	doc       int
	rooted    bool
	extraRoot ast.Node

	// maps holds the open mappings, innermost last.
	maps []tokenMapFrame
	// tags holds the open tags, innermost last.
	tags []tokenTagMark
	// buffer collects the tokens while a "<<" value is read, and is nil otherwise.
	buffer *[]JSONToken
	// expanding names the anchors being written out again.
	// aliasTarget rejects an alias that reaches back into its own anchor, instead of following it.
	expanding []string
	// inPlace holds the "<<" sources written in place whose tokens are being collected, innermost last. A source can
	// merge in turn, as in "<<: {<<: {x: 1}, y: 2}", so the sources nest.
	inPlace []inPlaceSource
	// keys holds the wrappers that a mapping key opened with, innermost last.
	// The walk hands over a "?", an anchor and a tag before it parses the node under them,
	// so closeKey names the key when its wrapper closes.
	keys []tokenKeyMark
	// lastAt holds the position of the token handed over most recently. closeAt places a block collection's
	// closer there: a block has no "}" or "]" of its own, so the closer goes at the end of what it encloses.
	lastAt token.Position
	// lastEndFrom holds the start of the token whose text reaches furthest into the source, and lastEndOffset
	// the offset just past that text. closeAt places a block collection's closer there.
	lastEndFrom   token.Position
	lastEndOffset int
	// omaps holds the "!!omap" nodes being handed over, innermost last.
	// checkOrderedMap checks each token against the shape the tag names.
	omaps []omapMark
	// peek indexes the tag in tags whose first token decides whether it holds a scalar or a collection.
	// It is -1 when no tag waits on that token.
	peek int
	// keptMerge records that a "<<" value under a tag or an anchor is being read whole, at keptMergeDepth.
	// Its Leave hands it to mergeFromTree. See collectMerge.
	keptMerge      bool
	keptMergeDepth int
	// suppress counts the open wrappers whose content is not handed over on its own. A key gives one token
	// whatever it holds. A tag naming a scalar type sets its node's value whatever the node wrote.
	suppress int
}

func (t *jsonTokener) Enter(node ast.Node, at parser.Cursor) error {
	if t.stopped {
		return t.halted()
	}

	t.reachNode(node)

	if _, isDirective := node.(*ast.DirectiveNode); isDirective && at.IsRoot() {
		// A "%YAML" or "%TAG" line opens a document of its own, ahead of the
		// one it applies to. It holds no value, so the document to convert is
		// the next one. The move happens only while nothing has been handed
		// over: a directive that comes later does not open the first document.
		if doc := at.Document(); doc == t.firstDoc && t.handed == 0 {
			t.firstDoc = doc + 1
		}

		return parser.ErrSkipNode
	}

	if at.IsRoot() && at.Document() == t.firstDoc {
		// A JSON document holds one value. The walk hands over a second root
		// when the parse reads a document as two nodes. "&!" is an anchor named
		// "!" on no node: the walk hands over the anchor's null and then a null
		// of its own. Writing both gives "nullnull", which is not a document.
		if t.rooted {
			// emit rejects the second root once it hands a token over, not here.
			// A walk also opens a second root for constructs that write nothing,
			// such as a property the parse read as a node of its own. Those
			// documents hold one value and convert.
			t.extraRoot = node
		}
		t.rooted = true
	}

	// A later document of the stream is converted like the first, so that a
	// document this converter cannot read returns an error. emit hands none of
	// it over. The budget caps each document on its own, so count restarts at 0
	// for a later one.
	doc := at.Document()
	if doc != t.doc {
		t.doc, t.count = doc, 0
		if t.meter != nil {
			// The parse hands the nodes of the last document out again.
			t.meter.Reset()
		}
	}
	t.ended = doc != t.firstDoc
	if t.ended && t.state.oneDocument && doc > t.firstDoc {
		t.fail(yamlerrors.NewNotJSON("a stream of several documents has no single JSON root", node.GetToken()))

		return t.halted()
	}

	if frame := t.frame(); frame != nil && frame.mergeValue {
		return t.collectMerge(node, at)
	}

	if key, isKey := node.(ast.MapKeyNode); isKey && t.standsForAKey(at) && key.IsMergeKey() {
		// "<<" names no key of its own. closeMapping hands over the merged
		// entries at the end of the mapping, once the mapping's own keys are known.
		//
		// Asked of a key alone, as in valueBuilder.Enter: a "!!merge" TagNode
		// standing as a value is no "<<", and "a: !!merge" came out as {"a":}.
		//
		// An anchor written as the key, "&a <<: *b", is entered before the "<<" under it and left after it.
		// Setting merge on its mark stops closeKey from naming an entry when the anchor closes.
		if n := len(t.keys); n > 0 && t.keys[n-1].depth == at.Depth()-1 {
			t.keys[n-1].merge = true
		}
		if frame := t.frame(); frame != nil {
			frame.mergeValue = true
			frame.mergeSeq = -1
			frame.entries++
			// The parse also records a "<<" written twice as a repeat. Setting
			// dups here counts it, so the next entry does not take it for its own.
			if frame.node != nil {
				frame.dups = len(frame.node.Duplicates)
			}
		}

		return parser.ErrSkipNode
	}

	if at.In() == parser.KindMapping && !at.IsKey() {
		if frame := t.frame(); frame != nil && t.settleEntry(frame) {
			return t.skipped()
		}
	}

	if at.IsKey() {
		return t.enterKey(node, at)
	}

	switch n := node.(type) {
	case *ast.MappingNode:
		t.open(JSONObjectStart, astutils.NodeAt(n))
		t.pushMap(n)
	case *ast.SequenceNode:
		t.open(JSONArrayStart, astutils.NodeAt(n))
	case *ast.AnchorNode:
		// An anchor wraps the node it names, and the walk hands that node over
		// on its own. Nothing is recorded: an alias reads ast.AliasNode.Target.
	case *ast.AliasNode:
		t.emitAlias(n, at)

		return t.skipped()
	case *ast.TagNode:
		t.openTag(n, false)
	default:
		t.emitScalarNode(node, t.nodeAt(node))
	}

	return t.halted()
}

// tokenMapFrame records the state of one mapping being handed over.
type tokenMapFrame struct {
	// brought holds the names that earlier "<<" runs put into this mapping. closeMapping checks a later run
	// against them. The mapping's own keys are not here: the parse recorded them for its duplicate check, and
	// parser.Closing.HoldsKey reads them. A mapping with no "<<" records nothing at all.
	brought []string
	// sources holds the tokens of each source named by a "<<" of this mapping, in document order.
	sources []mergeRun
	// keyBase indexes the first record of this frame in jsonTokener.written.
	keyBase int
	// mergeValue marks the next node handed over as the value of a "<<".
	// collectMerge collects it instead of handing it on.
	// mergeSeq holds the depth of a sequence of merge sources, and is -1 when there is none.
	mergeValue bool
	mergeSeq   int
	// entries counts the entries read so far, "<<" included, for the cost of a "<<" naming the mapping.
	entries int

	// node holds the mapping. The parse appends to its Duplicates as it reads each key.
	// dups counts the Duplicates entries this frame has seen.
	node *ast.MappingNode
	dups int
	// pending holds the key of the entry being read until its value begins. A key under an anchor, a tag or a
	// "?" is complete before the parse has recorded whether it repeats, and a token cannot be taken back.
	pending    JSONToken
	hasPending bool
}

func (t *jsonTokener) Leave(node ast.Node, at parser.Closing) error {
	if t.stopped {
		return t.halted()
	}

	if t.keptMerge && at.Depth() == t.keptMergeDepth {
		// The walk passes nothing inside a kept node, so this Leave closes the "<<" value collectMerge kept.
		t.keptMerge = false
		frame := t.frame()
		inSeq := frame.mergeSeq >= 0
		if !inSeq {
			frame.mergeValue = false
		}
		if t.countMerges(node, true) {
			t.mergeFromTree(node, inSeq, astutils.NodeAt(node))
		}

		return t.halted()
	}

	if t.closeKey(node, at) {
		return t.halted()
	}

	switch n := node.(type) {
	case *ast.MappingNode:
		if err := astutils.RefuseDuplicateKeys(n); err != nil {
			t.fail(err)

			return t.halted()
		}
		t.closeMapping(at, n.End)
	case *ast.SequenceNode:
		if frame := t.frame(); frame != nil && frame.mergeSeq == at.Depth() {
			frame.mergeSeq, frame.mergeValue = -1, false

			return t.halted()
		}
		t.close(JSONArrayEnd, t.closeAt(n.End))
	case *ast.TagNode:
		t.closeTag(n, at)
	}

	return t.halted()
}

// tokenKeyMark records one open mapping key: the wrapper node handed over by the walk, and its depth.
//
// ⛔ closeKey matches the depth, not the pointer. The parse reuses its node cells behind the descent, so a node
// built inside this key may have the same pointer, and matching on the pointer would close the key early. A
// wrapper's Leave has the same depth as its Enter, and key wrappers nest strictly, so the depth names exactly one
// of them.
type tokenKeyMark struct {
	node  ast.Node
	depth int
	// merge marks a wrapper on a "<<", which names no entry: "&a <<: *b".
	merge bool
}

// tokenTagMark records one open tag. at counts the tokens handed over when the tag opened.
type tokenTagMark struct {
	at int
	// key marks a tag that stands as a mapping key. Its resolved value names the entry instead of filling it.
	key bool
	// suppressed records that openTag held back the node under the tag.
	suppressed bool
	// peeking marks a tag that names a kind, not a scalar type. The node under it is held back only until its
	// first token shows which it is. A collection writes itself and the hold is dropped. A scalar token is kept
	// in held, and closeTag replaces it where the tag resolves.
	peeking bool
	held    JSONToken
	heldSet bool
}

// nodeAt returns the position of a node the walk hands over.
//
// An implicit null, as in "a:" or "- ", has no text. The parser gives its token the offset of the indicator that
// implies it, the ":" or the "-", and a column one or two past that indicator. The column then disagrees with the
// offset, and the closer after the null came out at a lower column than the null: "c:" gave null at 1:4 and "}" at
// 1:2. nodeAt recounts the column from the offset, so the null points at its indicator.
func (t *jsonTokener) nodeAt(node ast.Node) token.Position {
	at := astutils.NodeAt(node)
	tk := node.GetToken()
	if tk == nil || tk.Type != token.ImplicitNullType {
		return at
	}

	src := t.state.src
	offset := at.Offset()
	if offset >= len(src) {
		return at
	}
	start := bytes.LastIndexByte(src[:offset], '\n') + 1
	column := 1
	for _, c := range src[start:offset] {
		if utf8.RuneStart(c) {
			column++
		}
	}

	return token.At(int(at.Line), column, offset, at.IndentNum())
}

// reachNode records how far node reaches into the source. The walk does not enter the token under an alias or a
// block scalar, so reachNode reaches it here.
func (t *jsonTokener) reachNode(node ast.Node) {
	t.reach(node.GetToken())
	switch n := node.(type) {
	case *ast.AliasNode:
		// The alias's own token is the "*", and the name is the token under it.
		if n.Value != nil {
			t.reach(n.Value.GetToken())
		}
	case *ast.LiteralNode:
		// A "|" or ">" scalar's own token is its header, and the text is the token under it.
		if n.Value != nil {
			t.reach(n.Value.GetToken())
		}
	default:
	}
}

// pushMap opens the frame of a mapping being handed over. It reuses the brought slice grown by the last frame at
// that depth.
//
// A popped frame is not read again: closeMapping copies it before popping it,
// and nothing it calls opens another mapping.
func (t *jsonTokener) pushMap(n *ast.MappingNode) {
	if len(t.maps) < cap(t.maps) {
		t.maps = t.maps[:len(t.maps)+1]
		frame := &t.maps[len(t.maps)-1]
		*frame = tokenMapFrame{brought: frame.brought[:0], mergeSeq: -1, node: n, keyBase: len(t.written)}

		return
	}
	t.maps = append(t.maps, tokenMapFrame{mergeSeq: -1, node: n, keyBase: len(t.written)})
}

// settleEntry decides, when an entry's value begins, whether the entry is handed
// over, and reports whether it is dropped.
//
// settleEntry drops an entry whose key is a repeat allowed by the parse. JSON
// names a member once, and the first entry with that name is kept, as the
// encoder writes a map under SkipDuplicateMapKey. The held key is discarded and
// the walk skips the value.
func (t *jsonTokener) settleEntry(frame *tokenMapFrame) bool {
	repeat := astutils.NewAllowedRepeat(frame.node, &frame.dups)
	if !frame.hasPending {
		return false
	}
	tok := frame.pending
	frame.hasPending = false
	if repeat {
		return true
	}
	t.emit(tok)

	return false
}

// frame returns the frame of the innermost mapping being handed over, or nil outside one.
func (t *jsonTokener) frame() *tokenMapFrame {
	if len(t.maps) == 0 {
		return nil
	}

	return &t.maps[len(t.maps)-1]
}

// emit hands one token over, and moves the conversion's path and depth onto it.
func (t *jsonTokener) emit(tok JSONToken) {
	if t.stopped {
		return
	}
	if t.extraRoot != nil {
		// A JSON document holds one value. "&!" is an anchor named "!" on no
		// node: the walk hands over its null and then a null of its own, and
		// writing both gives "nullnull".
		t.fail(yamlerrors.NewNotJSON(
			"a document with two root values has no single JSON root", t.extraRoot.GetToken()))

		return
	}
	if t.state.bounded && len(t.expanding) > 0 && !t.countBuilt(tok) {
		return
	}

	if t.peek >= 0 {
		switch tok.Kind {
		case JSONObjectStart, JSONArrayStart:
			// The tags naming a kind wrap a collection, which writes itself.
			// Nothing is held back from here on. A chain of them, such as
			// "! !set" over a mapping, wraps the same collection.
			t.releasePeeked()
		default:
			if !t.tags[t.peek].heldSet {
				t.tags[t.peek].held, t.tags[t.peek].heldSet = tok, true
			}

			return
		}
	}
	if t.suppress > 0 {
		return
	}
	t.count++
	if t.state.budget > 0 && t.count > t.state.budget {
		t.fail(yamlerrors.NewNotJSON(
			fmt.Sprintf("the document hands over more than %d JSON tokens", t.state.budget),
			token.New(tok.Value, tok.Value, tok.At)))

		return
	}

	if t.buffer != nil {
		*t.buffer = append(*t.buffer, tok)

		return
	}
	if !t.checkOrderedMaps(tok) {
		return
	}

	if t.ended {
		// A later document is converted only to return its errors. None of it
		// is handed over.
		return
	}

	if !t.wellFormed(tok) {
		t.fail(yamlerrors.NewNotJSON(
			"a mapping entry holds one value, and this document reads as two", nil))

		return
	}

	t.handed++
	t.lastAt = tok.At
	t.step(tok)
	if !t.yield(tok) {
		t.stopped = true
	}
}

// countBuilt counts the value opened or held by tok, written for an alias, and reports whether the conversion goes on.
func (t *jsonTokener) countBuilt(tok JSONToken) bool {
	if !t.countText(len(tok.Value), t.outermost) {
		return false
	}
	switch tok.Kind {
	case JSONKey, JSONObjectEnd, JSONArrayEnd:
		return true
	default:
		t.built++
	}

	if budget := limits.Values(len(t.state.src)); t.built > budget {
		t.fail(yamlerrors.NewExcessiveAliasing(t.built, budget, t.outermost))

		return false
	}

	return true
}

// countText counts n bytes written for the alias at tk, and reports whether the conversion goes on.
func (t *jsonTokener) countText(n int, tk *token.Token) bool {
	if !t.state.bounded {
		return true
	}
	t.text.budget = limits.Text(len(t.state.src))
	t.text.follow(tk)
	if err := t.text.add(n); err != nil {
		t.fail(err)

		return false
	}

	return true
}

// countMerges counts the entries read by the "<<" keys under node, and by the "<<" naming node where merged is set,
// through the aliases. It reports whether the conversion goes on.
func (t *jsonTokener) countMerges(node ast.Node, merged bool) bool {
	cost := t.aliasMeter().MergeCost(node)
	read := cost.Held
	if merged {
		read = cost.Merged()
	}

	return t.countMerged(read)
}

func (t *jsonTokener) aliasMeter() *astutils.AliasMeter {
	if t.meter == nil {
		t.meter = astutils.NewAliasMeter(func(n *ast.AliasNode) ast.Node { return n.Target })
	}

	return t.meter
}

// countMerged adds read to the entries read by "<<" keys, and reports whether the conversion goes on.
func (t *jsonTokener) countMerged(read int) bool {
	t.merged = limits.Add(t.merged, read)
	if budget := limits.Merges(len(t.state.src)); t.merged > budget {
		t.fail(yamlerrors.NewExcessiveMerging(t.merged, budget, t.aliasMeter().LastAlias()))

		return false
	}

	return true
}

// omapMark records one "!!omap" being handed over, and where its tokens stand in the shape the tag names.
//
// JSON has no ordered map, so an "!!omap" goes over as the sequence of one-entry mappings it is written as. This
// follows yaml.org/type/omap.html, which loads an "!!omap" into an array of one-key hash tables where no ordered map
// type is available. A JSON object would give its members no order.
type omapMark struct {
	// node holds the tag, so closeTag can tell its own mark from an inner one.
	node ast.Node
	// depth counts the collections open inside the tagged node: 1 inside the sequence, 2 inside one of its
	// mappings. keys counts the members of the mapping being read at depth 2.
	depth, keys int
	// started records that the tagged node handed its "[" over.
	started bool
}

// checkOrderedMaps checks tok against the shape of every "!!omap" open around it, and reports whether the
// conversion goes on. It stops the conversion at the first token that breaks the shape.
func (t *jsonTokener) checkOrderedMaps(tok JSONToken) bool {
	for i := range t.omaps {
		if !t.omaps[i].accepts(tok) {
			t.fail(yamlerrors.NewSyntax("!!omap names a sequence of one-entry mappings",
				token.New(tok.Value, tok.Value, tok.At)))

			return false
		}
	}

	return true
}

// accepts moves the mark past tok, and reports whether tok fits a sequence of one-entry mappings.
//
// A "<<" in an entry is read before the entry closes, so its members count, as Decoder.orderedMapOf counts them:
// "{<<: *b}" is one entry when b holds one key.
func (m *omapMark) accepts(tok JSONToken) bool {
	opens := tok.Kind == JSONObjectStart || tok.Kind == JSONArrayStart
	closes := tok.Kind == JSONObjectEnd || tok.Kind == JSONArrayEnd

	switch m.depth {
	case 0:
		if m.started || tok.Kind != JSONArrayStart {
			return false
		}
		m.started, m.depth = true, 1
	case 1:
		switch tok.Kind {
		case JSONArrayEnd:
			m.depth = 0
		case JSONObjectStart:
			m.depth, m.keys = 2, 0
		default:
			return false
		}
	case 2:
		switch {
		case tok.Kind == JSONKey:
			m.keys++
		case tok.Kind == JSONObjectEnd:
			if m.keys != 1 {
				return false
			}
			m.depth = 1
		case opens:
			m.depth++
		}
	default:
		switch {
		case opens:
			m.depth++
		case closes:
			m.depth--
		}
	}

	return true
}

// releasePeeked stops the tags naming a kind from holding back the node under
// them, innermost first, once a collection token shows that node is a collection.
func (t *jsonTokener) releasePeeked() {
	for i := len(t.tags) - 1; i >= 0; i-- {
		if !t.tags[i].peeking || !t.tags[i].suppressed {
			break
		}
		t.tags[i].suppressed, t.tags[i].peeking = false, false
		t.suppress--
	}
	t.peek = -1
}

// step moves the path and the depth onto the token about to be handed over.
//
// A closing token gets the depth it returns to, as in a JSON lexer: step pops
// the collection before the closer is handed over.
func (t *jsonTokener) step(tok JSONToken) {
	s := t.state

	switch tok.Kind {
	case JSONObjectEnd, JSONArrayEnd:
		s.depth--
		if len(s.frames) > 0 {
			s.frames = s.frames[:len(s.frames)-1]
		}

		return
	case JSONKey:
		if n := len(s.frames); n > 0 {
			s.frames[n-1].key, s.frames[n-1].named = tok.Value, true
			s.frames[n-1].wantsKey = false
		}

		return
	default:
		// nothing to do
	}

	// Every other token fills a slot of the collection around it, whether it is
	// a scalar or a nested collection. A collection fills its slot as it opens,
	// so its content already reads at the right index. An object's new frame
	// then expects a key of its own.
	t.fillSlot()

	if tok.Kind == JSONObjectStart || tok.Kind == JSONArrayStart {
		s.depth++
		s.frames = append(s.frames, jsonPathFrame{array: tok.Kind == JSONArrayStart, wantsKey: tok.Kind == JSONObjectStart})
	}
}

// fillSlot records that the innermost collection has taken one more value. A
// sequence counts an element, and a mapping expects a key again.
func (t *jsonTokener) fillSlot() {
	s := t.state
	n := len(s.frames)
	if n == 0 {
		return
	}

	if !s.frames[n-1].array {
		s.frames[n-1].wantsKey = true

		return
	}
	if s.frames[n-1].named {
		s.frames[n-1].index++
	}
	s.frames[n-1].named = true
}

// wellFormed reports whether tok may come next in the conversion.
//
// A mapping alternates key and value. The parse hands over two values for one
// entry when it reads a construct as two nodes. ":  &!" is one entry whose value
// is an anchor named "!" on no node: the walk hands over the anchor's null and
// then a null of its own. Writing both gives {"null":null null}, which is not a
// document.
func (t *jsonTokener) wellFormed(tok JSONToken) bool {
	n := len(t.state.frames)
	if n == 0 || t.state.frames[n-1].array {
		return true
	}
	if tok.Kind == JSONObjectEnd || tok.Kind == JSONArrayEnd {
		return true
	}

	return t.state.frames[n-1].wantsKey == (tok.Kind == JSONKey)
}

// open hands a collection's opening token over.
func (t *jsonTokener) open(kind JSONTokenKind, at token.Position) {
	t.emit(JSONToken{Kind: kind, At: at})
}

// close hands a collection's closing token over.
func (t *jsonTokener) close(kind JSONTokenKind, at token.Position) {
	t.emit(JSONToken{Kind: kind, At: at})
}

// closeAt returns the position of a collection's closing token.
//
// A flow collection wrote a "}" or a "]", and the closer takes its position. A
// block collection wrote neither, so the closer takes the position just past
// the last byte it encloses: "}" closes "name: api" at 1:10. This keeps a
// document's tokens in non-decreasing order, and the closer stands at a
// position of its own. The node's own position would put the closer back at
// the collection's first token, before everything it closes.
//
// A block closer never goes before the last token handed over. reach skips a
// token with no text, so in "- :" the last byte recorded is the "-", while the
// implicit key and null stand on the ":". The closer then takes the null's
// position.
func (t *jsonTokener) closeAt(end *token.Token) token.Position {
	if end != nil {
		t.reach(end)

		return end.Position
	}
	if t.lastEndOffset > t.lastAt.Offset() {
		return t.endPosition()
	}

	return t.lastAt
}

// reach records tk as the token reaching furthest into the source, when tk was cut from the source and ends
// beyond the token recorded so far. It runs on every node, so it records offsets only, and endPosition counts.
//
// A token's extent runs on over the blanks and line breaks after its text, so the extents of a document's tokens
// leave no gap between them. reach drops those, so a block closer stands just past "1" in "a:\n  b: 1\nc: 2\n",
// and not on the line below.
func (t *jsonTokener) reach(tk *token.Token) {
	if tk == nil || !tk.FromSource() {
		return
	}
	start, end := tk.Position.Offset(), tk.EndOffset()
	if end > len(t.state.src) {
		return
	}
	for end > start && isBlank(t.state.src[end-1]) {
		end--
	}
	if end <= t.lastEndOffset || end <= start {
		return
	}

	t.lastEndFrom, t.lastEndOffset = tk.Position, end
}

// endPosition returns the position just past the text of the token reach recorded.
//
// Column counts characters, so endPosition counts the bytes that start a character,
// from the token's start on its own line, or from the last line break inside it.
func (t *jsonTokener) endPosition() token.Position {
	text := t.state.src[t.lastEndFrom.Offset():t.lastEndOffset]
	line, column := int(t.lastEndFrom.Line), int(t.lastEndFrom.Column)
	if i := bytes.LastIndexByte(text, '\n'); i >= 0 {
		line += bytes.Count(text, lineBreak)
		column = 1
		text = text[i+1:]
	}
	for _, c := range text {
		if utf8.RuneStart(c) {
			column++
		}
	}

	return token.At(line, column, t.lastEndOffset, 0)
}

// isBlank reports whether c is a space, a tab or a line break.
func isBlank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// lineBreak is the separator endPosition counts.
var lineBreak = []byte{'\n'}

// fail records the conversion's first error and stops the conversion.
func (t *jsonTokener) fail(err error) {
	if t.state.err == nil {
		t.state.err = err
	}
	t.stopped = true
}

// halted returns the error for the walk once this converter has stopped. It returns the conversion's error when
// the conversion failed, and parser.ErrStopWalk when the range body broke out of the loop. It returns nil while the
// conversion runs.
func (t *jsonTokener) halted() error {
	if t.state.err != nil {
		return t.state.err
	}
	if t.stopped {
		return parser.ErrStopWalk
	}

	return nil
}

// skipped returns parser.ErrSkipNode, so the walk skips the node's content. It returns the halted error instead when
// this converter has stopped.
func (t *jsonTokener) skipped() error {
	if err := t.halted(); err != nil {
		return err
	}

	return parser.ErrSkipNode
}

// emitKey hands a mapping key over as the string that names a JSON member.
//
// emitKey reads the key from the node the document wrote, not from its resolved
// value, so 4.0 and 4 name two members. "? [a, b]" names none: under
// WithJSONCompatible the parse rejects a collection key before emitKey sees it.
func (t *jsonTokener) emitKey(node ast.Node, at token.Position) {
	name, kind := t.keyName(node)
	t.emitKeyNamed(name, kind, at)
}

// emitKeyNamed hands over a mapping key named name.
//
// For a mapping handed over by the walk, emitKeyNamed holds the key in the
// mapping's frame until the entry's value begins. settleEntry then hands the key
// over or drops the entry.
// kind is the key's kind, which mergeClash compares with a merged key of the same name.
func (t *jsonTokener) emitKeyNamed(name string, kind token.KeyKind, at token.Position) {
	tok := JSONToken{Kind: JSONKey, Value: name, At: at}
	frame := t.frame()
	if frame != nil {
		frame.entries++
		t.written = append(t.written, keyRecord{name: name, kind: kind, at: at})
	}
	if frame != nil && frame.node != nil {
		frame.pending, frame.hasPending = tok, true

		return
	}
	t.emit(tok)
}

// keyName returns the string that a mapping key names its entry by.
//
// astutils.KeyText reads the node through [ast.KeyName], which walks a "?", an
// anchor and a tag down to the scalar underneath. A wrapper on no node has no
// scalar under it, and reading through it would dereference a nil. keyName
// names the entry of an empty key "null", the word JSON writes for it. The value
// converter holds the entry under the same name.
func (t *jsonTokener) keyName(node ast.Node) (string, token.KeyKind) {
	named := t.throughAlias(node)
	if named == nil {
		return keyText(node)
	}
	name, kind := keyText(named)
	if len(t.expanding) == 0 {
		// The key counts as it is handed over where an alias around it is being written out.
		t.countText(len(name), keyAlias(node).GetToken())
	}

	return name, kind
}

// keyAlias returns the alias standing as the key node, under any "?" and anchor, or node itself.
func keyAlias(node ast.Node) ast.Node {
	for {
		switch n := node.(type) {
		case *ast.MappingKeyNode:
			node = n.Value
		case *ast.AnchorNode:
			node = n.Value
		default:
			return node
		}
	}
}

// keyText returns the name of a key and its kind, [token.KeyOther] for a key [ast.KeyName] does not name.
func keyText(node ast.Node) (string, token.KeyKind) {
	if astutils.StandsOnNothing(node) {
		return "null", token.KeyNull
	}
	if name, kind := ast.KeyName(node); kind != token.KeyOther {
		return name, kind
	}

	return astutils.KeyText(node), token.KeyOther
}

// throughAlias returns the node named by an alias that stands as a key, looking
// through any "?" and anchor the key opens with. It returns nil when the key is
// not an alias.
//
// [ast.KeyName] also names an alias through [ast.AliasNode.Target], but it
// returns no name for a missing target, and never returns the node. keyName
// needs the node. It rejects a missing or cyclic target through aliasTarget,
// writes "null" for a target on no node, and passes the target to
// astutils.JSONScalarOf when KeyName gives no name.
func (t *jsonTokener) throughAlias(node ast.Node) ast.Node {
	switch n := node.(type) {
	case *ast.AliasNode:
		target, err := t.aliasTarget(n)
		if err != nil {
			t.fail(err)

			return nil
		}
		if named := t.throughAlias(target); named != nil {
			return named
		}

		return target
	case *ast.MappingKeyNode:
		return t.throughAlias(n.Value)
	case *ast.AnchorNode:
		return t.throughAlias(n.Value)
	default:
		return nil
	}
}

// emitScalarNode hands a scalar over as one token.
//
// scalarToken reads the scalar's JSON value and appendJSONToken writes it. An
// earlier version wrote the JSON text here and read it back to set the token's
// kind. The converter then parsed text it had just written: a string went
// through json.Marshal to be quoted and json.Unmarshal to be unquoted again.
func (t *jsonTokener) emitScalarNode(node ast.Node, at token.Position) {
	tok := scalarToken(node)
	tok.At = at
	t.emit(tok)
}

// closeTag hands over the value set by a tag for its node.
//
// When the tag names a kind, the node under it has been handed over already, and
// closeTag has nothing left to do. When it names a scalar type, openTag held the
// node back, and closeTag hands over the value read from the tag instead of the
// node.
func (t *jsonTokener) closeTag(n *ast.TagNode, at parser.Cursor) {
	_ = at
	mark := t.tags[len(t.tags)-1]
	t.tags = t.tags[:len(t.tags)-1]
	if mark.suppressed {
		t.suppress--
	}
	if t.peek == len(t.tags) {
		t.peek = -1
	}

	resolved, ok := t.taggedValue(n, mark.key)
	if t.stopped {
		// taggedValue reads the tag's verdict as tagReader does. It returns an
		// error for a tag naming a kind its node is not, and the held tokens
		// are dropped.
		if len(t.omaps) > 0 && t.omaps[len(t.omaps)-1].node == n {
			t.omaps = t.omaps[:len(t.omaps)-1]
		}

		return
	}

	if len(t.omaps) > 0 && t.omaps[len(t.omaps)-1].node == n {
		t.closeOrderedMap(n)

		return
	}

	if mark.key {
		// keyName reads ast.TaggedKeyName, which names the key for the parser's duplicate check too: "!!float -0.0"
		// is "0.0", as "-0.0" is. The value read from the tag names only a key that function leaves unnamed.
		name, kind := t.keyName(n)
		if _, _, named := ast.TaggedKeyName(n); !named && ok {
			name = resolved.name()
		}
		t.emitKeyNamed(name, kind, t.keyAt(n.Value, astutils.NodeAt(n)))

		return
	}

	switch {
	case ok:
		// The tag sets the value whatever its node wrote, so the held token is
		// dropped.
		resolved.At = astutils.NodeAt(n)
		t.emit(resolved)
	case mark.heldSet:
		// The tag names a kind and its node is a scalar, handed over as written.
		t.emit(mark.held)
	case mark.suppressed && t.count == mark.at:
		// The tag wraps a scalar the walk did not reach.
		tok := valueToken(astutils.JSONScalarOf(n.Value))
		tok.At = astutils.NodeAt(n)
		t.emit(tok)
	}
}

// taggedValue returns the JSON token for a tagged scalar, and reports whether the
// tag names a scalar type at all. It calls [tagReader.taggedValue] and records
// its error in this converter's error state.
func (t *jsonTokener) taggedValue(n *ast.TagNode, key bool) (JSONToken, bool) {
	w := tagReader{}
	tok, ok := w.taggedValue(n, key)
	if w.err != nil {
		t.fail(w.err)
	}

	return tok, ok
}

// aliasTarget returns the node named by an alias.
//
// Neither error fires for an alias within the stream. The parse runs under
// parser.WithJSONCompatible, which sets every Target and rejects a cycle before
// the alias is handed over. Both checks guard parser.WithAnchors, whose nodes
// come from another parse. A nil entry leaves Target nil, and a node holding a
// cycle reaches this alias again while it is being written out.
func (t *jsonTokener) aliasTarget(n *ast.AliasNode) (ast.Node, error) {
	name := astutils.AnchorName(n.Value)
	if n.Target == nil {
		return nil, yamlerrors.NewSyntax(fmt.Sprintf("could not find alias %q", name), n.GetToken())
	}
	if slices.Contains(t.expanding, name) {
		return nil, yamlerrors.NewNotJSON("a cycle cannot be written as JSON", n.GetToken())
	}

	return n.Target, nil
}

// expand records that the conversion writes out the node n names. The caller drops the last name of expanding after.
func (t *jsonTokener) expand(n *ast.AliasNode) {
	if len(t.expanding) == 0 {
		t.outermost = n.GetToken()
	}
	t.expanding = append(t.expanding, astutils.AnchorName(n.Value))
}

// emitAlias hands over again everything the alias names.
//
// The node comes from [ast.AliasNode.Target]. The parser fills it as it reads,
// and the arena keeps it for the whole document. emitAlias therefore reads the
// anchor table owned by the parser, instead of a record this converter keeps of
// what it wrote.
func (t *jsonTokener) emitAlias(n *ast.AliasNode, at parser.Cursor) {
	_ = at
	target, err := t.aliasTarget(n)
	if err != nil {
		t.fail(err)

		return
	}

	if !t.countMerges(n, false) {
		return
	}
	t.expand(n)
	t.emitTree(target, astutils.NodeAt(n))
	t.expanding = t.expanding[:len(t.expanding)-1]
}

// emitTree hands a node over from the tree instead of the walk. An alias uses it
// to write out what its anchor names.
//
// at holds the position of the alias, not of the anchor. A reader locating a
// token in the source needs the place where the document named it. The anchor's
// own tokens already carry the anchor's position.
func (t *jsonTokener) emitTree(node ast.Node, at token.Position) {
	if t.stopped || node == nil {
		return
	}

	switch n := node.(type) {
	case *ast.AnchorNode:
		t.emitTree(n.Value, at)
	case *ast.AliasNode:
		target, err := t.aliasTarget(n)
		if err != nil {
			t.fail(err)

			return
		}
		t.expand(n)
		t.emitTree(target, at)
		t.expanding = t.expanding[:len(t.expanding)-1]
	case *ast.TagNode:
		if resolved, ok := t.taggedValue(n, false); ok {
			resolved.At = at
			t.emit(resolved)

			return
		}
		if codecutils.NamesOrderedMap(n.URI) {
			// The tree path folds an "!!omap" here, and the streaming path folds
			// the tokens as they arrive. An alias reaches its target through here
			// and never opens the tag. Without this case, "a: &m !!omap [{x: 1}]"
			// with "b: *m" handed over the sequence at b and the object at a: two
			// shapes in one document, while ToJSON wrote the object for both.
			t.emitOrderedMapTree(n, at)

			return
		}
		t.emitTree(n.Value, at)
	case *ast.SequenceNode:
		t.open(JSONArrayStart, at)
		for _, v := range n.Values {
			t.emitTree(v, at)
		}
		t.close(JSONArrayEnd, at)
	case *ast.MappingNode:
		t.emitTreeMapping(n, at)
	case *ast.MappingValueNode:
		t.emitTreeMapping(ast.Mapping(n.GetToken(), false, n), at)
	default:
		t.emitScalarNode(node, at)
	}
}

// emitTreeMapping hands a mapping over from the tree: its own entries first, then
// the entries brought in by its "<<" entries. See treeEntries.
// It returns the entries it wrote.
func (t *jsonTokener) emitTreeMapping(n *ast.MappingNode, at token.Position) []treeEntry {
	entries, ok := t.treeEntries(n)
	if !ok {
		return nil
	}

	t.open(JSONObjectStart, at)
	for _, e := range entries {
		t.emit(JSONToken{Kind: JSONKey, Value: e.name, At: at})
		t.emitTree(e.value, at)
	}
	t.close(JSONObjectEnd, at)

	return entries
}

// treeEntry describes one member of an object written from the tree. It holds the member's name and the node its
// value is written from.
type treeEntry struct {
	name  string
	value ast.Node
	// kind is the kind of the entry's key, and at its token, for mergeClash.
	kind token.KeyKind
	at   *token.Token
}

// entryAt returns the position of e's key, or the zero position for a key with no token.
func entryAt(e treeEntry) token.Position {
	if e.at == nil {
		return token.Position{}
	}

	return e.at.Position
}

// keyRecord records a key written to an object: its JSON name, its kind as [ast.KeyName] gives it, and its position.
type keyRecord struct {
	name string
	kind token.KeyKind
	at   token.Position
}

// mergeClash returns an error when a key brought in by a "<<" writes the JSON member of a key the mapping holds
// already, and the two are different YAML keys: held is a 1 and merged a "1", or the reverse.
//
// The merge leaves the merged key out, as for a key of the same kind. YAML keeps both keys, and the decoders hold
// both in an any. JSON can name the member once, so the conversion would drop a value no repeat replaced.
// [errors.NewDuplicateKeyOf] rejects the same pair written as two keys of one mapping.
//
// Under [parser.WithAllowDuplicateMapKey] the held key stays and the merged key is dropped, with no error.
func (t *jsonTokener) mergeClash(held, merged keyRecord) error {
	if held.kind == merged.kind || t.allowRepeats {
		return nil
	}

	// As for two keys of one mapping, the error goes at the key written later in the source.
	first, second := held, merged
	if second.at.Offset() < first.at.Offset() {
		first, second = second, first
	}

	return yamlerrors.NewNotJSON(
		fmt.Sprintf("two keys write the JSON member %q, first defined at [%d:%d]", first.name, first.at.Line, first.at.Column),
		token.New(second.name, second.name, second.at),
	)
}

// treeEntries returns the members written from the tree for a mapping: its own entries first, then the entries
// brought in by its "<<" entries. It returns false when a "<<" names something that is not a mapping, after
// recording the error.
//
// [ast.MergeOf] reads what each entry contributes. The ast package therefore
// decides, in one place, which spellings of "<<" merge and which mappings a
// merge names. Precedence belongs to the mapping, not to the entry. An own key
// takes precedence over a merged one, and an earlier merge over a later one.
// treeEntries therefore reads the own entries first, and adds a merged key only
// when no entry holds that name yet.
func (t *jsonTokener) treeEntries(n *ast.MappingNode) ([]treeEntry, bool) {
	f := treeFold{tokener: t}
	sources, err := f.read(n, false)
	if err == nil {
		err = merges.Fold(sources, func(src ast.MapNode) ([]ast.MapNode, error) { return f.read(src, true) })
	}
	if err != nil {
		t.fail(err)

		return nil, false
	}

	return f.entries, true
}

// treeFold holds the members collected for one object, and the index of their names.
type treeFold struct {
	tokener *jsonTokener
	entries []treeEntry
	index   codecutils.NameIndex
}

func (f *treeFold) at(name string) int {
	return f.index.Index(len(f.entries), func(i int) string { return f.entries[i].name }, name)
}

// read adds to f the entries written in n under a name that f does not hold, and returns the sources n merges.
// merged is false for the mapping being written, and true for a source.
func (f *treeFold) read(n ast.MapNode, merged bool) ([]ast.MapNode, error) {
	// A mapping the walk handed over was checked for repeats as it closed. One read whole was not: collectMerge
	// keeps "<<: &a {x: 1, x: 2}" for its Leave, so the walk never entered the mapping, and ToJSON wrote {"x":1}
	// where the decoders refuse it. The check is repeated here for every mapping written from the tree.
	if node, isNode := n.(ast.Node); isNode {
		if err := astutils.RefuseDuplicateKeys(node); err != nil {
			return nil, err
		}
	}

	var sources []ast.MapNode
	for _, entry := range astutils.EntriesOf(n) {
		merge := ast.MergeOf(entry)
		if merge.Verdict != ast.NotAMerge {
			// As collectMerge does for a "<<" the walk hands over.
			if err := mergeTagError(entry.Value, func(a *ast.AliasNode) ast.Node { return a.Target }); err != nil {
				return nil, err
			}
		}
		switch merge.Verdict {
		case ast.Folds:
			sources = append(sources, merge.Sources...)
		case ast.Refused:
			// The tree names the node under the anchors, tags and aliases: "<<: *a" where a is "1" fails at the 1.
			offender := ast.Unwrap(merge.Offender)
			if offender == nil {
				offender = merge.Offender
			}

			return nil, yamlerrors.NewUnexpectedNodeType(offender.Type(), ast.MappingType, offender.GetToken())
		default:
			name, kind := f.tokener.keyName(entry.Key)
			one := treeEntry{name: name, value: entry.Value, kind: kind, at: entry.Key.GetToken()}
			at := f.at(name)
			if at < 0 {
				f.entries = append(f.entries, one)

				continue
			}
			if !merged {
				// A repeat allowed by the parse: the first entry with a name is
				// kept. A repeat the parse did not allow returned an error when
				// the mapping was first walked. The tokens parse under
				// WithJSONCompatible, which records every pair of keys that
				// write one member, so the names match the record.
				continue
			}
			first := keyRecord{name: f.entries[at].name, kind: f.entries[at].kind, at: entryAt(f.entries[at])}
			if err := f.tokener.mergeClash(first, keyRecord{name: name, kind: kind, at: entryAt(one)}); err != nil {
				return nil, err
			}
		}
	}

	return sources, nil
}

// standsForAKey reports whether the node at is a mapping key, or a node inside
// the anchor or "?" written on one: enterKey opened a mark for that wrapper and
// closeKey has not closed it. The walk marks only the outermost node of a key,
// and "&a !!merge <<" enters the tag under the anchor with IsKey false.
func (t *jsonTokener) standsForAKey(at parser.Cursor) bool {
	if at.IsKey() {
		return true
	}

	n := len(t.keys)

	return n > 0 && t.keys[n-1].depth < at.Depth()
}

// enterKey hands a mapping key over, or opens the wrapper around one.
//
// The walk hands over a "?", an anchor and a tag before it parses the node under
// them, so enterKey cannot name them. The walk enters them with nothing handed
// over on its own, and closeKey names the key when the wrapper closes. A key is
// one token whatever it holds.
func (t *jsonTokener) enterKey(node ast.Node, at parser.Cursor) error {
	switch n := node.(type) {
	case *ast.MappingKeyNode, *ast.AnchorNode:
		t.keys = append(t.keys, tokenKeyMark{node: node, depth: at.Depth()})
		t.suppress++

		return nil
	case *ast.TagNode:
		t.openTag(n, true)

		return nil
	}

	if _, aliased := node.(*ast.AliasNode); aliased {
		// An alias names the entry as the node its anchor names would, written
		// as a bare key.
		name, kind := t.wrappedKeyName(node)
		if t.countText(len(name), node.GetToken()) {
			t.emitKeyNamed(name, kind, astutils.NodeAt(node))
		}

		return t.skipped()
	}

	t.emitKey(node, astutils.NodeAt(node))

	return t.skipped()
}

// closeKey names the entry whose key is the wrapper node, and reports whether
// node was such a wrapper.
func (t *jsonTokener) closeKey(node ast.Node, at parser.Cursor) bool {
	n := len(t.keys)
	if n == 0 || t.keys[n-1].depth != at.Depth() {
		return false
	}
	mark := t.keys[n-1]
	t.keys = t.keys[:n-1]
	t.suppress--
	if mark.merge {
		return true
	}

	name, kind := t.keyName(mark.node)
	if _, anchored := mark.node.(*ast.AnchorNode); anchored {
		// The node under an anchor is read as a value, and a tag under it
		// sets the name. See wrappedKeyName.
		name, kind = t.wrappedKeyName(mark.node)
	}
	t.emitKeyNamed(name, kind, t.keyAt(mark.node, astutils.NodeAt(node)))

	return true
}

// keyAt returns the position of a key written inside a "?" or an anchor.
//
// The token carries the name spelled by the scalar underneath, so it points at
// that scalar, not at the property in front of it: "&a k: v" names the entry "k"
// and points at the k. keyAt returns the wrapper's own position when the wrapper
// is on no node.
func (t *jsonTokener) keyAt(node ast.Node, wrapper token.Position) token.Position {
	inner := t.throughWrappers(node)
	if inner == nil {
		return wrapper
	}
	tk := inner.GetToken()
	if tk == nil {
		return wrapper
	}

	return tk.Position
}

// wrappedKeyName returns the string that names the entry of a key written inside
// a "?", an anchor or an alias.
//
// A property in front of a key does not change the key's name, so the scalar
// underneath takes the canonical spelling [astutils.KeyText] gives a bare key:
//
//	1e3: x                  names the entry 1000.0
//	? 1e3                   names it 1000.0
//	!!float 1e3: x          names it 1000.0
//	&a 1e3: x               names it 1000.0
//	a: &a1 1e3 / *a1 : v    names it 1000.0
//
// A value keeps the digits the document wrote, and the name was read from the
// value: the last two rows named the entry 1e3, so one float had two names in
// one document. Only a float showed the difference, since an integer, a null and
// a boolean have no path that keeps the source text.
// [TestJSONTokensSpellAKeyAsToJSONDoes] pins every row above.
//
// A tag under the anchor sets the value, and [jsonTokener.taggedValue] reads it
// as ToJSON does: "&a !!float 1e3: x" names the entry 1000.0 and
// "&a !!timestamp 2001-12-14: x" names it 2001-12-14T00:00:00Z. Read through
// scalarToken instead, the tag was dropped and the keys were named 1000 and
// 2001-12-14.
func (t *jsonTokener) wrappedKeyName(node ast.Node) (string, token.KeyKind) {
	inner := t.throughWrappers(node)
	if inner == nil {
		return "null", token.KeyNull
	}
	if tag, isTag := inner.(*ast.TagNode); isTag {
		// ast.TaggedKeyName names the key for the parser's duplicate check too, so the JSON name and the key's
		// identity agree: "!!float -0.0" is "0.0", as "-0.0" is. Formatted from the value, it was "-0.0", and
		// "!!float -0.0" beside "0.0" was refused as a repeat under a name the JSON did not write.
		if name, kind, named := ast.TaggedKeyName(tag); named {
			return name, kind
		}
		if resolved, ok := t.taggedValue(tag, true); ok {
			return resolved.name(), token.KeyOther
		}
	}

	return keyText(inner)
}

// throughWrappers returns the node wrapped by a key's "?", anchors and aliases.
func (t *jsonTokener) throughWrappers(node ast.Node) ast.Node {
	switch n := node.(type) {
	case *ast.MappingKeyNode:
		return t.throughWrappers(n.Value)
	case *ast.AnchorNode:
		return t.throughWrappers(n.Value)
	case *ast.AliasNode:
		target, err := t.aliasTarget(n)
		if err != nil {
			t.fail(err)

			return nil
		}

		return t.throughWrappers(target)
	default:
		return node
	}
}

// openTag records a tag being read. When the tag sets the value whatever the node
// wrote, openTag holds back the node under it.
//
// A tag naming one of the eight scalar types is read from the text of its scalar,
// so "!!str 1" gives the string "1" and "!!int \"3\"" the number 3. The node under
// it hands over nothing of its own. An empty node hands over a null, which the
// tag then replaces. Every other tag, such as !!seq, !!map, !!set, !!omap, !!merge
// or one the document defines, leaves its node to hand itself over. Nothing is
// held back for a tagged collection.
func (t *jsonTokener) openTag(n *ast.TagNode, key bool) {
	scalarType := codecutils.NamesScalarType(n.URI)
	mark := tokenTagMark{at: t.count, key: key, suppressed: true, peeking: !key && !scalarType}
	t.tags = append(t.tags, mark)
	if codecutils.NamesOrderedMap(n.URI) && !key {
		// The tokens of the tagged node are held until the tag closes, and
		// rewritten there as the object the tag names. See
		// jsonTokener.releaseOrderedMap.
		t.omaps = append(t.omaps, omapMark{node: n})
	}
	t.suppress++
	if mark.peeking {
		t.peek = len(t.tags) - 1
	}
}

// isEmptyNode reports whether n, under its anchors and tags, is the empty node: a null with no text of its own, as
// "a: !!omap" leaves it, or nothing at all.
func isEmptyNode(n ast.Node) bool {
	switch nn := ast.Unwrap(n).(type) {
	case nil:
		return true
	case *ast.NullNode:
		return nn.GetToken() == nil || nn.GetToken().Type == token.ImplicitNullType
	default:
		return false
	}
}

// closeOrderedMap ends an "!!omap" whose sequence went over as written. It writes the null of a tag on the
// empty node, and returns an error for a node that never opened a sequence or that repeats a key.
func (t *jsonTokener) closeOrderedMap(n *ast.TagNode) {
	mark := t.omaps[len(t.omaps)-1]
	t.omaps = t.omaps[:len(t.omaps)-1]

	if !mark.started {
		if isEmptyNode(n.Value) {
			// "a: !!omap" tags the empty node, which every decoder reads as null, as it reads "a: !!seq" and
			// "a: !!map". The walk handed nothing over under the tag, so the null is written here.
			t.emit(JSONToken{Kind: JSONNull, At: n.GetToken().Position})

			return
		}
		at := n.GetToken()
		if n.Value != nil {
			at = n.Value.GetToken()
		}
		t.fail(yamlerrors.NewSyntax("!!omap names a sequence of one-entry mappings", at))

		return
	}

	seq, _ := ast.Unwrap(n.Value).(*ast.SequenceNode)
	if err := astutils.RefuseOrderedMapDuplicates(seq); err != nil {
		t.fail(err)
	}
}

// emitOrderedMapTree hands an "!!omap" over from the tree, for an alias that reaches one: the sequence of
// one-entry mappings it is written as. See omapMark.
//
// It checks the nodes against the shape that omapMark checks on the streaming path. An alias target is a retained
// node, so its children can be read, which a walked node's children cannot. A repeated key is read from the record
// kept by the parser on the sequence, as on the streaming path.
func (t *jsonTokener) emitOrderedMapTree(n *ast.TagNode, at token.Position) {
	if isEmptyNode(t.throughWrappers(n.Value)) {
		// As closeOrderedMap reads it: the empty node under "!!omap" is null.
		t.emit(JSONToken{Kind: JSONNull, At: at})

		return
	}
	seq, isSeq := t.throughWrappers(n.Value).(*ast.SequenceNode)
	if !isSeq {
		t.fail(astutils.NotAnOrderedMap(n.Value))

		return
	}
	// Each element holds one member once its "<<" is read, as Decoder.orderedMapOf counts it: "{<<: *b}" is one
	// entry when b holds one key.
	for _, entry := range seq.Values {
		one, isOne := t.throughWrappers(entry).(*ast.MappingNode)
		if !isOne {
			t.fail(astutils.NotAnOrderedMap(n.Value))

			return
		}
		entries, ok := t.treeEntries(one)
		if !ok {
			return
		}
		if len(entries) != 1 {
			t.fail(astutils.NotAnOrderedMap(n.Value))

			return
		}
	}
	if err := astutils.RefuseOrderedMapDuplicates(seq); err != nil {
		t.fail(err)

		return
	}

	t.open(JSONArrayStart, at)
	for _, entry := range seq.Values {
		t.emitTree(entry, at)
	}
	t.close(JSONArrayEnd, at)
}

// collectMerge reads the value of a "<<" without handing any of it over.
//
// The value is a mapping, an alias naming one, or a sequence of those, as
// [ast.MergeOf] reads it. collectMerge applies that reading one node at a time,
// because a walk hands over a mapping's entries one by one instead of the whole
// entry. closeMapping hands the merged entries over at the end of the mapping,
// once the mapping's own keys are known. An own key takes precedence over a
// merged one whatever their order in the document.
func (t *jsonTokener) collectMerge(node ast.Node, at parser.Cursor) error {
	frame := t.frame()

	switch n := node.(type) {
	case *ast.SequenceNode:
		if frame.mergeSeq >= 0 {
			// A sequence inside the sequence of merge sources. "<<" takes only
			// mappings, and the walk would hand over the entries of both as one.
			t.failMerge(frame, yamlerrors.NewUnexpectedNodeType(n.Type(), ast.MappingType, n.GetToken()))

			return t.halted()
		}
		// "<<: [*a, *b]" merges each in turn, earliest first, so mergeValue
		// stays set until the sequence closes.
		frame.mergeSeq = at.Depth()

		return nil
	case *ast.AliasNode:
		inSeq := frame.mergeSeq >= 0
		if !inSeq {
			frame.mergeValue = false
		}
		if t.countMerges(n, true) {
			t.mergeFromTree(n, inSeq, astutils.NodeAt(n))
		}

		return t.skipped()
	case *ast.AnchorNode, *ast.TagNode:
		// "<<: &a {x: 1}" and "<<: !!map {x: 1}": the walk hands the property over before the node under it, so
		// the value is read whole and merged at its Leave, from the tree.
		t.keptMerge, t.keptMergeDepth = true, at.Depth()

		return parser.ErrKeepNode
	case *ast.MappingNode:
		// "<<: {a: 1}" merges a mapping written in place. The walk hands its
		// entries over one at a time, and the tree holds none of them. The
		// mapping is therefore read by collecting its tokens, not from the node.
		if frame.mergeSeq < 0 {
			frame.mergeValue = false
		}
		t.inPlace = append(t.inPlace, inPlaceSource{held: t.buffer, depth: at.Depth()})
		t.buffer = new([]JSONToken)
		t.open(JSONObjectStart, astutils.NodeAt(n))
		t.pushMap(nil)

		return nil
	default:
		t.failMerge(frame, yamlerrors.NewUnexpectedNodeType(node.Type(), ast.MappingType, node.GetToken()))

		return t.halted()
	}
}

// mergeFromTree collects the mappings that node, the value of a "<<" or an element of the sequence it names, brings
// in, reading node from the tree: an alias, or a node under a tag or an anchor that collectMerge kept whole.
// inSeq marks an element of a merge sequence, which must be a mapping.
//
// It validates the tags with mergeTagError, as the decoder does, and names a node that is not a mapping by its own
// type and position, as the tree does: "<<: *a" where a is "1" fails at the 1.
func (t *jsonTokener) mergeFromTree(node ast.Node, inSeq bool, at token.Position) {
	frame := t.frame()
	if err := mergeTagError(node, func(n *ast.AliasNode) ast.Node { return n.Target }); err != nil {
		t.failMerge(frame, err)

		return
	}

	held := len(t.expanding)
	defer func() { t.expanding = t.expanding[:held] }()
	for {
		switch n := node.(type) {
		case *ast.AnchorNode:
			node = n.Value

			continue
		case *ast.TagNode:
			node = n.Value

			continue
		case *ast.AliasNode:
			target, err := t.aliasTarget(n)
			if err != nil {
				t.fail(err)

				return
			}
			t.expand(n)
			node = target

			continue
		}

		break
	}

	switch n := node.(type) {
	case *ast.MappingNode:
		t.collectRun(func() []treeEntry { return t.emitTreeMapping(n, at) })
	case *ast.SequenceNode:
		if inSeq {
			t.failMerge(frame, yamlerrors.NewUnexpectedNodeType(n.Type(), ast.MappingType, n.GetToken()))

			return
		}
		for _, one := range n.Values {
			t.mergeFromTree(one, true, at)
			if t.stopped {
				return
			}
		}
	case nil:
		t.failMerge(frame, yamlerrors.NewUnexpectedNodeType(ast.NullType, ast.MappingType, nil))
	default:
		t.failMerge(frame, yamlerrors.NewUnexpectedNodeType(n.Type(), ast.MappingType, n.GetToken()))
	}
}

// failMerge records err for the value of a "<<". When the mapping repeats a key,
// it records the repeat error instead.
func (t *jsonTokener) failMerge(frame *tokenMapFrame, err error) {
	if frame.node != nil {
		if repeat := astutils.RefuseDuplicateKeys(frame.node); repeat != nil {
			err = repeat
		}
	}
	t.fail(err)
}

// collectRun calls write and collects every token it hands over into a run of
// its own. It then appends the run to the merged runs of the mapping that holds
// the "<<".
//
// write returns the entries of the object it wrote, which give the kinds of the run's keys.
func (t *jsonTokener) collectRun(write func() []treeEntry) {
	owner := len(t.maps) - 1
	held := t.buffer
	t.buffer = new([]JSONToken)

	entries := write()

	run := *t.buffer
	t.buffer = held
	if owner >= 0 && !t.stopped {
		keys := make([]keyRecord, len(entries))
		for i, e := range entries {
			keys[i] = keyRecord{name: e.name, kind: e.kind, at: entryAt(e)}
		}
		t.maps[owner].sources = append(t.maps[owner].sources, mergeRun{tokens: run, keys: keys})
	}
}

// closeMapping hands over the entries brought in by the mapping's "<<" entries,
// and closes the mapping.
//
// A merged key goes in only when the mapping does not write that key itself,
// and an earlier merge takes precedence over a later one. closeMapping therefore
// reads the runs in the order they were collected, and the first run to write a
// name keeps it. JSON has no way to name a member twice.
//
// A merged key that writes the name of a held key of another kind, a "1" against a 1,
// stops the conversion with the error mergeClash returns.
func (t *jsonTokener) closeMapping(at parser.Closing, end *token.Token) {
	if f := &t.maps[len(t.maps)-1]; f.hasPending {
		// A key whose value never began. Every entry has a value, a null at
		// least, so this only guards the order in which tokens are handed over.
		f.hasPending = false
		t.emit(f.pending)
	}
	frame := t.maps[len(t.maps)-1]
	// The slot keeps nothing but the brought slice, which pushMap reuses: a run left here lives as long as the walk.
	t.maps[len(t.maps)-1] = tokenMapFrame{brought: frame.brought}
	t.maps = t.maps[:len(t.maps)-1]

	if n := len(t.inPlace); n > 0 && at.Depth() == t.inPlace[n-1].depth {
		t.closeInPlace(frame, end)

		return
	}

	var (
		index codecutils.NameIndex
		held  codecutils.NameIndex
	)
	brought := func(name string) bool {
		return index.Holds(len(frame.brought), func(i int) string { return frame.brought[i] }, name)
	}
	heldAt := func(i int) string { return t.written[frame.keyBase+i].name }
	err := merges.Fold(frame.sources, func(one mergeRun) ([]mergeRun, error) {
		var (
			run     = one.tokens
			keys    = one.keys
			ofRun   codecutils.NameIndex
			keyAtOf = func(i int) string { return keys[i].name }
		)
		for _, member := range mergedMembers(run) {
			merged := keyRecord{name: member.key, kind: token.KeyString, at: run[member.from].At}
			if i := ofRun.Index(len(keys), keyAtOf, member.key); i >= 0 {
				// A run written from the tree gives every key the position of the alias. The record holds the key's own.
				merged = keys[i]
			}
			// An own key takes precedence over a merged one whatever their order in the document,
			// and an earlier merge over a later one. at.HoldsKey checks the first rule against the
			// parse's own key ledger. brought checks the second, which the parse never saw.
			if at.HoldsKey(member.key) || brought(member.key) {
				if i := held.Index(len(t.written)-frame.keyBase, heldAt, member.key); i >= 0 {
					if err := t.mergeClash(t.written[frame.keyBase+i], merged); err != nil {
						return nil, err
					}
				}

				continue
			}
			frame.brought = append(frame.brought, member.key)
			t.written = append(t.written, merged)
			for _, tok := range run[member.from:member.to] {
				t.emit(tok)
			}
		}

		return one.sources, nil
	})
	if err != nil {
		t.fail(err)
		t.written = t.written[:frame.keyBase]

		return
	}
	t.written = t.written[:frame.keyBase]

	t.close(JSONObjectEnd, t.closeAt(end))
}

// closeInPlace ends a "<<" source written in place, and stores the tokens of its own entries for the mapping it merges
// into, with its sources beside them. Writing the sources here would copy them again at each closing brace.
func (t *jsonTokener) closeInPlace(frame tokenMapFrame, end *token.Token) {
	keys := slices.Clone(t.written[frame.keyBase:])
	t.written = t.written[:frame.keyBase]
	t.close(JSONObjectEnd, t.closeAt(end))

	source := t.inPlace[len(t.inPlace)-1]
	t.inPlace = t.inPlace[:len(t.inPlace)-1]
	t.countMerged(1 + frame.entries)
	run := mergeRun{tokens: *t.buffer, keys: keys, sources: frame.sources}
	t.buffer = source.held
	if owner := t.frame(); owner != nil && !t.stopped {
		owner.sources = append(owner.sources, run)
	}
}

// mergeRun holds the tokens of the entries a merge source writes itself, and the records of their keys. sources holds
// the sources it merges in turn, for a source written in place.
type mergeRun struct {
	tokens  []JSONToken
	keys    []keyRecord
	sources []mergeRun
}

// inPlaceSource records a "<<" source written in place while its tokens are collected: the buffer it replaced, its
// depth.
type inPlaceSource struct {
	held  *[]JSONToken
	depth int
}

// jsonTokenMember describes one member of a collected object run. It holds the member's name key, and the range
// from:to of its key and value tokens in the run.
type jsonTokenMember struct {
	key      string
	from, to int
}

// mergedMembers returns the members of a run holding one object.
//
// The run opens with a [JSONObjectStart] and closes with the matching
// [JSONObjectEnd]. mergedMembers reads only the members at that level, so a key
// inside a nested collection is not one of them.
func mergedMembers(run []JSONToken) []jsonTokenMember {
	if len(run) < 2 || run[0].Kind != JSONObjectStart {
		return nil
	}

	var (
		members []jsonTokenMember
		open    int
	)
	for i := 1; i < len(run)-1; i++ {
		if open == 0 && run[i].Kind == JSONKey {
			member := jsonTokenMember{key: run[i].Value, from: i}
			i++
			member.to = valueEnd(run, i)
			i = member.to - 1
			members = append(members, member)

			continue
		}
		switch run[i].Kind {
		case JSONObjectStart, JSONArrayStart:
			open++
		case JSONObjectEnd, JSONArrayEnd:
			open--
		default:
			// nothing to do
		}
	}

	return members
}

// valueEnd returns the index just past the value that begins at from.
func valueEnd(run []JSONToken, from int) int {
	var open int
	for i := from; i < len(run); i++ {
		switch run[i].Kind {
		case JSONObjectStart, JSONArrayStart:
			open++
		case JSONObjectEnd, JSONArrayEnd:
			open--
			if open == 0 {
				return i + 1
			}
		default:
			if open == 0 {
				return i + 1
			}
		}
	}

	return len(run)
}
