// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package ast

import (
	"fmt"
	"slices"
	"strings"

	"github.com/go-openapi/go-yaml/token"
)

// SortKeys sorts the entries of every mapping under n by key, and edits the tree in place; pass a [Clone] of n to
// keep n as it was.
//
// Keys compare by [KeyName] as strings, the order the encoder gives a Go map's keys: "10" sorts before "9", and
// "!!float 1" sorts as "1.0". A key with no name, a sequence or a mapping, compares by its text. The sort is stable,
// so two keys of one name keep their order, and "<<" sorts like any other key: where a merge stands does not change
// what it brings in.
//
// An entry keeps its comments, the one above it included. A comment above a blank line over the first entry stays at
// the top of the mapping, the blank line under it, and the comment after its last entry stays at the bottom.
//
// An alias that sorts above the node it names changes places with that node, so the "&x" still comes first, at any
// depth: "b: {k: &x 1}" over "a: *x" sorts to "a: &x 1" over "b: {k: *x}". Every alias reads back the node it named,
// and an anchor declared twice under one name is renamed, "x" to "x-2", where the new order would bind an alias to
// the other one.
//
// A mapping already in order is left as it is. A sorted tree renders with [Renderer.Render]. [Renderer.Verbatim]
// writes it only where no mapping moved, and returns [ErrMove] for a block mapping that did, or [ErrRemove] for a
// flow one, whose entries share a line.
func SortKeys(n Node) {
	Walk(keySorter{}, n)
	anchorsFirst(n)
}

// anchorsFirst moves an anchored node above the aliases that name it, where sorting put an alias first.
//
// It walks n in the order the renderer writes it. At an alias whose anchored node it has not passed yet, the two
// change places: the node with its "&x" goes where the alias stood, and the alias where the node stood. The walk goes
// on into the node at its new place, so the anchors and aliases inside it, at any depth, are handled the same way.
// "b: {k: &x 1}" over "a: *x" sorts to "a: &x 1" over "b: {k: *x}".
//
// The aliases keep their targets, so the anchors are renamed where two of them share a name and the new order would
// bind an alias to the wrong one.
func anchorsFirst(n Node) {
	moves := anchorMoves{
		unit:   make(map[Node]Node),
		anchor: make(map[Node]*AnchorNode),
		place:  make(map[Node]func(Node)),
		passed: make(map[Node]bool),
	}
	moves.index(n, func(Node) {})
	if len(moves.anchor) == 0 {
		return
	}
	moves.walk(n, func(Node) {})
	moves.rebind(n)
}

// anchorMoves holds what anchorsFirst knows of the anchored nodes under the root.
type anchorMoves struct {
	// unit maps every node of an anchored property chain to the chain's outer node, the one that fills a slot:
	// [AliasNode.Target] names the anchor's value or the tag around it.
	unit map[Node]Node
	// anchor maps a chain's outer node to its anchor.
	anchor map[Node]*AnchorNode
	// place sets the slot a chain's outer node stands in.
	place map[Node]func(Node)
	// passed holds the chains the walk has gone through.
	passed map[Node]bool
	// moved records whether a swap took place.
	moved bool
}

// index records the place of every anchored chain under n, n included.
func (m *anchorMoves) index(n Node, set func(Node)) {
	if anchor := chainAnchor(n); anchor != nil {
		m.anchor[n] = anchor
		m.place[n] = set
		for link := n; link != nil; link = propertyValue(link) {
			m.unit[link] = n
		}
		n = chainEnd(n)
	}
	eachSlot(n, m.index)
}

// walk swaps an alias met before its anchored node with that node, then goes on under n.
func (m *anchorMoves) walk(n Node, set func(Node)) {
	if alias, ok := n.(*AliasNode); ok {
		unit := m.unit[alias.Target]
		if unit == nil || m.passed[unit] {
			return
		}
		m.place[unit](alias)
		set(unit)
		m.place[unit] = set
		m.moved = true
		n = unit
	}
	if _, ok := m.anchor[n]; ok {
		m.passed[n] = true
		n = chainEnd(n)
	}
	eachSlot(n, m.walk)
}

