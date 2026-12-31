// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package codec

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"unsafe"

	"github.com/go-openapi/go-yaml/codec/internal/codecutils"

	"github.com/go-openapi/go-yaml/codec/internal/astutils"

	"github.com/go-openapi/go-yaml/ast"
	yamlerrors "github.com/go-openapi/go-yaml/errors"
	"github.com/go-openapi/go-yaml/internal/limits"
	"github.com/go-openapi/go-yaml/internal/merges"
	"github.com/go-openapi/go-yaml/parser"
	"github.com/go-openapi/go-yaml/token"
)

// valueBuilder folds a document into Go values as the parse reaches each node.
// The document is read once, instead of built into a tree and walked.
//
// It runs codec.jsonTokener's walk with a different fold: the same Enter and
// Leave over the same nodes, keeping Go values where the converter keeps JSON
// tokens.
// It differs in four values that a JSON writer cannot use:
//
//   - a number too wide for a machine word stays a *big.Int or *big.Float;
//   - a "!!timestamp" becomes a time.Time;
//   - "!!binary" becomes []byte;
//   - an infinity stays one, where JSON must reject it.
type valueBuilder struct {
	// docs holds the value of each document body, in stream order.
	docs []any
	// stack holds the frames being filled, innermost last: a mapping, a sequence,
	// or a property standing around the node it names.
	stack []buildFrame
	// named holds what each anchor of the document named, for a later alias.
	// Enter empties it at each document, because an anchor belongs to one document.
	// placed holds, by anchor, the type and a copy of the token of the node it names, for the error of a "<<"
	// naming it through an alias. The tree names that node, and the walk has recycled it by then.
	named  map[string]any
	placed map[string]nodePlace
	// declared holds the anchors passed by parser.WithAnchors, which the walk
	// never passes over. declaredValues holds the value built for each one the
	// first time an alias named it. Both serve every document of the stream.
	declared       map[string]ast.Node
	declaredValues map[string]any
	// strs holds the text of every string built here, copied out of the
	// document so that the values outlive it.
	strs codecutils.Arena
	// text counts the bytes copied for an alias.
	text *aliasText
	// open holds the anchors whose node is being read, innermost last. An alias
	// naming one of them stands inside its own anchor.
	open []string
	// share gives every alias of one anchor the same value. See
	// codec.ShareAliases.
	share bool
	// stringKeys names every key by its text, as a string, whatever it resolves to. See codec.UseStringKeys.
	stringKeys bool
	// ordered builds every mapping as a MapSlice. See codec.UseOrderedMap.
	ordered bool
	// allowRepeats keeps the last of two float keys that decode to one float64. See codec.AllowDuplicateMapKey.
	allowRepeats bool
	// floatSources holds the key names of each mapping built in this document that holds a float key with more
	// digits than its float64 keeps, by the address of the built map. A "<<" reads them back to name the keys it
	// brings in. copyValue gives a copy the names of its original.
	floatSources map[unsafe.Pointer]codecutils.FloatNames
	// built counts the values copied for an alias, and budget bounds them. A
	// chain of aliases multiplies the copies, and a document written to exhaust
	// memory abuses exactly that.
	built  int
	budget int
	// merged counts the entries read by the "<<" keys, and mergeBudget bounds them, where positive. Merging maps
	// already built costs little here, but a typed destination and ToJSON read the sources again, and a document
	// must decode or fail whatever its destination. typedBuilder counts for itself, and sets no bound here.
	merged      int
	mergeBudget int
	// source holds the Source cost of the last value delivered. costs holds the cost of each anchor of the
	// document, except those that cost nothing, and meter measures the declared ones. See astutils.MergeCost.
	source int
	costs  map[string]astutils.MergeCost
	meter  *astutils.AliasMeter
	// aliasTk holds a copy of the last alias's token, for the error of a merge past its budget.
	aliasTk token.Token
	err     error
}

type frameKind uint8

const (
	// frameMapping and frameSequence mark collections being filled.
	frameMapping frameKind = iota
	frameSequence
	// frameProperty marks an anchor, a tag or a "?" standing around one node. It
	// takes the value built by that node and passes it on transformed.
	frameProperty
)

type buildFrame struct {
	kind frameKind
	// asKey records whether the node of this frame arrived as a mapping key.
	// Its Leave delivers the built value, and the walk has moved on by then.
	asKey bool

	// mapping
	//
	// m holds a mapping whose keys are all strings, as nearly all are.
	// anyKeyed replaces it on the first key that resolves to anything else:
	// an integer, a float, a null, a Base64, a time.Time. The key then keeps
	// its resolved value instead of its text, and two keys alike in text stay
	// two entries.
	m        map[string]any
	anyKeyed map[any]any
	// ordered marks a mapping built as a MapSlice, under UseOrderedMap. own holds
	// its own entries in document order, and brought the entries a "<<" brought in,
	// earlier sources first. entries counts the entries written, "<<" included:
	// the tree gives a mapping with entries a non-nil MapSlice, even an empty one.
	ordered bool
	own     orderedBuilder
	brought orderedBuilder
	entries int
	// key holds the arena's copy of the entry's name, and keyValue the resolved
	// value of the key. keyIsString selects which of the two a widened mapping
	// writes.
	key         string
	keyValue    any
	keyIsString bool
	hasKey      bool
	merging     bool
	// source holds the value of the first "<<" until the mapping closes, and sources the values of the others, in
	// document order. Few mappings hold a second one, and the first allocates nothing. See applySources.
	source  heldSource
	sources []heldSource
	// floatKeys holds, for each float64 an own key decoded to, the name of that key. Two YAML keys may decode to
	// one float64: "1.0" and "1.00000000000000000001". The parse records no repeat for them, so the mapping checks.
	// keyTk holds the token of the key being written, for the error.
	floatKeys codecutils.FloatNames
	keyTk     *token.Token
	// keyErr holds the error for a key that this destination cannot hold, kept
	// until the mapping closes. The parser attaches a mapping's repeated keys to
	// it as it closes. Returning the unusable key at once would hide a repeat:
	// "{[a]: 1, [ a ]: 2}" is a repeat first and an unusable key second.
	keyErr error

	// sequence
	seq []any
	// mergeSource records that the sequence is the value of a "<<", so every
	// element must be a mapping. deliver checks each one as it arrives, while
	// its node is at hand for the error to point at.
	mergeSource bool
	// holdsSources records that the sequence is the value of a "<<", directly or under an anchor or a tag, so that
	// its mappings stay unmerged. See heldMapping.
	holdsSources bool
	// sourceCost adds up the Source costs of the elements.
	sourceCost int

	// property
	//
	// mergedAt holds valueBuilder.merged as the property opened.
	mergedAt int
	node     ast.Node
	received any
	// mergeKey records that the property stands as a key on a "<<" and names no entry. See markMerge.
	mergeKey bool
	got      bool
	// place records, for an anchor, the node under it, from that node's Enter. See valueBuilder.placed.
	place nodePlace
}

