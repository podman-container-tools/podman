// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package astutils

import (
	"github.com/go-openapi/go-yaml/ast"
	"github.com/go-openapi/go-yaml/internal/limits"
	"github.com/go-openapi/go-yaml/token"
)

// MergeCost holds what reading a node costs in merges. See [limits.Merges].
type MergeCost struct {
	// Source counts the entries a "<<" reads when it names the node: one for the mapping and one for each entry
	// written in it. A sequence adds up its elements. It is 0 for a scalar.
	Source int
	// Held counts the entries read by every "<<" under the node, through the aliases.
	Held int
}

// Merged returns the cost of a "<<" that names the node.
func (c MergeCost) Merged() int { return limits.Add(c.Source, c.Held) }

// AliasMeter measures what the aliases of a tree cost, without expanding them.
//
// It measures each aliased node once, so a chain of aliases takes a time proportional to the tree.
// Make one with [NewAliasMeter]. The nodes must not change while the meter is in use.
type AliasMeter struct {
	target func(*ast.AliasNode) ast.Node
	merges map[ast.Node]MergeCost
	values map[ast.Node]int
	// written holds what AliasValues returns for each aliased node, the node included.
	written map[ast.Node]int
	// last holds a copy of the token of the last alias measured: a walk recycles the alias after.
	last token.Token
}

// NewAliasMeter returns a meter that finds the node named by an alias with target. target returns nil for none.
func NewAliasMeter(target func(*ast.AliasNode) ast.Node) *AliasMeter {
	return &AliasMeter{target: target}
}

// LastAlias returns the token of the last alias measured by [AliasMeter.MergeCost] or [AliasMeter.AliasValues], for the error past a limit.
// Reset keeps it. A document without an alias costs less than its size, and never goes past a limit by itself.
func (m *AliasMeter) LastAlias() *token.Token {
	tk := m.last

	return &tk
}

// Reset forgets every node measured.
func (m *AliasMeter) Reset() {
	clear(m.merges)
	clear(m.values)
	clear(m.written)
}

// MergeCost returns what the merges under node cost. An alias costs as much as the node it names.
func (m *AliasMeter) MergeCost(node ast.Node) MergeCost {
	var cost MergeCost
	switch n := node.(type) {
	case *ast.AnchorNode:
		return m.MergeCost(n.Value)
	case *ast.TagNode:
		return m.MergeCost(n.Value)
	case *ast.AliasNode:
		target := m.target(n)
		if target == nil {
			return cost
		}
		defer m.setLast(n)
		if known, measured := m.merges[target]; measured {
			return known
		}
		if m.merges == nil {
			m.merges = make(map[ast.Node]MergeCost)
		}
		// An alias inside the node it names finds this zero, which ends the recursion.
		m.merges[target] = cost
		cost = m.MergeCost(target)
		m.merges[target] = cost
	case *ast.SequenceNode:
		for _, value := range n.Values {
			one := m.MergeCost(value)
			cost.Source = limits.Add(cost.Source, one.Source)
			cost.Held = limits.Add(cost.Held, one.Held)
		}
	case *ast.MappingNode:
		cost.Source = 1 + len(n.Values)
		for _, entry := range n.Values {
			cost.Held = limits.Add(cost.Held, m.entryCost(entry))
		}
	case *ast.MappingValueNode:
		cost = MergeCost{Source: 2, Held: m.entryCost(n)}
	}

	return cost
}

// TargetValues returns the number of values under target, a node named by an alias, as [CountValues] counts them.
func (m *AliasMeter) TargetValues(target ast.Node) int {
	if known, measured := m.values[target]; measured {
		return known
	}
	if m.values == nil {
		m.values = make(map[ast.Node]int)
	}
	count := CountValues(target)
	m.values[target] = count

	return count
}

// AliasValues returns the number of values written for the aliases under node when node is written out in full.
//
// It follows the aliases inside the nodes they name, and counts each node every time it is written.
func (m *AliasMeter) AliasValues(node ast.Node) int {
	switch n := node.(type) {
	case *ast.AnchorNode:
		return m.AliasValues(n.Value)
	case *ast.TagNode:
		return m.AliasValues(n.Value)
	case *ast.AliasNode:
		target := m.target(n)
		if target == nil {
			return 0
		}
		defer m.setLast(n)
		if known, measured := m.written[target]; measured {
			return known
		}
		if m.written == nil {
			m.written = make(map[ast.Node]int)
		}
		// As in MergeCost, an alias inside the node it names finds this zero.
		m.written[target] = 0
		count := limits.Add(m.TargetValues(target), m.AliasValues(target))
		m.written[target] = count

		return count
	case *ast.SequenceNode:
		var count int
		for _, value := range n.Values {
			count = limits.Add(count, m.AliasValues(value))
		}

		return count
	case *ast.MappingNode:
		var count int
		for _, entry := range n.Values {
			count = limits.Add(count, m.AliasValues(entry.Value))
		}

		return count
	case *ast.MappingValueNode:
		return m.AliasValues(n.Value)
	default:
		return 0
	}
}

func (m *AliasMeter) setLast(n *ast.AliasNode) {
	if tk := n.GetToken(); tk != nil {
		m.last = *tk
	}
}

func (m *AliasMeter) entryCost(entry *ast.MappingValueNode) int {
	cost := m.MergeCost(entry.Value)
	if entry.Key != nil && entry.Key.IsMergeKey() {
		return cost.Merged()
	}

	return cost.Held
}

// CountValues counts the scalars, the sequences and the mappings under node, node included.
//
// It does not count the keys of a mapping, nor the anchors and the tags written on a value.
// It counts nothing for an alias, and does not follow it.
func CountValues(node ast.Node) int {
	switch n := node.(type) {
	case *ast.AliasNode:
		return 0
	case *ast.AnchorNode:
		return CountValues(n.Value)
	case *ast.TagNode:
		return CountValues(n.Value)
	case *ast.MappingKeyNode:
		return CountValues(n.Value)
	case *ast.SequenceNode:
		count := 1
		for _, value := range n.Values {
			count += CountValues(value)
		}

		return count
	case *ast.MappingNode:
		count := 1
		for _, entry := range n.Values {
			count += CountValues(entry.Value)
		}

		return count
	case *ast.MappingValueNode:
		return 1 + CountValues(n.Value)
	default:
		return 1
	}
}

// CountText adds up the bytes of the tokens under node. It counts nothing for the node an alias names.
func CountText(node ast.Node) int {
	var n textCount
	ast.Walk(&n, node)

	return int(n)
}

type textCount int

func (c *textCount) Visit(node ast.Node) ast.Visitor {
	if tk := node.GetToken(); tk != nil {
		*c += textCount(len(tk.Value))
	}

	return c
}

// IsValue reports whether node is a scalar, a sequence or a mapping, and not a property or an alias around one.
func IsValue(node ast.Node) bool {
	switch node.(type) {
	case *ast.AliasNode, *ast.AnchorNode, *ast.TagNode, *ast.MappingKeyNode, *ast.CommentGroupNode:
		return false
	default:
		return true
	}
}
