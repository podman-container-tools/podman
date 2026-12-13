// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package ast

import (
	"errors"
	"fmt"

	"github.com/go-openapi/go-yaml/token"
)

// ErrAliasBudget is returned by [ExpandAliases], and with [ErrKYAML] by a KYAML render, for a tree whose aliases
// expand to more nodes than its budget: 1024, and 32 for each node of the tree. A chain of aliases multiplies what it
// names, so a few hundred bytes of YAML can name hundreds of millions of nodes. The decoder bounds a decode by the
// same rule, counted in bytes.
var ErrAliasBudget = errors.New("the aliases expand to more nodes than the tree accounts for")

// ErrAliasCycle is returned by [ExpandAliases] for an alias inside the node it names, as in "&x [ *x ]": the
// expansion has no end.
var ErrAliasCycle = errors.New("an alias stands inside the node it names")

const (
	aliasBudgetFloor   = 1024
	aliasBudgetPerNode = 32
)

// ExpandAliases replaces every alias under n with a copy of the node it names, and removes every anchor, which no
// alias names any more. It edits the tree in place; pass a [Clone] of n to keep n as it was.
//
// An alias names the node [AliasNode.Target] holds, so the tree must come from a parse. A merge written "<<: *a"
// becomes "<<: {...}", which still merges.
//
// A copy keeps the comments inside the node it copies. At its root it takes the alias's comment, as in "b: *x # d",
// and drops the target's. An anchor's comment, as in "a: &x # c", moves to the entry's key, or to the value outside a
// mapping.
//
// ExpandAliases returns [ErrAliasCycle] for an alias inside the node it names, [ErrAliasBudget] for a tree whose
// aliases name too much, and an error for an alias with no target. The tree may be partly expanded when it returns
// an error.
func ExpandAliases(n Node) error {
	ex := expansion{
		budget:    aliasBudget(countNodes(n)),
		expanding: make(map[Node]bool),
	}
	_, err := ex.node(n)

	return err
}

type expansion struct {
	budget int
	// expanding holds the targets being copied, to find an alias inside the node it names.
	expanding map[Node]bool
	// only, where set, limits the expansion to the aliases of these targets, and keeps every anchor.
	only map[Node]bool
}

// node expands the aliases under n and returns what stands in n's place: n itself, an alias's copy of its target, or
// an anchor's value.
func (ex *expansion) node(n Node) (Node, error) {
	switch node := n.(type) {
	case *AliasNode:
		if ex.only != nil && !ex.only[node.Target] {
			return node, nil
		}

		return ex.alias(node)
	case *AnchorNode:
		if ex.only != nil {
			return node, ex.slot(&node.Value)
		}

		return ex.anchor(node)
	case *DocumentNode:
		return node, ex.slot(&node.Body)
	case *TagNode:
		return node, ex.slot(&node.Value)
	case *MappingKeyNode:
		return node, ex.slot(&node.Value)
	case *MappingNode:
		for _, entry := range node.Values {
			if err := ex.entry(entry); err != nil {
				return nil, err
			}
		}

		return node, nil
	case *MappingValueNode:
		return node, ex.entry(node)
	case *SequenceNode:
		for i, value := range node.Values {
			expanded, err := ex.node(value)
			if err != nil {
				return nil, err
			}
			node.Values[i] = expanded
			if i < len(node.Entries) && node.Entries[i] != nil && node.Entries[i].Value == value {
				node.Entries[i].Value = expanded
			}
		}

		return node, nil
	default:
		return n, nil
	}
}

// anchor returns the anchored value in the anchor's place. A comment written after the anchor, as in "- &x # c",
// moves to the value where the value has none. In a mapping, entry moves it to the key first.
func (ex *expansion) anchor(anchor *AnchorNode) (Node, error) {
	value, err := ex.node(anchor.Value)
	if err != nil || value == nil {
		return value, err
	}
	if comment := takeAnchorComment(anchor); comment != nil && value.GetComment() == nil {
		if err := value.SetComment(comment); err != nil {
			return nil, err
		}
	}

	return value, nil
}

// fitsAnImplicitKey reports whether n can stand before a ":" as it is: a scalar on one line, or a flow collection.
func fitsAnImplicitKey(n Node) bool {
	switch node := Unwrap(n).(type) {
	case *LiteralNode:
		return false
	case *MappingNode:
		return node.IsFlowStyle
	case *SequenceNode:
		return node.IsFlowStyle
	default:
		return true
	}
}

// takeAnchorComment removes and returns the comment written after an anchor's name. The parser hangs it on the name.
func takeAnchorComment(anchor *AnchorNode) *CommentGroupNode {
	if comment := TakeComment(anchor); comment != nil {
		return comment
	}
	if anchor.Name == nil {
		return nil
	}

	return TakeComment(anchor.Name)
}

func (ex *expansion) slot(field *Node) error {
	expanded, err := ex.node(*field)
	if err != nil {
		return err
	}
	*field = expanded

	return nil
}

func (ex *expansion) entry(entry *MappingValueNode) error {
	_, aliased := entry.Key.(*AliasNode)
	key, err := ex.node(entry.Key)
	if err != nil {
		return err
	}
	if aliased && !fitsAnImplicitKey(key) {
		// "*k : v" where k names a block scalar or a collection: the copy cannot stand before a ":" on its own line.
		explicit := MappingKey(token.New("?", "?", entry.Key.GetToken().Position))
		explicit.Value = key
		key = explicit
	}
	mapKey, isKey := key.(MapKeyNode)
	if !isKey {
		return fmt.Errorf("the alias %s names a %s, which cannot stand as a key", entry.Key, key.Type())
	}
	entry.Key = mapKey

	// "a: &x # c" holds the comment "a: # c" holds on its key.
	if anchor, isAnchor := entry.Value.(*AnchorNode); isAnchor && ex.only == nil && entry.Key.GetComment() == nil {
		if comment := takeAnchorComment(anchor); comment != nil {
			if err := entry.Key.SetComment(comment); err != nil {
				return err
			}
		}
	}

	return ex.slot(&entry.Value)
}

func (ex *expansion) alias(alias *AliasNode) (Node, error) {
	target := alias.Target
	if target == nil {
		return nil, fmt.Errorf("the alias %s names no node: build the tree with a parse", alias)
	}
	if ex.expanding[target] {
		return nil, fmt.Errorf("%w: %s", ErrAliasCycle, alias)
	}
	ex.budget -= countNodes(target)
	if ex.budget < 0 {
		return nil, fmt.Errorf("%w: at %s", ErrAliasBudget, alias)
	}

	ex.expanding[target] = true
	defer delete(ex.expanding, target)

	// The copy keeps the comments inside the target, and takes the alias's own at its root: a comment written beside
	// the anchored node describes that place, not this one.
	copied := Clone(target)
	TakeComment(copied)
	comment := alias.GetComment()
	if comment == nil && alias.Value != nil {
		comment = alias.Value.GetComment()
	}
	if comment != nil {
		if err := copied.SetComment(comment); err != nil {
			return nil, err
		}
	}

	return ex.node(copied)
}

// aliasBudget returns the nodes a tree of n nodes may expand to.
func aliasBudget(n int) int {
	return aliasBudgetFloor + aliasBudgetPerNode*n
}

// countNodes counts the nodes under n, n included. It does not follow an alias.
func countNodes(n Node) int {
	var c nodeCounter
	Walk(&c, n)

	return int(c)
}

type nodeCounter int

func (c *nodeCounter) Visit(Node) Visitor {
	*c++

	return c
}