// nodePlace records the type and a copy of the token of a node, once the walk has recycled the node.
type nodePlace struct {
	typ ast.NodeType
	tk  *token.Token
}

// placeOf returns the place of node, the token copied.
func placeOf(node ast.Node) nodePlace {
	var tk *token.Token
	if t := node.GetToken(); t != nil {
		c := *t
		tk = &c
	}

	return nodePlace{typ: node.Type(), tk: tk}
}

// Enter is called before anything a node holds.
func (b *valueBuilder) Enter(node ast.Node, at parser.Cursor) error {
	if at.IsRoot() {
		if _, isDirective := node.(*ast.DirectiveNode); isDirective {
			// A directive opens a document of its own and holds no value.
			return parser.ErrSkipNode
		}
		b.named, b.placed, b.costs = nil, nil, nil
		b.floatSources = nil
	}

	switch node.(type) {
	case *ast.AnchorNode, *ast.TagNode, *ast.MappingKeyNode, *ast.CommentGroupNode:
	default:
		b.placeAnchors(node)
	}

	if key, isKey := node.(ast.MapKeyNode); isKey && b.standsForAKey(at) && key.IsMergeKey() {
		// "<<" names no key of its own. holdSource keeps its value for the
		// mapping when the value below it arrives.
		//
		// Asked of a key alone. A TagNode is a MapKeyNode wherever it stands,
		// and reports "!!merge" a merge key by its URI, so "a: !!merge" took
		// the value for a "<<": the frame was never pushed, and the Leave that
		// closed it emptied the stack.
		b.markMerge()

		return parser.ErrSkipNode
	}

	switch n := node.(type) {
	case *ast.MappingNode:
		if b.ordered {
			b.stack = append(b.stack, buildFrame{kind: frameMapping, asKey: at.IsKey(), ordered: true})

			break
		}
		b.stack = append(b.stack, buildFrame{kind: frameMapping, asKey: at.IsKey(), m: map[string]any{}})
	case *ast.SequenceNode:
		// An empty sequence decodes to an empty slice, not a nil one. The
		// tree-walking decoder does the same, and a caller comparing against
		// "[]any{}" expects it.
		b.stack = append(b.stack,
			buildFrame{
				kind: frameSequence, asKey: at.IsKey(), seq: []any{},
				mergeSource: b.mergingValue(at.IsKey()), holdsSources: !at.IsKey() && b.standsAsSource(false),
			})
	case *ast.AnchorNode:
		b.open = append(b.open, astutils.AnchorName(n.Name))
		b.stack = append(b.stack, buildFrame{kind: frameProperty, asKey: at.IsKey(), node: node, mergedAt: b.merged})
	case *ast.TagNode, *ast.MappingKeyNode:
		b.stack = append(b.stack, buildFrame{kind: frameProperty, asKey: at.IsKey(), node: node})
	case *ast.AliasNode:
		b.countAliasMerges(n)
		b.deliver(b.aliasValue(n), node, at.IsKey())
	case *ast.CommentGroupNode:
		return parser.ErrSkipNode
	default:
		v, err := b.scalarValue(node)
		if err != nil {
			return b.fail(err)
		}
		b.source = 0
		b.deliver(v, node, at.IsKey())
	}

	// aliasValue and copyValue record their own errors in b.err, and Enter returns it here.
	return b.err
}

// Leave is called once everything a node holds has been.
func (b *valueBuilder) Leave(node ast.Node, _ parser.Closing) error {
	if b.err != nil {
		// After a visitor fails, the walk passes no more nodes, but still leaves the nodes it had open.
		// The frames below stay as they were, because nothing reads them again. After a repeat, unwind has
		// already handed their values over.
		return b.err
	}

	switch node.(type) {
	case *ast.MappingNode, *ast.SequenceNode, *ast.AnchorNode, *ast.TagNode, *ast.MappingKeyNode:
	default:
		return nil
	}

	frame := b.stack[len(b.stack)-1]
	// The slot is cleared, so that the value built there does not live as long as the stack.
	b.stack[len(b.stack)-1] = buildFrame{}
	b.stack = b.stack[:len(b.stack)-1]

	switch frame.kind {
	case frameMapping:
		// The parser attaches the repeated keys to the mapping as it closes, so
		// Leave reads them here and not as the mapping opens.
		// Under UseStringKeys, keys that spell alike name one entry, as on the tree.
		// A repeat stops the document after its mapping: the mapping stands as decoded, with the last value
		// of the repeated key, and so does everything decoded before it. unwind hands them all over.
		if err := astutils.RefuseRepeats(node, b.stringKeys); err != nil {
			b.stack = append(b.stack, frame)

			return b.fail(err)
		}
		// A source with no "<<" of its own is delivered as any mapping is.
		held := frame.source.value != nil && !frame.asKey && b.standsAsSource(true)
		if !held && frame.source.value != nil {
			frame = b.applySources(frame)
		}
		if frame.keyErr != nil {
			if errors.Is(frame.keyErr, yamlerrors.ErrDuplicateKey) {
				b.stack = append(b.stack, frame) // stands as decoded, like a repeat the parse records
			}

			return b.fail(frame.keyErr)
		}
		b.source = 1 + frame.entries
		if held {
			b.deliver(&heldMapping{frame: frame}, node, false)

			break
		}
		built := frame.value()
		b.keepFloatNames(built, frame.floatKeys)
		b.deliver(built, node, frame.asKey)
	case frameSequence:
		b.source = frame.sourceCost
		b.deliver(frame.seq, node, frame.asKey)
	case frameProperty:
		if frame.mergeKey {
			// The property stood on a "<<", which names no entry. Nothing goes to the mapping, and its anchor
			// names no value.
			if _, anchored := frame.node.(*ast.AnchorNode); anchored && len(b.open) > 0 {
				b.open = b.open[:len(b.open)-1]
			}

			return b.err
		}
		v, err := b.closeProperty(frame)
		if err != nil {
			return b.fail(err)
		}
		b.deliver(v, node, frame.asKey)
	default:
		panic(fmt.Sprintf("codec: unknown frame kind %d", frame.kind))
	}

	return b.err
}

