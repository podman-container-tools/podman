// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package ast

import (
	"errors"
	"fmt"
	"slices"

	"github.com/go-openapi/go-yaml/internal/limits"
)

// ErrMergeRefused is returned by [FoldMerges] for a "<<" entry whose value is neither a mapping nor a sequence of
// mappings: [MergeOf] returns [Refused] for it.
var ErrMergeRefused = errors.New("the merge names no mapping")

// FoldMerges replaces each "<<" entry under n that merges with the entries it brings in, and edits the tree in place;
// pass a [Clone] of n to keep n as it was.
//
// A mapping keeps its own entries first, in order, then gains each merged key it does not hold yet, earlier sources
// first. A source's own "<<" is folded the same way. A merged entry is a [Clone] without its comments, which stay where
// the source wrote them. Where a merge folds, a repeated key of the mapping's own keeps its first entry. A mapping
// without a merge is left as it is.
//
// Keys are compared by type and value, as [KeyIdentity] does: 1 and 0x1 are one key, 1 and "1" are two. A key may be
// a collection, and an alias is compared as the node it names. A collection whose identity is too long or too deep to
// write is not compared, so a merged entry with that key is kept beside the mapping's own.
//
// A "<<" that does not merge -- written bare without [github.com/go-openapi/go-yaml/parser.WithMergeKeys] under YAML
// 1.2 -- is an ordinary key, and stays.
//
// FoldMerges returns [ErrMergeRefused] for a "<<" that names no mapping, [ErrAliasCycle] for a merge whose source
// holds it, and [ErrAliasBudget] for a tree whose merges read too many entries. The tree may be partly folded when it returns an error.
func FoldMerges(n Node) error {
	names := &foldKeyNames{targets: make(map[Node]string)}
	f := folder{folding: &folding{
		dropped: make(map[Node]bool),
		reader:  newMergeReader(countNodes(n), names.name),
	}}
	Walk(f, n)
	if f.err != nil || len(f.dropped) == 0 {
		return f.err
	}

	// A source written in place can carry an anchor, as in "<<: &m {...}", and a later "*m" names it. The fold
	// removed the anchor, so each alias of a removed node becomes a copy of it.
	ex := expansion{
		budget:    limits.Values(countNodes(n)),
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
	reader  *mergeReader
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
	entries, merged, err := f.reader.mergedEntries(mapping)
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

// mergeReader reads the entries a mapping holds once its "<<" entries are expanded.
type mergeReader struct {
	// read counts the entries read from merge sources, and budget bounds them. See limits.Merges.
	read, budget int
	// costs holds what the merges of each mapping cost to read. FoldMerges folds a source before the mappings that
	// name it, which then read it at no cost. Its cost still counts, so a chain of merges returns ErrAliasBudget
	// whether the fold starts at the document or at the last mapping of the chain.
	costs map[MapNode]int
	// name returns the text two keys are compared by, and false for a key to leave uncompared.
	name mergeKeyName
	// ids numbers the names, and keys holds the number of each key node read. A chain of merges reads a key many
	// times, and names it once.
	ids  map[string]int
	keys map[Node]int
}

// mergeKeyName returns the text a reader compares a key by. It returns false for a key that it cannot name, and an
// error for a key that it rejects.
type mergeKeyName func(key Node) (string, bool, error)

func newMergeReader(nodes int, name mergeKeyName) *mergeReader {
	return &mergeReader{
		budget: limits.Merges(nodes),
		costs:  make(map[MapNode]int),
		name:   name,
		ids:    make(map[string]int),
		keys:   make(map[Node]int),
	}
}

// unnamedKey is the number of a key that is not compared with any other.
const unnamedKey = -1

// keyID returns the number of a key. Two keys have the same number when they have the same name.
func (r *mergeReader) keyID(key Node) (int, error) {
	if id, known := r.keys[key]; known {
		return id, nil
	}
	name, named, err := r.name(key)
	if err != nil {
		return unnamedKey, err
	}
	id := unnamedKey
	if named {
		var known bool
		if id, known = r.ids[name]; !known {
			id = len(r.ids)
			r.ids[name] = id
		}
	}
	r.keys[key] = id

	return id, nil
}

// foldKeyNames names keys for [FoldMerges], by their [KeyIdentity].
//
// KeyIdentity leaves an alias unnamed. foldKeyNames reads the node the alias names through [AliasNode.Target].
type foldKeyNames struct {
	// targets holds the identity of each anchored node, so that a graph of aliases is read once.
	targets map[Node]string
	// depth counts the aliases being followed, one inside the other.
	depth int
}

func (f *foldKeyNames) name(key Node) (string, bool, error) {
	identity := keyIdentity(key, f.alias)

	return identity, !Unnamed(identity), nil
}

func (f *foldKeyNames) alias(alias *AliasNode) (string, bool) {
	if alias.Target == nil || f.depth >= maxIdentityDepth {
		return "", false
	}
	identity, known := f.targets[alias.Target]
	if !known {
		f.depth++
		identity = keyIdentity(alias.Target, f.alias)
		f.depth--
		if Unnamed(identity) {
			// Not recorded: the same node may have a name when it is read from fewer aliases.
			return "", false
		}
		f.targets[alias.Target] = identity
	}

	return identity, true
}

// mergedEntries replaces each "<<" entry that merges with the entries it brings in, as ToJSON does: the mapping's own
// entries first, in order, then each merged key no entry holds yet, earlier sources first. A source's own "<<" is
// expanded the same way. merged marks the entries a merge brought in. A mapping without a merge comes back as it is.
//
// A "<<" that does not merge -- written bare without [github.com/go-openapi/go-yaml/parser.WithMergeKeys] under YAML
// 1.2 -- is an ordinary key, and is written "<<".
func (r *mergeReader) mergedEntries(mapping MapNode) ([]*MappingValueNode, map[*MappingValueNode]bool, error) {
	return r.mergeWithin(mapping, make(map[MapNode]bool))
}

// mergeWithin is mergedEntries for a source being expanded. merging holds the sources open, to stop a merge that
// reaches back into itself.
func (r *mergeReader) mergeWithin(
	mapping MapNode, merging map[MapNode]bool,
) ([]*MappingValueNode, map[*MappingValueNode]bool, error) {
	entries := entriesOf(mapping)
	if !slices.ContainsFunc(entries, func(e *MappingValueNode) bool { return MergeOf(e).Verdict != NotAMerge }) {
		// A mapping already folded holds no merge any more.
		return entries, nil, r.count(r.costs[mapping])
	}
	before := r.read

	var (
		out     []*MappingValueNode
		held    = make(map[int]bool)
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
			id, err := r.keyID(entry.Key)
			if err != nil {
				return nil, nil, err
			}
			if id == unnamedKey || !held[id] {
				held[id] = true
				out = append(out, entry)
			}
		}
	}
	for _, src := range sources {
		if merging[src] {
			return nil, nil, fmt.Errorf("%w: a merge reaches back into its own mapping", ErrAliasCycle)
		}
		merging[src] = true
		brought, _, err := r.mergeWithin(src, merging)
		delete(merging, src)
		if err != nil {
			return nil, nil, err
		}
		if err := r.count(1 + len(brought)); err != nil {
			return nil, nil, err
		}
		for _, entry := range brought {
			id, err := r.keyID(entry.Key)
			if err != nil {
				return nil, nil, err
			}
			if id == unnamedKey || !held[id] {
				held[id] = true
				merged[entry] = true
				out = append(out, entry)
			}
		}
	}
	r.costs[mapping] = r.read - before

	return out, merged, nil
}

// count adds read to the entries read. It returns ErrAliasBudget past the budget.
func (r *mergeReader) count(read int) error {
	r.read += read
	if r.read > r.budget {
		return fmt.Errorf("%w: a chain of merges", ErrAliasBudget)
	}

	return nil
}