// rebind renames the anchors where a name is declared twice and an alias would no longer read back the node it named.
func (m *anchorMoves) rebind(n Node) {
	if !m.moved {
		return
	}
	var (
		bound    = make(map[string]Node)
		misbound bool
		visit    func(Node, func(Node))
	)
	visit = func(n Node, _ func(Node)) {
		if alias, ok := n.(*AliasNode); ok && bound[propertyName(alias.Value)] != m.unit[alias.Target] {
			misbound = true
		}
		if anchor, ok := m.anchor[n]; ok {
			bound[propertyName(anchor.Name)] = n
			n = chainEnd(n)
		}
		eachSlot(n, visit)
	}
	visit(n, nil)
	if !misbound {
		return
	}

	taken := make(map[string]bool)
	for _, anchor := range m.anchor {
		taken[propertyName(anchor.Name)] = true
	}
	declared := make(map[string]bool)
	visit = func(n Node, _ func(Node)) {
		if anchor, ok := m.anchor[n]; ok {
			name := propertyName(anchor.Name)
			if declared[name] {
				name = freshName(name, taken)
				_ = anchor.SetName(name)
			}
			declared[name] = true
			n = chainEnd(n)
		}
		if alias, ok := n.(*AliasNode); ok {
			if anchor := m.anchor[m.unit[alias.Target]]; anchor != nil {
				_ = alias.SetName(propertyName(anchor.Name))
			}
		}
		eachSlot(n, visit)
	}
	visit(n, nil)
}

// freshName returns name with the first numeric suffix no anchor takes, and takes it.
func freshName(name string, taken map[string]bool) string {
	for i := 2; ; i++ {
		fresh := fmt.Sprintf("%s-%d", name, i)
		if !taken[fresh] {
			taken[fresh] = true

			return fresh
		}
	}
}

// propertyName returns the name an anchor declares or an alias writes, as [AnchorNode.SetName] and
// [AliasNode.SetName] leave it.
func propertyName(name Node) string {
	switch node := name.(type) {
	case nil:
		return ""
	case *StringNode:
		return node.Value
	default:
		if tk := node.GetToken(); tk != nil {
			return tk.Value
		}

		return ""
	}
}

// chainAnchor returns the anchor in the chain of tags and anchors n opens, or nil.
func chainAnchor(n Node) *AnchorNode {
	for link := n; link != nil; link = propertyValue(link) {
		if anchor, ok := link.(*AnchorNode); ok {
			return anchor
		}
	}

	return nil
}

// chainEnd returns the last link of the chain of tags and anchors n opens: n itself for any other node, and nil for
// a property on an empty node.
func chainEnd(n Node) Node {
	for {
		value := propertyValue(n)
		if value == nil {
			if _, isProperty := n.(*AnchorNode); isProperty {
				return nil
			}
			if _, isProperty := n.(*TagNode); isProperty {
				return nil
			}

			return n
		}
		n = value
	}
}

// propertyValue returns the node a tag or an anchor stands on, or nil for any other node.
func propertyValue(n Node) Node {
	switch node := n.(type) {
	case *AnchorNode:
		return node.Value
	case *TagNode:
		return node.Value
	default:
		return nil
	}
}