// standsForAKey reports whether the node at is a mapping key, or a node inside
// the "?", anchor or tag written on one. The walk marks only the outermost node
// of a key: "? &k <<" enters the anchor under the "?" with IsKey false, and the
// "?" pushed a property frame marked asKey.
func (b *valueBuilder) standsForAKey(at parser.Cursor) bool {
	if at.IsKey() {
		return true
	}

	n := len(b.stack)

	return n > 0 && b.stack[n-1].kind == frameProperty && b.stack[n-1].asKey
}

// placeAnchors records node on the anchors standing around it, innermost first, that have recorded no node yet.
func (b *valueBuilder) placeAnchors(node ast.Node) {
	for i := len(b.stack) - 1; i >= 0 && b.stack[i].kind == frameProperty; i-- {
		frame := &b.stack[i]
		if _, anchor := frame.node.(*ast.AnchorNode); anchor && frame.place.typ == ast.UnknownNodeType {
			frame.place = placeOf(node)
		}
	}
}

// markMerge records that a "<<" opens the next entry of the mapping being built.
//
// The "<<" may stand under an anchor written as the key, "&a <<: *b". The walk passes the anchor before the node
// it names, so the anchor's frame is on top when the "<<" arrives. The mapping sits in the frame below the key's
// properties. markMerge marks those properties so that they deliver no key as they close.
func (b *valueBuilder) markMerge() {
	i := len(b.stack) - 1
	for i >= 0 && b.stack[i].kind == frameProperty && b.stack[i].asKey {
		i--
	}
	if i < 0 || b.stack[i].kind != frameMapping {
		return
	}
	b.stack[i].merging = true
	for j := i + 1; j < len(b.stack); j++ {
		b.stack[j].mergeKey = true
	}
}

// closeProperty applies a property to the value built by its node, and returns
// the result.
func (b *valueBuilder) closeProperty(frame buildFrame) (any, error) {
	value := frame.received
	if !frame.got {
		// The walk passes nothing under a tag on a scalar, because
		// parseScalarValue builds the value without going through parseToken.
		// closeProperty reads it from the node here, as jsonTokener.closeTag does.
		// An anchor between a tag and its scalar has the same shape. A property
		// standing on nothing reads as the empty node.
		v, err := b.propertyValue(frame.node)
		if err != nil {
			return nil, err
		}
		value = v
		b.source = 0
	}

	switch n := frame.node.(type) {
	case *ast.AnchorNode:
		if n := len(b.open); n > 0 {
			b.open = b.open[:n-1]
		}
		if frame.place.typ == ast.UnknownNodeType && n.Value != nil {
			// The walk passed nothing under the anchor, and the anchor's node is still whole here.
			frame.place = placeOf(underProperties(n.Value))
		}
		if name := astutils.AnchorName(n.Name); name != "" {
			if b.named == nil {
				b.named = map[string]any{}
			}
			b.named[name] = value
			b.recordCost(name, astutils.MergeCost{Source: b.source, Held: b.merged - frame.mergedAt})
			if b.placed == nil {
				b.placed = map[string]nodePlace{}
			}
			b.placed[name] = frame.place
		}

		return value, nil
	case *ast.TagNode:
		tagged, err := b.taggedWalkValue(n, value)
		if err != nil {
			return nil, err
		}
		if !frame.got && n.Value != nil {
			// The walk passed nothing under the tag, so the anchors around it have recorded no node.
			b.placeAnchors(underProperties(n.Value))
		}
		if anchor, anchored := n.Value.(*ast.AnchorNode); anchored {
			// The anchor closed before the tag was applied, and recorded its
			// value untagged. 6.9 gives the node both properties, so the name
			// stands for the tagged value: "a: !!int &a1 \"5\"" reads 5 at a,
			// and an alias to a1 reads 5, not "5".
			//
			// For a flow key written alone, "{!!null &a1 null, k: *a1}", the walk
			// passes the tag without the node under it. The anchor never opened,
			// and only this branch records its name.
			b.nameTagged(astutils.AnchorName(anchor.Name), tagged, frame.got)
		}

		return tagged, nil
	default:
		// A "?" key stands around the node that names the entry.
		return value, nil
	}
}

// propertyValue reads the node under a property, for the scalars that the parse
// builds without passing them to the walk.
func (b *valueBuilder) propertyValue(n ast.Node) (any, error) {
	var inner ast.Node
	switch t := n.(type) {
	case *ast.AnchorNode:
		inner = t.Value
	case *ast.TagNode:
		inner = t.Value
	case *ast.MappingKeyNode:
		inner = t.Value
	}
	if inner == nil {
		return nil, nil
	}
	if _, scalar := inner.(ast.ScalarNode); !scalar {
		return nil, nil
	}

	return b.scalarValue(inner)
}

// nameTagged records tagged as the value named by an anchor written under its tag. opened is false where the walk
// passed the tag without the anchor under it: the name then stands for a scalar, whose merges cost nothing.
func (b *valueBuilder) nameTagged(name string, tagged any, opened bool) {
	if name == "" {
		return
	}
	if b.named == nil {
		b.named = map[string]any{}
	}
	b.named[name] = tagged
	if !opened {
		b.recordCost(name, astutils.MergeCost{})
	}
}

// recordCost records the cost of the node anchored as name. It makes no map for a document that costs nothing.
func (b *valueBuilder) recordCost(name string, cost astutils.MergeCost) {
	if cost == (astutils.MergeCost{}) {
		delete(b.costs, name)

		return
	}
	if b.costs == nil {
		b.costs = map[string]astutils.MergeCost{}
	}
	b.costs[name] = cost
}

