// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package ast

import (
	"errors"
	"fmt"
	"slices"
)

// ErrMergeRefused is returned by [FoldMerges] for a "<<" entry whose value is neither a mapping nor a sequence of
// mappings: [MergeOf] returns [Refused] for it.
var ErrMergeRefused = errors.New("the merge names no mapping")

// FoldMerges replaces each "<<" entry under n that merges with the entries it brings in, and edits the tree in place;
// pass a [Clone] of n to keep n as it was.
//
// A mapping keeps its own entries first, in order, then gains each merged key it does not hold yet, earlier sources
// first, as [github.com/go-openapi/go-yaml/codec.ToJSON] reads it. A source's own "<<" is folded the same way. A
// merged entry is a [Clone] without its comments, which stay where the source wrote them. Where a merge folds, a
// repeated key of the mapping's own keeps its first entry. A mapping without a merge is left as it is.
//
// A "<<" that does not merge -- written bare without [github.com/go-openapi/go-yaml/parser.WithMergeKeys] under YAML
// 1.2 -- is an ordinary key, and stays.
//
// FoldMerges returns [ErrMergeRefused] for a "<<" that names no mapping, and [ErrAliasCycle] for a merge whose source
// holds it. The tree may be partly folded when it returns an error.
func FoldMerges(n Node) error {
	f := folder{folding: &folding{dropped: make(map[Node]bool)}}
	Walk(f, n)
	if f.err != nil || len(f.dropped) == 0 {
		return f.err
	}

	// A source written in place can carry an anchor, as in "<<: &m {...}", and a later "*m" names it. The fold
	// removed the anchor, so each alias of a removed node becomes a copy of it.
	ex := expansion{
		budget:    aliasBudget(countNodes(n)),
		expanding: make(map[Node]bool),
		only:      f.dropped,
	}
	_, err := ex.node(n)

	return err
}

type folding struct {
	err error
	// dropped holds every node under the "<<" entries the fold removed.
	dropped map[Node]bool
}

// folder walks the tree.
type folder struct {
	*folding
}

func (f folder) Visit(n Node) Visitor {
	if f.err != nil {
		return nil
	}
	mapping, isMapping := n.(*MappingNode)
	if !isMapping {
		return f
	}
	entries, merged, err := mergedEntries(mapping.Values)
	if err != nil {
		f.err = err

		return nil
	}
	if merged == nil {
		return f
	}
	for _, entry := range mapping.Values {
		if MergeOf(entry).Verdict == Folds {
			Walk(nodeSet(f.dropped), entry.Value)
		}
	}
	for i, entry := range entries {
		if merged[entry] {
			copied, _ := Clone(entry).(*MappingValueNode)
			dropComments(copied)
			entries[i] = copied
		}
	}
	// Walk reads Values once Visit returns, so it walks the folded entries and folds a merge nested in a copy.
	mapping.Values = entries

	return f
}

// nodeSet collects every node a walk visits.
type nodeSet map[Node]bool

func (s nodeSet) Visit(n Node) Visitor {
	s[n] = true

	return s
}

// base returns the fields every node embeds, for a walk that clears them on any node.
func (n *BaseNode) base() *BaseNode { return n }

// dropComments removes every comment under n.
func dropComments(n Node) {
	Walk(commentDropper{}, n)
}

type commentDropper struct{}

func (commentDropper) Visit(n Node) Visitor {
	switch node := n.(type) {
	case *CommentGroupNode, *CommentNode:
		return nil
	case *MappingNode:
		node.StartComment, node.FootComment = nil, nil
	case *MappingValueNode:
		node.LineComment, node.FootComment = nil, nil
	case *SequenceNode:
		node.StartComment, node.FootComment = nil, nil
		clear(node.ValueHeadComments)
		for _, entry := range node.Entries {
			if entry != nil {
				entry.HeadComment, entry.LineComment = nil, nil
				entry.BaseNode.HeadComment, entry.Comment = nil, nil
			}
		}
	}
	if carrier, ok := n.(interface{ base() *BaseNode }); ok {
		b := carrier.base()
		b.Comment, b.HeadComment = nil, nil
	}

	return commentDropper{}
}

// mergedEntries replaces each "<<" entry that merges with the entries it brings in, as ToJSON does: the mapping's own
// entries first, in order, then each merged key no entry holds yet, earlier sources first. A source's own "<<" is
// expanded the same way. merged marks the entries a merge brought in. A mapping without a merge comes back as it is.
//
// A "<<" that does not merge -- written bare without [github.com/go-openapi/go-yaml/parser.WithMergeKeys] under YAML
// 1.2 -- is an ordinary key, and is written "<<".
func mergedEntries(entries []*MappingValueNode) ([]*MappingValueNode, map[*MappingValueNode]bool, error) {
	return mergeWithin(entries, make(map[MapNode]bool))
}

// mergeWithin is mergedEntries for a source being expanded. merging holds the sources open, to stop a merge that
// reaches back into itself.
func mergeWithin(
	entries []*MappingValueNode, merging map[MapNode]bool,
) ([]*MappingValueNode, map[*MappingValueNode]bool, error) {
	if !slices.ContainsFunc(entries, func(e *MappingValueNode) bool { return MergeOf(e).Verdict != NotAMerge }) {
		return entries, nil, nil
	}

	var (
		out     []*MappingValueNode
		names   = make(map[string]bool)
		merged  = make(map[*MappingValueNode]bool)
		sources []MapNode
	)
	for _, entry := range entries {
		merge := MergeOf(entry)
		switch merge.Verdict {
		case Folds:
			sources = append(sources, merge.Sources...)
		case Refused:
			return nil, nil, fmt.Errorf("%w: %s", ErrMergeRefused, entry.Key)
		default:
			name, err := scalarText(entry.Key)
			if err != nil {
				return nil, nil, err
			}
			if !names[name] {
				names[name] = true
				out = append(out, entry)
			}
		}
	}
	for _, src := range sources {
		if merging[src] {
			return nil, nil, fmt.Errorf("%w: a merge reaches back into its own mapping", ErrAliasCycle)
		}
		merging[src] = true
		brought, _, err := mergeWithin(slices.Collect(src.Entries()), merging)
		delete(merging, src)
		if err != nil {
			return nil, nil, err
		}
		for _, entry := range brought {
			name, err := scalarText(entry.Key)
			if err != nil {
				return nil, nil, err
			}
			if !names[name] {
				names[name] = true
				merged[entry] = true
				out = append(out, entry)
			}
		}
	}

	return out, merged, nil
}
