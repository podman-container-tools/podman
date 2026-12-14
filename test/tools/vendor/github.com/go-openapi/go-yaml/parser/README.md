# parser

The parser reads the tokens of the scanner and builds the nodes of package `ast`, as a tree (`Parse`) or one node at a
time (`Walk`).

This document is the maintainer's companion: it holds the reasons, the rejected alternatives and the measurements
that the code comments leave out. Numbers carry the date they were measured; re-measure before quoting one.

## State through the descent

`context` is passed by value. It is six words: `tokenRef`, `path`, the two flow flags packed with `depth`, `arena`,
`lineComments` and `keyBase`. Copying it costs less than the heap allocation and collection a pointer would need.

`tokenRef` is the one pointer the contexts share, because the position in a run must move for every reader of it.
`Parser.refs` holds one per depth. The parse is depth first, so at most one group is being read at each depth: a
document nested N deep costs N references however many groups it holds. They are held by pointer so that growing the
slice does not move a reference already handed out.

`tokenRef.at` runs about five times per token (September 2026). Its slow path, `draw`, is a separate function so that
`at` stays inlined. `idx`, `cur` and `held` come first in the struct so that the fast path reads one cache line: with
`held` at offset 64, the fast path straddled two.

The descent state that mapping, sequence and the property rules all read (`descentState`, `anchorTable`) sits on the
`Parser` and not on `context`, so no step passes it down.

## Siblings are a loop

`parseMap` reads its entries in a loop over `parseMapEntry`. It used to recurse once per sibling, building a whole
`MappingNode` at every level and keeping only its `Values`: a mapping of N keys cost N recursions and slice
concatenations summing to O(N²). `TestParseScalesLinearlyInWidth` (`scaling_test.go`) holds the cost per entry flat
over a 16x range of widths; the recursive version moved it by a factor of nine.

The loop also explains one branch in `parseMap`: a foot comment goes to the last entry. Under recursion the innermost
call held exactly one value, so the attribution came for free; the loop has to choose it to keep it the same.

`descentState.entries` and `seqEntries` hold the entries of every open collection, innermost last. Each collection
copies its run out once, at its final length. Growing each collection's slice an entry at a time was 96-99% of what
`runtime.growslice` copied during a parse: 1,385K of 1,389K on canada_geometry (September 2026).

## A built token stays out of the run

`createImplicitNullToken` and `resolveTimestamp` build tokens that the source does not hold. Neither is put into the
run: the node built from it is its only reader, and a token in the run would be read again by the descent. There is no
`insertToken` for that reason.

## Where a check sits

- `maxNesting` caps the depth in the parser, though the parse reads any depth. The decoder builds a Go value by
  recursion, and `[` written 10,000 times is 10 KB. Capping it here stops the walk, the tree decoder and `ToJSON` at
  the same level of the same document.
- Whether `<<` is a merge key depends on the YAML version, and the parser decides it (`mergeKeysInForce`). The scanner
  cannot: a `%TAG` line can repoint the `!!` handle, and the scanner never reads one.
- A repeated key is recorded in the `key.Ledger`, not refused at once. A document that cannot be parsed cannot be
  linted, rendered or colorized either, so the reader decides (`ast.FirstRefused`).

## Naming a collection key

A collection key gets no name while its entry is read, because it holds nothing yet. `recordBuiltKeyOnce` names it
once the entry is complete. Naming one earlier was tried three ways, and all three were wrong:

- the first token names every sequence key `[` and every block mapping key `:`;
- no name at all stops the check, and the walk then folds a repeat's two entries into one and drops the first value;
- the source text reads `[a]` and `[ a ]` as two keys, which the walk folds anyway: the same dropped value.

A collection key has no path either: neither YAMLPath nor JSON Pointer can spell one.

## The walk's memory

A walk holds the tokens from the tape's tail to the scanner. `readTo` sets the tail from the outermost run, not from
the token in hand: a descent deep in a document still holds the tokens of every level it is inside, and
`parseMapEntry` reads its key's group again after parsing the value.

`holdRun` and `releaseRun` keep the chunk where a construct began, one chunk per open level, so what a walk holds grows
with depth, not length. The pair takes a sequence number instead of returning an undo func: a closure escapes, and on
citm_catalog those closures came to about 1 MB, 14% of what the conversion allocated (September 2026).

`releaseSkipped` moves the tail for a node the visitor skipped. Without it, a visitor that skipped the root or stopped
the walk held every token to the end of the stream: on 20,000 flat keys that doubled the bytes a walk allocated and
multiplied its allocations by 4.6.

The node arena is rewound once a node has been handed over, so a later node takes its cell. Two rules follow:

- never key a map on a node pointer across a walk. Over 12,597 corpus documents, a map keyed on `ast.Node` counted
  5,226 nodes as handed over twice; `transform` found 610 of 88,473 pieces carrying a node that had moved. Return
  `ErrKeepNode` to keep a node.
- `keepAnchorIdentity` records an anchored node when its anchor closes, the last moment the node is whole. Taken later,
  `AliasNode.Target` points at a reused cell, and `&a [a, b]` read back as `seq()`.

## Reading one token at a time

`reader.fill` feeds the grouper one token at a time. The grouping is a state machine, so nothing waits in a batch. The
batch version kept a slice of tokens waiting to be grouped, a second slice for the last run's groups, and copied one
into the other on every fill. Feeding one token also means the scanner is never read further than the descent asked,
so a stage can ask the scanner about the token in hand.

The grouper holds a window back to the start of any flow collection still open, because that collection may yet close
and stand as a key. `groupingHeld` (`grouping_test.go`) measures it: a block mapping of 50,000 keys holds a handful of
tokens, and a flow sequence of 30,000 members holds every token. This is the one hold in a walk that grows with the
length of a document.