// countAliasMerges counts the merges under the node named by n, which a typed destination reads again for n.
func (b *valueBuilder) countAliasMerges(n *ast.AliasNode) {
	b.text.follow(n.GetToken())
	name := astutils.AnchorName(n.Value)
	cost := b.costs[name]
	if _, named := b.named[name]; !named {
		if node := b.declared[name]; node != nil {
			if b.meter == nil {
				b.meter = astutils.NewAliasMeter(func(a *ast.AliasNode) ast.Node { return a.Target })
			}
			cost = b.meter.MergeCost(node)
		}
	}
	b.source = cost.Source
	if tk := n.GetToken(); tk != nil {
		b.aliasTk = *tk
	}
	b.countMerged(cost.Held)
}

// countMerged adds read to the entries read by the "<<" keys, and records an error past the budget.
//
// The error names the last alias. A document without an alias never goes past the budget,
// because its "<<" keys read entries written in place.
func (b *valueBuilder) countMerged(read int) {
	b.merged = limits.Add(b.merged, read)
	if b.mergeBudget > 0 && b.merged > b.mergeBudget {
		tk := b.aliasTk
		_ = b.fail(yamlerrors.NewExcessiveMerging(b.merged, b.mergeBudget, &tk))
	}
}

// aliasValue returns the value named by an alias: the value recorded by the
// document's anchor as it closed, or else the value of an anchor declared by
// parser.WithAnchors.
func (b *valueBuilder) aliasValue(n *ast.AliasNode) any {
	name := astutils.AnchorName(n.Value)
	if v, named := b.named[name]; named {
		v = b.settle(v)
		b.named[name] = v
		if b.share {
			return v
		}

		// Two aliases of one anchor give two values, so writing through one
		// leaves the other alone. The walk has already passed the anchored
		// nodes and cannot read them again, so aliasValue copies the built
		// value instead of rebuilding it. See codec.ShareAliases.
		return b.copyValue(v, n)
	}

	if slices.Contains(b.open, name) {
		// The anchor is being read right now, so the alias stands inside its
		// own anchor.
		// The walk builds a Go value and has nowhere to put a cycle.
		// AliasNode.Target cannot detect this during a walk:
		// the parser fills it at the document's end, after the walk has passed the alias.
		_ = b.fail(yamlerrors.NewRecursiveAlias(name, n.GetToken()))

		return nil
	}

	if node, declared := b.declared[name]; declared {
		v, err := b.declaredValue(name, node, n)
		if err != nil {
			// Enter returns b.err once this returns.
			_ = b.fail(err)

			return nil
		}
		if b.share {
			return v
		}

		return b.copyValue(v, n)
	}

	_ = b.fail(yamlerrors.NewUnknownAnchor(name, n.GetToken()))

	return nil
}

// declaredValue returns the value named by a declared anchor, built once from
// the tree passed by the caller.
//
// The tree comes from another parse and is whole, so the tree decoder reads it.
// Because the value is built once, every alias of the anchor gets the same value
// under ShareAliases, as it does for an anchor of the document.
func (b *valueBuilder) declaredValue(name string, node ast.Node, alias *ast.AliasNode) (any, error) {
	if v, built := b.declaredValues[name]; built {
		return v, nil
	}
	if node == nil {
		// The parser takes a nil entry as a declaration, and ToJSON rejects it
		// the same way.
		return nil, yamlerrors.NewUnknownAnchor(name, alias.GetToken())
	}

	dec := NewDecoder(nil)
	dec.shareAliases = b.share
	dec.useStringKeys = b.stringKeys
	dec.useOrderedMap = b.ordered
	// The aliases inside the declared tree count against the budget of this stream.
	dec.built, dec.budget, dec.text = b.built, b.budget, b.text
	v, err := dec.nodeToValue(node)
	b.built = dec.built
	if errors.Is(err, yamlerrors.ErrExcessiveAliasing) {
		return nil, yamlerrors.NewExcessiveAliasing(dec.built, dec.budget, alias.GetToken())
	}
	if err != nil {
		return nil, err
	}
	if b.declaredValues == nil {
		b.declaredValues = map[string]any{}
	}
	b.declaredValues[name] = v

	return v, nil
}

// copyValue returns a copy of v that shares nothing with it. It builds a map
// and a slice again, and copies their elements in turn. A caller cannot write
// through any other value, so copyValue returns it as is.
func (b *valueBuilder) copyValue(v any, at ast.Node) any {
	if b.err != nil {
		return nil
	}
	b.built++
	if b.budget > 0 && b.built > b.budget {
		_ = b.fail(yamlerrors.NewExcessiveAliasing(b.built, b.budget, at.GetToken()))

		return nil
	}

	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = b.copyValue(e, at)
		}

		return out
	case map[any]any:
		out := make(map[any]any, len(t))
		for k, e := range t {
			out[k] = b.copyValue(e, at)
		}
		b.copyFloatNames(t, out)

		return out
	case MapSlice:
		out := b.copyItems(t, at)
		b.copyFloatNames(t, out)

		return out
	case MapSliceSeq:
		out := MapSliceSeq(b.copyItems(MapSlice(t), at))
		b.copyFloatNames(t, out)

		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = b.copyValue(e, at)
		}

		return out
	case []byte:
		return bytes.Clone(t)
	case *big.Int:
		if err := b.text.add(t.BitLen() / bitsPerByte); err != nil {
			_ = b.fail(err)
		}

		return new(big.Int).Set(t)
	case *big.Float:
		return new(big.Float).Set(t)
	default:
		// A string, a number, a bool, a time.Time, nil: a caller holding two of
		// these cannot write through one and see the other.
		return v
	}
}

const bitsPerByte = 8

// copyItems returns a copy of m, its values copied by copyValue. A key is a scalar, and copyItems keeps it.
func (b *valueBuilder) copyItems(m MapSlice, at ast.Node) MapSlice {
	if m.items == nil {
		return m
	}
	out := MapSlice{items: make([]MapItem, len(m.items))}
	for i, item := range m.items {
		out.items[i] = MapItem{Key: item.Key, Value: b.copyValue(item.Value, at)}
	}

	return out
}