// eachSlot calls fn for each child of n, in the order the renderer writes them, with a function that puts another
// node in the child's place.
func eachSlot(n Node, fn func(Node, func(Node))) {
	switch node := n.(type) {
	case *DocumentNode:
		if node.Body != nil {
			fn(node.Body, func(v Node) { node.Body = v })
		}
	case *TagNode:
		if node.Value != nil {
			fn(node.Value, func(v Node) { node.Value = v })
		}
	case *AnchorNode:
		if node.Value != nil {
			fn(node.Value, func(v Node) { node.Value = v })
		}
	case *MappingKeyNode:
		if node.Value != nil {
			fn(node.Value, func(v Node) { node.Value = v })
		}
	case *MappingNode:
		for _, entry := range node.Values {
			eachSlot(entry, fn)
		}
	case *MappingValueNode:
		if node.Key != nil {
			fn(node.Key, func(v Node) { node.Key = asKey(v) })
		}
		if node.Value != nil {
			fn(node.Value, func(v Node) { node.Value = v })
		}
	case *SequenceNode:
		for i, value := range node.Values {
			fn(value, func(v Node) {
				if i < len(node.Entries) && node.Entries[i] != nil && node.Entries[i].Value == node.Values[i] {
					node.Entries[i].Value = v
				}
				node.Values[i] = v
			})
		}
	}
}

// asKey returns n as a key: itself where it can stand before a ":" on its line, or under an explicit "?" key.
func asKey(n Node) MapKeyNode {
	if key, ok := n.(MapKeyNode); ok && fitsAnImplicitKey(n) {
		return key
	}
	explicit := MappingKey(token.New("?", "?", n.GetToken().Position))
	explicit.Value = n

	return explicit
}

type keySorter struct{}

func (s keySorter) Visit(n Node) Visitor {
	mapping, ok := n.(*MappingNode)
	if !ok || len(mapping.Values) < 2 {
		return s
	}
	values := mapping.Values
	byName := func(a, b *MappingValueNode) int { return strings.Compare(sortName(a.Key), sortName(b.Key)) }
	if slices.IsSortedFunc(values, byName) {
		// Left untouched, so [Renderer.Verbatim] still writes the mapping as the document did.
		return s
	}

	// The comments above a blank line over the first entry, and the foot of the last, belong to the mapping and
	// not to the entry: they stay at the top and at the bottom.
	var top, foot *CommentGroupNode
	if !mapping.IsFlowStyle {
		top = takeTopComments(values[0])
		foot, values[len(values)-1].FootComment = values[len(values)-1].FootComment, nil
	}

	slices.SortStableFunc(values, byName)

	if top != nil {
		first := values[0]
		// The blank line under the top comments goes with them, onto the entry now first.
		if tk := firstToken(first); tk != nil {
			tk.SetBlankLineAbove(true)
		}
		if first.Comment != nil {
			top.Comments = append(top.Comments, first.Comment.Comments...)
		}
		first.Comment = top
	}
	if foot != nil {
		last := values[len(values)-1]
		if last.FootComment != nil {
			foot.Comments = append(last.FootComment.Comments, foot.Comments...)
		}
		last.FootComment = foot
	}

	return s
}

// takeTopComments removes and returns the comments above the last blank line in the head comment of entry, or nil.
// It takes the blank line too: the token below it no longer has one above.
func takeTopComments(entry *MappingValueNode) *CommentGroupNode {
	head := entry.Comment
	if head == nil || len(head.Comments) == 0 {
		return nil
	}
	if tk := entry.Key.GetToken(); tk != nil && tk.BlankLineAbove() {
		tk.SetBlankLineAbove(false)
		entry.Comment = nil

		return head
	}
	for i := len(head.Comments) - 1; i > 0; i-- {
		if tk := head.Comments[i].Token; tk != nil && tk.BlankLineAbove() {
			tk.SetBlankLineAbove(false)
			top := &CommentGroupNode{Comments: slices.Clone(head.Comments[:i])}
			head.Comments = head.Comments[i:]

			return top
		}
	}

	return nil
}

// firstToken returns the token the renderer writes first for entry: its first head comment, or its key.
func firstToken(entry *MappingValueNode) *token.Token {
	if entry.Comment != nil && len(entry.Comment.Comments) > 0 {
		return entry.Comment.Comments[0].Token
	}

	return entry.Key.GetToken()
}

// sortName returns the text a key sorts by.
func sortName(key MapKeyNode) string {
	if name, kind := KeyName(key); kind != token.KeyOther || name != "" {
		return name
	}

	return key.String()
}
