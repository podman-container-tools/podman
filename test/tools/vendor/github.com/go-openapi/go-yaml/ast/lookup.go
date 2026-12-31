// SPDX-FileCopyrightText: Copyright 2026 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package ast

import (
	"errors"

	"github.com/go-openapi/go-yaml/internal/merges"
)

// Lookup returns the entry of node whose key is name, and nil where node holds no such key.
//
// node is a mapping, or an anchor, a tag or an alias standing on one: a value read from a document carries
// whatever the document wrote in front of it, and an alias is followed through [AliasNode.Target].
//
// Keys are compared by [KeyName], so a quoted key matches its text and "1" and 1 are one name. A "<<" brings
// keys in from elsewhere and Lookup does not read them; use [LookupMerged] for that.
func Lookup(node Node, name string) *MappingValueNode {
	return LookupIn(mappingOf(node), name)
}

// LookupIn is [Lookup] over a mapping already in hand, such as one of [MergeEntry.Sources].
func LookupIn(mapping MapNode, name string) *MappingValueNode {
	if mapping == nil {
		return nil
	}

	for _, entry := range entriesOf(mapping) {
		if key, _ := KeyName(entry.Key); key == name {
			return entry
		}
	}

	return nil
}

// LookupMerged returns the entry of node whose key is name, reading the mappings a "<<" brings in where
// node itself does not write the key.
//
// The mapping's own keys win, and among the merged ones an earlier "<<" beats a later one, which is what
// the merge type requires. A merged mapping may merge in turn, and is read the same way.
//
// A mapping named by several "<<" keys is read once: a key missing the first time is missing the next.
func LookupMerged(node Node, name string) *MappingValueNode {
	mapping := mappingOf(node)
	if mapping == nil {
		return nil
	}

	var (
		found *MappingValueNode
		seen  = make(map[MapNode]bool)
	)
	_ = merges.Fold([]MapNode{mapping}, func(src MapNode) ([]MapNode, error) {
		if seen[src] {
			return nil, nil
		}
		seen[src] = true
		if found = LookupIn(src, name); found != nil {
			return nil, errFound
		}
		var sources []MapNode
		for _, entry := range entriesOf(src) {
			sources = append(sources, MergeOf(entry).Sources...)
		}

		return sources, nil
	})

	return found
}

// errFound stops the fold of [LookupMerged].
var errFound = errors.New("found")

// mappingOf is the mapping node stands on, through the properties a document may write in front of it, and
// nil where node is not a mapping.
func mappingOf(node Node) MapNode {
	switch n := Unwrap(node).(type) {
	case *MappingNode:
		return n
	case *MappingValueNode:
		return n
	default:
		return nil
	}
}