// deliver puts v into the frame enclosing node, or into docs at the top level.
func (b *valueBuilder) deliver(v any, node ast.Node, key bool) {
	n := len(b.stack)
	if n == 0 {
		b.docs = append(b.docs, v)

		return
	}

	top := &b.stack[n-1]
	switch top.kind {
	case frameProperty:
		top.received, top.got = v, true
	case frameMapping:
		b.deliverToMapping(top, v, node, key)
	case frameSequence:
		if top.mergeSource && !isMappingValue(v) {
			// "<<" takes a mapping or a sequence of them, and nothing else:
			// not a null, and not a sequence inside the sequence. mergingValue
			// sets the flag only on a sequence held by the merging mapping, so
			// that mapping stands just below it.
			b.stack[n-2].refuseMerge(b.notAMapping(node))

			return
		}
		top.seq = append(top.seq, v)
		top.sourceCost = limits.Add(top.sourceCost, b.source)
	default:
		panic(fmt.Sprintf("codec: unknown frame kind %d", top.kind))
	}
}

// deliverToMapping puts v in the mapping built by top: as the key of the next
// entry when key is set, and as the value of the current entry otherwise.
func (b *valueBuilder) deliverToMapping(top *buildFrame, v any, node ast.Node, key bool) {
	if key {
		// The name comes from the node and not from the value, so that the type
		// sets its spelling: astutils.MapKeyString writes an integer in decimal and
		// a float with a decimal point.
		name, err := astutils.MapKeyString(node, v)
		if err != nil {
			if top.keyErr == nil {
				top.keyErr = err
			}
			top.key, top.hasKey = "", false

			return
		}
		name = b.strs.Clone(name)
		top.keyTk = node.GetToken()
		if b.stringKeys {
			// UseStringKeys keys the entry by its name, as mapKeyNodeToValue does on the tree.
			top.keyed(name, name)

			return
		}
		top.keyed(name, v)

		return
	}
	if top.merging {
		top.entries++
		b.countMerged(b.source)
		b.holdSource(top, v, node)
		top.merging = false

		return
	}
	if err := b.sameFloat(top); err != nil && top.keyErr == nil {
		top.keyErr = err
	}
	top.put(v)
	top.key, top.hasKey = "", false
}

// sameFloat returns an error when the key of the entry being written decodes to the float64 of an earlier key of
// the mapping, under another name. The second value would otherwise replace the first with no error. A
// map[float64]T destination refuses the pair in validateDuplicateKey.
func (b *valueBuilder) sameFloat(top *buildFrame) error {
	if top.keyIsString || b.allowRepeats || b.stringKeys {
		return nil
	}
	held, collides := top.floatKeys.Collision(top.keyValue, top.key)
	if !collides {
		return nil
	}

	return yamlerrors.NewDuplicateKey(codecutils.FloatCollision(held, top.key), top.keyTk)
}

// keyed records the key of the entry being written, and whether it is a
// string.
//
// keyed keeps the name for a string key, so that the map holds the arena's copy.
// For every other type, keyValue holds the resolved value of the key, and the
// widened mapping holds that value.
func (f *buildFrame) keyed(name string, value any) {
	f.key, f.hasKey = name, true
	_, f.keyIsString = value.(string)
	f.keyValue = value
}

// put writes value under the key held by the frame. It widens the mapping
// when the key is not a string.
func (f *buildFrame) put(value any) {
	f.entries++
	if f.ordered {
		// set replaces the value of a repeated key in place, as setToOrderedMapValue does.
		// deliverToMapping has already rejected a key Go cannot hash.
		_ = f.own.set(f.mapKey(), value)

		return
	}
	if f.keyIsString && f.anyKeyed == nil {
		f.m[f.key] = value

		return
	}
	if f.anyKeyed == nil {
		f.widen()
	}
	key := f.mapKey()
	f.anyKeyed[key] = value
}

// mapKey returns the key for a widened mapping: the arena's copy of the name for
// a string, and the resolved value of the key for anything else.
func (f *buildFrame) mapKey() any {
	if f.keyIsString {
		return f.key
	}

	return f.keyValue
}

// widen moves a mapping from map[string]any to map[any]any, on the first key
// that is not a string.
//
// The keys already written are strings, and widen copies them as they stand.
// A document whose keys are all strings never calls widen, and keeps the
// map[string]any that callers have always received.
func (f *buildFrame) widen() {
	f.anyKeyed = make(map[any]any, len(f.m)+1)
	for key, value := range f.m {
		f.anyKeyed[key] = value
	}
	f.m = nil
}

// value returns the mapping built by the frame, with whichever key type it settled on.
func (f *buildFrame) value() any {
	if f.ordered {
		return f.orderedValue()
	}
	if f.anyKeyed != nil {
		return f.anyKeyed
	}

	return f.m
}

// orderedValue returns the MapSlice built by an ordered frame: its own entries in document order, then each entry
// brought in by a "<<" under a key the mapping does not write itself. EachEntryOwnFirst gives the tree that order.
func (f *buildFrame) orderedValue() MapSlice {
	items := f.own.items
	if items == nil && f.entries > 0 {
		items = make([]MapItem, 0, len(f.brought.items))
	}
	for _, item := range f.brought.items {
		// Each key is in brought once, so only the mapping's own keys can repeat it.
		if !f.own.holds(item.Key) {
			items = append(items, item)
		}
	}

	return MapSlice{items: items}
}

// bringOrdered records an entry brought in by a "<<" into an ordered frame, unless an earlier source brought its key.
func (f *buildFrame) bringOrdered(item MapItem) {
	if !f.brought.holds(item.Key) {
		f.brought.items = append(f.brought.items, item)
	}
}

// holds reports whether the mapping already writes key. bringItem calls it before
// bringing a key in.
func (f *buildFrame) holds(key any) bool {
	if f.anyKeyed != nil {
		if _, held := f.anyKeyed[key]; held {
			return true
		}
		_, held := codecutils.SameKeyIn(f.anyKeyed, key)

		return held
	}
	name, isString := key.(string)
	if !isString {
		return false
	}
	_, held := f.m[name]

	return held
}

// bring writes value, brought in by a "<<", under key, where the mapping holds none.
func (f *buildFrame) bring(key any, value any) {
	if name, isString := key.(string); isString && f.anyKeyed == nil {
		f.m[name] = value

		return
	}
	if f.anyKeyed == nil {
		f.widen()
	}
	f.anyKeyed[key] = value
}

// heldSource holds the value of a "<<", or an element of the sequence it names. at holds a copy of the token of its
// node, for the error of a float key, and is nil for a mapping with none.
type heldSource struct {
	value any
	at    *token.Token
}

// heldMapping holds a mapping written in place as the source of a "<<", when it merges sources in turn. It keeps them
// beside its own entries.
//
// The mapping it merges into reads both. Merging the sources here would copy them again at each closing brace.
// An alias of the mapping needs it whole: see settle.
type heldMapping struct {
	frame buildFrame
	// built holds the merged mapping, once settle has built it.
	built any
}

// holdSource keeps v, the value named by a "<<", for applySources to merge once the mapping closes.
//
// A "<<" takes a mapping or a sequence of them, and nothing else. A null is no mapping: holdSource rejects "<<:"
// with no value, as the tree does.
func (b *valueBuilder) holdSource(top *buildFrame, v any, node ast.Node) {
	valid := isMappingValue(v)
	switch t := v.(type) {
	case MapSliceSeq:
		// An "!!omap" is a sequence of one-entry mappings.
		valid = true
	case []any:
		// The walk reaches a sequence through an anchor or an alias here, where the element's own node is not at
		// hand. deliver checked a sequence written in place element by element as it was built.
		valid = !slices.ContainsFunc(t, func(one any) bool { return !isMappingValue(one) })
	}
	if !valid {
		top.refuseMerge(b.notAMapping(node))

		return
	}

	held := heldSource{value: v}
	if mayHoldFloatKeys(v) {
		if tk := node.GetToken(); tk != nil {
			c := *tk
			held.at = &c
		}
	}
	if top.source.value == nil {
		top.source = held

		return
	}
	top.sources = append(top.sources, held)
}

// mayHoldFloatKeys reports whether v, the value of a "<<", may bring in a float key.
func mayHoldFloatKeys(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		return false
	case MapSlice:
		return slices.ContainsFunc(t.items, func(item MapItem) bool {
			_, isFloat := item.Key.(float64)

			return isFloat
		})
	default:
		return true
	}
}

// applySources merges the sources of f, whose own entries are written. It returns f with the merged entries added.
func (b *valueBuilder) applySources(f buildFrame) buildFrame {
	top := &f
	first, others := [1]heldSource{top.source}, top.sources
	top.source, top.sources = heldSource{}, nil

	// read returns no error: bringFloat keeps its own on the mapping.
	read := func(src heldSource) ([]heldSource, error) {
		value := src.value
		var nested []heldSource
		if held, isHeld := value.(*heldMapping); isHeld {
			value = held.built
			if value == nil {
				value, nested = held.frame.value(), append([]heldSource{held.frame.source}, held.frame.sources...)
				b.bringAll(top, value, held.frame.floatKeys, src.at)

				return nested, nil
			}
		}
		if seq, isSeq := value.([]any); isSeq {
			for _, one := range seq {
				nested = append(nested, heldSource{value: one, at: src.at})
			}

			return nested, nil
		}
		b.bringAll(top, value, b.floatNamesOf(value), src.at)

		return nil, nil
	}
	_ = merges.Fold(first[:], read)
	_ = merges.Fold(others, read)

	return f
}

// bringAll brings the entries of source, a mapping already built, into top. names holds the names of its float keys.
func (b *valueBuilder) bringAll(top *buildFrame, source any, names codecutils.FloatNames, at *token.Token) {
	switch t := source.(type) {
	case MapSlice:
		// Under UseOrderedMap every mapping the walk builds is a MapSlice, and so is every frame.
		for _, item := range t.items {
			b.bringFloat(top, item.Key, names, at)
			b.bringItem(top, item)
		}
	case MapSliceSeq:
		// The merge reads each entry of an "!!omap" in turn. Its keys are unique,
		// so the order of the entries decides nothing between them.
		for _, item := range t.items {
			b.bringFloat(top, item.Key, names, at)
			b.bringItem(top, item)
		}
	case map[string]any:
		for key, value := range t {
			if !top.holds(key) {
				top.bring(key, value)
			}
		}
	case map[any]any:
		for key, value := range t {
			b.bringFloat(top, key, names, at)
			if !top.holds(key) {
				top.bring(key, value)
			}
		}
	}
}

// settle returns v with every heldMapping in it merged, for an alias to read. It merges each one once.
func (b *valueBuilder) settle(v any) any {
	switch t := v.(type) {
	case *heldMapping:
		if t.built == nil {
			frame := t.frame
			// The copy leaves the frame's own entries as they are: the mapping it merges into still reads them.
			frame.m, frame.anyKeyed = maps.Clone(frame.m), maps.Clone(frame.anyKeyed)
			frame.own.items = slices.Clip(frame.own.items)
			frame = b.applySources(frame)
			t.built = frame.value()
			b.keepFloatNames(t.built, frame.floatKeys)
			t.frame = buildFrame{}
		}

		return t.built
	case []any:
		for i, one := range t {
			if _, isHeld := one.(*heldMapping); isHeld {
				t[i] = b.settle(one)
			}
		}
	}

	return v
}

// standsAsSource reports whether the node on top of the stack is the value of a "<<", directly or under anchors and
// tags. With elements, it also reports true for an element of a sequence that is.
//
// It reports false under an "!!omap", which reads its mappings whole to count their entries.
func (b *valueBuilder) standsAsSource(elements bool) bool {
	for i := len(b.stack) - 1; i >= 0; i-- {
		frame := &b.stack[i]
		switch frame.kind {
		case frameMapping:
			return frame.merging
		case frameSequence:
			return elements && frame.holdsSources
		case frameProperty:
			if tag, isTag := frame.node.(*ast.TagNode); frame.asKey || isTag && codecutils.NamesOrderedMap(tag.URI) {
				return false
			}
		default:
			return false
		}
	}

	return false
}

// bringFloat records the name of a float key that a "<<" brings in, and keeps an error for the mapping when another
// key of the mapping, its own or brought in before, decodes to the same float64 under another name.
//
// names holds the names recorded for the source mapping. A key with no recorded name has the name its float64
// gives, because its digits fit the float64.
func (b *valueBuilder) bringFloat(top *buildFrame, key any, names codecutils.FloatNames, at *token.Token) {
	f, isFloat := key.(float64)
	if !isFloat || b.allowRepeats || b.stringKeys {
		return
	}
	name := names.NameOf(f)
	if held, collides := top.floatKeys.Collision(f, name); collides && top.keyErr == nil {
		top.keyErr = yamlerrors.NewDuplicateKey(codecutils.FloatCollision(held, name), at)
	}
}

// keepFloatNames records names for the mapping built, when one of its float keys has more digits than its float64
// keeps. Every other mapping costs nothing.
func (b *valueBuilder) keepFloatNames(built any, names codecutils.FloatNames) {
	if !names.HoldsMoreDigits() {
		return
	}
	at, ok := mappingAddress(built)
	if !ok {
		return
	}
	if b.floatSources == nil {
		b.floatSources = make(map[unsafe.Pointer]codecutils.FloatNames)
	}
	b.floatSources[at] = names
}

// floatNamesOf returns the names kept for a mapping built in this document, or nil.
func (b *valueBuilder) floatNamesOf(built any) codecutils.FloatNames {
	if len(b.floatSources) == 0 {
		return nil
	}
	at, ok := mappingAddress(built)
	if !ok {
		return nil
	}

	return b.floatSources[at]
}

// copyFloatNames gives a copy of a mapping the names kept for its original.
func (b *valueBuilder) copyFloatNames(original, copied any) {
	if names := b.floatNamesOf(original); names != nil {
		if at, ok := mappingAddress(copied); ok {
			b.floatSources[at] = names
		}
	}
}

// mappingAddress returns the address that identifies a mapping the walk built: the map itself, or the first entry
// of a MapSlice. It reports false for anything else, and for a mapping with no entry.
func mappingAddress(built any) (unsafe.Pointer, bool) {
	switch t := built.(type) {
	case map[any]any:
		if len(t) == 0 {
			return nil, false
		}

		return reflect.ValueOf(t).UnsafePointer(), true
	case MapSlice:
		if len(t.items) == 0 {
			return nil, false
		}

		return unsafe.Pointer(unsafe.SliceData(t.items)), true
	case MapSliceSeq:
		if len(t.items) == 0 {
			return nil, false
		}

		return unsafe.Pointer(unsafe.SliceData(t.items)), true
	default:
		return nil, false
	}
}

// bringItem brings item in through a "<<" unless the mapping already writes its key.
func (b *valueBuilder) bringItem(top *buildFrame, item MapItem) {
	if top.ordered {
		top.bringOrdered(item)

		return
	}
	if !top.holds(item.Key) {
		top.bring(item.Key, item.Value)
	}
}

// notAMapping returns the error for node, written where a "<<" takes a mapping. It names the node under the tags
// and anchors, and for an alias the node its anchor names, as getMapNode does on the tree.
func (b *valueBuilder) notAMapping(node ast.Node) error {
	under := underProperties(node)
	if alias, isAlias := under.(*ast.AliasNode); isAlias {
		if place, known := b.placed[astutils.AnchorName(alias.Value)]; known && place.typ != ast.UnknownNodeType {
			return yamlerrors.NewUnexpectedNodeType(place.typ, ast.MappingType, place.tk)
		}
	}

	return yamlerrors.NewUnexpectedNodeType(under.Type(), ast.MappingType, under.GetToken())
}

// underProperties returns the node under the tags and anchors written on node, as getMapNode reads it on the tree.
// It stops at an alias: on the walk, AliasNode.Target may name a node already handed out again.
func underProperties(node ast.Node) ast.Node {
	for {
		switch n := node.(type) {
		case *ast.TagNode:
			if n.Value == nil {
				return node
			}
			node = n.Value
		case *ast.AnchorNode:
			if n.Value == nil {
				return node
			}
			node = n.Value
		default:
			return node
		}
	}
}

// isMappingValue reports whether v is a mapping built by the walk: a Go map, or a MapSlice under UseOrderedMap.
func isMappingValue(v any) bool {
	switch v.(type) {
	case MapSlice, *heldMapping:
		return true
	}

	return codecutils.IsMapValue(v)
}

// refuseMerge keeps err on the mapping holding a "<<". Leave returns it at the
// close, after the repeats recorded by the parse. "{<<: {x: 1}, <<: }" repeats
// a key before it merges a null, and the tree returns the repeat.
func (f *buildFrame) refuseMerge(err error) {
	if f.keyErr == nil {
		f.keyErr = err
	}
}

// mergingValue reports whether the node being entered is the value of a "<<" key.
func (b *valueBuilder) mergingValue(key bool) bool {
	n := len(b.stack)

	return n > 0 && b.stack[n-1].kind == frameMapping && b.stack[n-1].merging && !key
}

// fail keeps the first error and returns it, so a caller can return it to the walk in one line.
func (b *valueBuilder) fail(err error) error {
	if b.err == nil {
		b.err = err
		if errors.Is(err, yamlerrors.ErrDuplicateKey) {
			// A repeat stops the document, and what decoded before it stands.
			b.unwind()
		}
	}

	return b.err
}

// unwind hands the value of each open frame to the frame below it, innermost first, once a repeated key has
// stopped the document.
//
// What decoded before the stop stands, as it does for a destination decoded in place:
// "x: 1" then "in: {a: 1, a: 2}" into an any gives {x: 1, in: {a: 2}} and the repeat's error.
// The walk passes no more nodes after a failure, so a value goes up only where a frame waits for one:
// a mapping holding a key, a sequence, or an anchor or a tag. A collection written as a key is dropped,
// and so is a value for a "<<", which unwind does not merge.
func (b *valueBuilder) unwind() {
	for len(b.stack) > 0 {
		frame := b.stack[len(b.stack)-1]
		b.stack = b.stack[:len(b.stack)-1]

		var v any
		switch frame.kind {
		case frameMapping:
			if frame.merging {
				// The "<<" counts as an entry written, as on the tree, though unwind merges nothing.
				frame.entries++
			}
			if frame.source.value != nil {
				frame = b.applySources(frame)
			}
			v = frame.value()
		case frameSequence:
			v = frame.seq
		case frameProperty:
			if frame.mergeKey || !frame.got {
				continue
			}
			v = frame.received
		default:
			panic(fmt.Sprintf("codec: unknown frame kind %d", frame.kind))
		}
		if frame.asKey {
			continue
		}

		if len(b.stack) == 0 {
			b.docs = append(b.docs, v)

			return
		}
		top := &b.stack[len(b.stack)-1]
		switch top.kind {
		case frameMapping:
			// A mapping waiting on a "<<" takes nothing: unwind merges nothing.
			if top.hasKey && !top.merging {
				top.put(v)
				top.key, top.hasKey = "", false
			}
		case frameSequence:
			if !top.mergeSource {
				top.seq = append(top.seq, v)
			}
		case frameProperty:
			top.received, top.got = v, true
		default:
			panic(fmt.Sprintf("codec: unknown frame kind %d", top.kind))
		}
	}
}

// scalarValue returns the Go value of a scalar node.
func (b *valueBuilder) scalarValue(n ast.Node) (any, error) {
	switch t := n.(type) {
	case *ast.NullNode:
		return nil, nil
	case *ast.LiteralNode:
		if t.Value == nil {
			return "", nil
		}

		return b.strs.Value(t.Value.Value), nil
	case *ast.StringNode:
		return b.strs.Value(t.Value), nil
	case ast.ScalarNode:
		return t.GetValue(), nil
	default:
		return nil, yamlerrors.NewUnexpectedNodeType(n.Type(), ast.StringType, n.GetToken())
	}
}

// taggedWalkValue applies a tag to the value its node built.
func (b *valueBuilder) taggedWalkValue(n *ast.TagNode, value any) (any, error) {
	res := n.Resolve()

	switch res.Verdict {
	case ast.TagUnresolved:
		if res.Empty {
			// "k: !a" is the empty string, as Decoder.nodeToValue reads it.
			return b.strs.Value(""), nil
		}

		return value, nil
	case ast.TagKindMismatch:
		return nil, yamlerrors.NewSyntax(
			fmt.Sprintf("%s does not support this kind of node", res.Tag), n.GetToken())
	case ast.TagValueMismatch:
		if res.Lax {
			return b.strs.Value(res.Text), nil
		}

		return nil, yamlerrors.NewSyntax(
			fmt.Sprintf("cannot read %q as %s", res.Text, res.Tag), tagErrorToken(n))
	default:
		// nothing to do
	}

	if res.Empty {
		return tagZero(res.Tag)
	}

	// Here the walk departs from the JSON converter. A number too wide for a
	// machine word stays a *big.Int or *big.Float, "!!binary" gives bytes and
	// "!!timestamp" a time.Time. JSON has no spelling for any of them.
	switch res.Tag {
	case token.StringTag:
		return b.strs.Value(res.Text), nil
	case token.NullTag:
		return nil, nil
	case token.IntegerTag:
		// Read from the text and the document's schema, as Decoder.taggedValue
		// reads it. Converting the walked value instead took a quoted scalar
		// as a string, and the two paths parted on `!!float -0`. The result
		// keeps the Go type of the untagged number.
		return taggedInteger(res.Text, res.Schema), nil
	case token.FloatTag:
		return codecutils.CastToFloatValue(taggedFloat(res.Text, res.Schema)), nil
	case token.BooleanTag:
		// Resolve has found a boolean to read, in whatever case the
		// document wrote it.
		b, _ := token.ParseBool(strings.ToLower(res.Text))

		return b, nil
	case token.BinaryTag:
		// A Base64, as Decoder.taggedValue reads it. The two paths must
		// agree, and they parted on "!!float -0" once already.
		return Base64(res.Text), nil
	case token.TimestampTag:
		t, _ := token.ParseTimestamp(res.Text)

		return t, nil
	case token.OrderedMapTag:
		return orderedMapOfWalked(value, n, b.allowRepeats)
	default:
		// A tag naming a kind (!!seq, !!map, !!set, !!merge) takes the node
		// as it stands.
		return value, nil
	}
}

// oneEntryOf returns the single entry of a mapping, and reports whether value
// is a mapping holding exactly one entry.
//
// The walk builds a map[string]any while all keys are strings, and a
// map[any]any once one is not, so oneEntryOf reads both. "!!omap [:]" holds
// a null key and arrives as a map[any]any.
func oneEntryOf(value any) (MapItem, bool) {
	switch m := value.(type) {
	case MapSlice:
		if m.Len() != 1 {
			return MapItem{}, false
		}

		return m.items[0], true
	case map[string]any:
		if len(m) != 1 {
			return MapItem{}, false
		}
		for key, v := range m {
			return MapItem{Key: key, Value: v}, true
		}
	case map[any]any:
		if len(m) != 1 {
			return MapItem{}, false
		}
		for key, v := range m {
			return MapItem{Key: key, Value: v}, true
		}
	}

	return MapItem{}, false
}

// orderedMapOfWalked folds the value built by an "!!omap" node into a [MapSliceSeq].
//
// The walk has already built the sequence and each of its mappings, so
// orderedMapOfWalked reads the values and not the nodes. It checks the shape that Decoder.orderedMapOf checks, and
// returns the same error for a value that is not a sequence of one-entry mappings. It rejects a key repeated
// across entries through the record kept by the parser on the sequence, as
// Decoder.orderedMapOf does.
//
// The key keeps its resolved value, as it does on the tree: a mapping widens
// to map[any]any on the first key that is not a string, so "!!omap [{1: a}]"
// reads uint64(1) here as well and "!!omap [:]" reads nil.
func orderedMapOfWalked(value any, n *ast.TagNode, allowRepeats bool) (any, error) {
	seq, isSeq := value.([]any)
	if !isSeq {
		return nil, astutils.NotAnOrderedMap(n.Value)
	}
	for _, entry := range seq {
		if _, isMapping := oneEntryOf(entry); !isMapping {
			return nil, astutils.NotAnOrderedMap(n.Value)
		}
	}
	node, _ := ast.Unwrap(n.Value).(*ast.SequenceNode)
	if err := astutils.RefuseOrderedMapDuplicates(node); err != nil {
		return nil, err
	}

	var m orderedBuilder
	for _, entry := range seq {
		one, _ := oneEntryOf(entry)
		if err := m.refuseFloatCollision(one.Key, allowRepeats, n.GetToken()); err != nil {
			return nil, err
		}
		if err := m.set(one.Key, one.Value); err != nil {
			return nil, err
		}
	}

	return MapSliceSeq(m.value()), nil
}
