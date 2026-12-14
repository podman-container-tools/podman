// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package parser

import (
	"fmt"

	"github.com/go-openapi/go-yaml/ast"
	yamlerrors "github.com/go-openapi/go-yaml/errors"
	"github.com/go-openapi/go-yaml/parser/internal/group"
	"github.com/go-openapi/go-yaml/token"
)

// mappingValue builds a mapping entry and passes it to the onComplete hook, which is experimental.
//
// Every entry the parser builds goes through here, block and flow alike,
// so a consumer can fold entries without walking the tree.
func (p *Parser) mappingValue(ctx context, colon, entry *group.TapeToken, key ast.MapKeyNode, value ast.Node) (*ast.MappingValueNode, error) {
	if key != nil && key.IsMergeKey() {
		// What a "<<" in an "!!omap" entry names is a source of the entry's key.
		// A mapping recorded its keys as it was read; an alias is recorded here.
		p.recordAliasEntry(value)
		p.keys.UnmarkEntry()
	}
	if p.opts.jsonCompatible {
		if err := refuseCollectionKey(key); err != nil {
			return nil, err
		}
	}
	n, err := newMappingValueNode(ctx, colon, entry, key, value)
	if err == nil {
		p.recordBuiltKeyOnce(key)
		if p.opts.onComplete != nil {
			p.opts.onComplete(n)
		}
	}

	return n, err
}

// mergeKeysInForce reports whether a "<<" merges here: the merge key, tag:yaml.org,2002:merge, is a YAML 1.1 type,
// and [WithMergeKeys] turns it on under 1.2.
func (p *Parser) mergeKeysInForce() bool {
	return p.opts.mergeKeys || p.schemaInForce() == token.Schema11
}

// explicitMergeKey returns the "<<" a "?" at ctx encloses alone, where the merge key is in force, and nil otherwise.
//
// The merge type names the key "<<" whatever writes it, so "? <<" over ": *a" merges as "<<: *a" does.
// The scanner types "<<" a merge key only where a ':' follows it on its line, which "? <<" does in flow and not in block,
// so the plain "<<" is taken here too. A quoted "<<" is a string under any version, and a comment between the '?'
// and the key leaves the key to the ordinary path.
//
// The "<<" may carry an anchor and a tag, as an implicit one does: "? &a <<", "? !!merge <<", "? &a !!merge <<".
// "!!merge" names the merge key under any version, as [ast.TagNode.IsMergeKey] reads it; any other
// tag leaves "<<" the string it spells.
func (p *Parser) explicitMergeKey(ctx context) *group.TapeToken {
	tk := ctx.nextToken()
	if tk == nil {
		return nil
	}
	if tk.Group != nil {
		if merge, tagged := p.mergeKeyUnderProperties(tk); merge && (tagged || p.mergeKeysInForce()) {
			return tk
		}

		return nil
	}
	if !p.mergeKeysInForce() {
		return nil
	}
	switch tk.Type() {
	case token.MergeKeyType:
		return tk
	case token.StringType:
		if tk.RawToken().Value == "<<" {
			return tk
		}
	default:
		// nothing to do
	}

	return nil
}

// mergeKeyUnderProperties reports whether tk is an anchor or a tag standing on a "<<", and whether one of the tags is
// "!!merge". It reports no merge key under any other tag.
func (p *Parser) mergeKeyUnderProperties(tk *group.TapeToken) (merge, tagged bool) {
	for tk.Group != nil && tk.Group.Len() == 2 {
		switch tk.GroupType() {
		case group.TokenGroupAnchor:
			tk = tk.Group.At(1)
		case group.TokenGroupScalarTag:
			// Resolved first, so "!!merge", "!<tag:yaml.org,2002:merge>" and a declared handle all name it.
			uri := p.resolveTag(tk.Group.At(0).RawToken().Value)
			if name, known := token.ReservedTagOf(uri); !known || name != token.MergeTag {
				return false, false
			}
			tagged = true
			tk = tk.Group.At(1)
		default:
			return false, false
		}
	}
	if tk.Group != nil {
		return false, false
	}

	return tk.Type() == token.MergeKeyType || group.IsPlainMergeSpelling(tk), tagged
}

// parseExplicitMergeKey builds the merge key a "?" encloses, as the value of key.
//
// Nothing goes to the walk here. The caller hands the whole key over once this returns, so a reader meets a
// MappingKeyNode that says it is the merge key, where it meets "<<:" -- before the value, and with nothing inside
// to read. Handed over as it opens, as parseMapKey hands any other "?", the key held nothing yet, and the walk,
// ToJSON and the tokens took it for an ordinary key.
func (p *Parser) parseExplicitMergeKey(ctx context, g *group.TokenGroup, key *ast.MappingKeyNode) (ast.MapKeyNode, error) {
	ctx.goNext() // Skip the '?'.
	// The merge key is read quietly, and the caller's handKey hands the "?" over whole, the merge key inside it, as
	// for "{? <<: *a}". Read aloud, "? !!merge <<" handed the tag over as the key, then nothing for the "?", and a
	// walk reading keys by their token disagreed with the tree.
	loud := p.quiet()
	value, err := p.explicitMergeKeyNode(ctx, ctx.currentToken())
	loud()
	if err != nil {
		return nil, err
	}
	ctx.goNext()
	if left := unreadInGroup(ctx); left != nil {
		return nil, yamlerrors.NewSyntax("an explicit key names one node, and this stands past it", left.RawToken())
	}
	// As parseMapKey does: the comment closing the line of the '?' goes to the key's own node.
	if cm := key.GetComment(); cm != nil && value.GetComment() == nil {
		ast.TakeComment(key)
		if err := value.SetComment(cm); err != nil {
			return nil, err
		}
	}
	key.Value = value
	key.SetPathNode(ctx.withChild(p, p.mapKeyText(value)).path)
	if err := p.validateMapKey(ctx, key, g.Last()); err != nil {
		return nil, err
	}

	return key, nil
}

// explicitMergeKeyNode builds the node of the "<<" at tk: a [ast.MergeKeyNode], or the anchor and tag nodes over one,
// as the parser builds "&a !!merge <<:" where a ':' follows on the line.
func (p *Parser) explicitMergeKeyNode(ctx context, tk *group.TapeToken) (ast.Node, error) {
	if tk.Group == nil {
		return newMergeKeyNode(ctx, tk)
	}

	// The scanner typed a block "<<" a string; it is the merge key here.
	inner := tk
	for inner.Group != nil && inner.Group.Len() == 2 {
		inner = inner.Group.At(1)
	}
	if group.IsPlainMergeSpelling(inner) {
		inner.RawToken().Type = token.MergeKeyType
	}

	return p.parseScalarValue(ctx, tk)
}

// refuseMergeKeyAlone rejects a "<<" written alone as a flow entry's key, where the merge key is in force.
//
// yaml.org/type/merge.html spells the merge key "<<" followed by its ':' and a value to merge,
// so "{a: 1, <<}" is not a merge. The scanner types the two characters MergeKeyType only when a ':' follows them,
// so the bare one arrives here as a plain string.
// Read as an ordinary key, it would resolve to a string beside entries where the same two characters merge.
//
// Only the plain spelling is rejected. Quoting makes it a string under any version,
// so {"<<": {x: 1}, "<<"} is an ordinary repeated key and is recorded as one.
// Under the core schema nothing merges and a bare "<<" is an ordinary key,
// so this returns nil and the duplicate check applies instead.
func (p *Parser) refuseMergeKeyAlone(key ast.MapKeyNode) error {
	if !p.mergeKeysInForce() {
		return nil
	}
	tk := key.GetToken()
	if tk == nil || tk.Type != token.StringType || tk.Value != "<<" {
		return nil
	}

	return yamlerrors.NewSyntax("merge key requires a ':' and a value to merge", tk)
}

// parseMapEntry parses exactly one "key: value" pair at keyTk.
//
// parseMap calls it once per entry, in a loop.
func (p *Parser) parseMapEntry(ctx context, keyTk *group.TapeToken) (*ast.MappingValueNode, error) {
	if keyTk.Group == nil {
		return nil, yamlerrors.NewSyntax(fmt.Sprintf("found %q where a mapping key is expected", keyTk.RawToken().Value), keyTk.RawToken())
	}

	// holdRun keeps the entry's own tokens, which are read again once the value under it is parsed.
	runSeq := keyTk.Seq()
	p.holdRun(runSeq)
	defer p.releaseRun(runSeq)
	if keyTk.GroupType() == group.TokenGroupMapKeyValue {
		node, err := p.parseMapKeyValue(ctx.withGroup(p, keyTk.Group), keyTk.Group, nil)
		if err != nil {
			return nil, err
		}
		ctx.goNext()
		if err := p.validateMapKeyValueNextToken(ctx, keyTk, ctx.currentToken()); err != nil {
			return nil, err
		}

		return node, nil
	}

	// The comment closing the line of the ':' goes to the key when the value starts below it, and to the value
	// otherwise, as newMappingValueNode decides once both are built. A walk has handed both over by then.
	colonComment := pendingComment{colon: keyTk.Group.Last()}
	keyPends := p.keyTakesColonComment(ctx, keyTk)
	var prev pendingComment
	if keyPends {
		prev = p.pendComment(colonComment)
	}
	p.markKey()
	key, err := p.parseMapKey(ctx.withGroup(p, keyTk.Group), keyTk.Group)
	if err != nil {
		return nil, err
	}
	// The key goes to the walk before its value is parsed: a writer needs it first,
	// and its token is still on the tape.
	p.handKey(ctx, key)
	if keyPends {
		p.tookComment(colonComment, prev)
	}
	ctx.goNext()

	valueTk := ctx.currentToken()
	sameLine := valueTk != nil && keyTk.Line() == valueTk.Line()
	if sameLine && valueTk.Type() == token.SequenceEntryType {
		return nil, yamlerrors.NewSyntax("a block sequence cannot start on the line of its key", valueTk.RawToken())
	}
	childCtx := p.valueContext(ctx, key)
	// Otherwise the comment goes to the value's first node, the null of "a: # c" among them. A key the visitor
	// skipped leaves its comment to newMappingValueNode, which gives it to the key.
	_, explicit := key.(*ast.MappingKeyNode)
	valuePends := p.walking() && !explicit && !keyPends
	if valuePends {
		prev = p.pendComment(colonComment)
	}
	value, err := p.explicitKeyValue(childCtx, keyTk, key)
	if valuePends {
		p.tookComment(colonComment, prev)
	}
	if err != nil {
		return nil, err
	}
	if p.walking() && p.walk.commentErr != nil {
		return nil, p.walk.commentErr
	}

	// A value on the key's own line settles the entry, so nothing indented under it belongs to this key.
	// The grouping gives this case no group of its own, so the condition is read off the tokens.
	if sameLine {
		if err := p.validateMapKeyValueNextToken(ctx, keyTk, ctx.currentToken()); err != nil {
			return nil, err
		}
	}

	// The entry's token is its ':'. An explicit key written with none, "? a" alone or "? []: x" whose ':' belongs to
	// the key's own mapping, gives the entry its '?', the key's first token, as MappingValueNode.Start documents. The
	// group's last token was the key content's own: "a", or the "[" of "[]".
	colon := keyTk.Group.Last()
	if colon.Type() != token.MappingValueType {
		colon = keyTk.Group.First()
	}

	return p.mappingValue(childCtx, colon, nil, key, value)
}

// keyTakesColonComment reports whether a walk hands the comment closing the line of keyTk's ':' to the key:
// the entry's value starts on a later line. It reads the tokens as parseMapValue does to find an absent value,
// whose null stands on the key's line and takes the comment instead.
func (p *Parser) keyTakesColonComment(ctx context, keyTk *group.TapeToken) bool {
	g := keyTk.Group
	colon := g.Last()
	// A group token reports the type it opens with, so colon is not tested for a ':': a key written with a tag
	// ends its group on a group of its own. newMappingValueNode reads the comment off the same token.
	if !p.walking() || g.First().Type() == token.MappingKeyType || ctx.lineComment(colon) == nil {
		return false
	}
	next := ctx.nextNotCommentToken()
	if next == nil || next.Line() == colon.Line() {
		return false
	}
	keyCol := keyTk.Column()
	absent := (next.Column() == keyCol && isMapToken(next)) || (ctx.isFlow && closesFlowEntry(next)) || next.Column() < keyCol

	return !absent
}

// explicitKeyValue reads the value of the entry that keyTk opens.
//
// An explicit key whose group holds no ':' of its own has no value written,
// and section 8.2.2 gives the entry an e-node.
// Reading forward would take whatever stands at the column of the '?':
// "? a" over "1" would read as {a: 1}, a document with no ':' in it, which grammar.NewRecognizer rejects.
//
// The token then stays where the mapping around the entry reads it,
// and that mapping rejects it if it opens nothing, as it does for "a:" over "b".
func (p *Parser) explicitKeyValue(ctx context, keyTk *group.TapeToken, key ast.MapKeyNode) (ast.Node, error) {
	g := keyTk.Group
	if tk := ctx.currentToken(); tk != nil &&
		g.First().Type() == token.MappingKeyType && g.Last().Type() != token.MappingValueType {
		// This is the null parseMapValue supplies for a key whose value is absent,
		// so both shapes give the entry the same node.
		// When nothing follows at all, parseMapValue handles it: it ends the run as well as supplying the null.
		return p.handNull(ctx, ctx.insertNullToken(g.Last()))
	}

	return p.parseMapValue(ctx, key, g.Last())
}

func (p *Parser) parseMap(ctx context) (*ast.MappingNode, error) {
	runSeq := ctx.currentToken().Seq()
	p.holdRun(runSeq)
	defer p.releaseRun(runSeq)

	base := p.keys.Base()
	defer p.keys.Close(base)
	ctx = ctx.withMapping(base)

	// The entries gather on a stack the parser reuses for every mapping, so Values is allocated once, at its length.
	// entryBase marks the start of this mapping's run on that stack.
	entryBase := p.descent.entryBase()
	defer p.descent.dropEntries(entryBase)

	keyTk := ctx.currentToken()

	// The node is built before its entries, so a walk receives the mapping while its token is still on the tape.
	// A parse fills Values at the end; a walk leaves it empty and hands each entry over instead.
	mapNode := ctx.arena.Mapping(keyTk.RawToken(), false, nil)
	mapNode.SetPathNode(ctx.path)
	defer p.keys.Open(mapNode)()
	if err := p.descent.nest(mapNode.GetToken()); err != nil {
		return nil, err
	}
	defer p.descent.unnest()
	p.enter(ctx, mapNode, KindMapping)
	// Registered here and not past the entries, so a document the parse refuses still leaves the mapping.
	// Four returns stand between this and the end of the loop below.
	defer p.leave(ctx, mapNode)

	// markNodes records the arena's position before each entry.
	// A walk keeps nothing of an entry once it is handed over, so rewindNodes reuses its cells for the next one.
	// A parse that builds the tree never rewinds.
	p.markNodes(ctx)

	keyValueNode, err := p.parseMapEntry(ctx, keyTk)
	if err != nil {
		return nil, err
	}
	// The mapping's Start is its first entry's ':', known only now.
	// The walk received the key's position instead, where a reader sees the mapping begin.
	mapNode.Start = keyValueNode.GetToken()
	p.hold(keyValueNode)
	p.rewindNodes(ctx)

	var tk *group.TapeToken
	if ctx.isComment() {
		tk = ctx.nextNotCommentToken()
	} else {
		tk = ctx.currentToken()
	}
	// Inside a flow collection this mapping is a pair of a flow sequence, "[a: b]", which holds one entry: a key
	// standing below it in the same column is the next element, and needs the ',' in front of it. Read as another
	// entry, "[a: b # c" over " x: 1, d]" was the one mapping {a: b, x: 1}.
	for !ctx.isFlow && tk.Column() == keyTk.Column() {
		typ := tk.Type()
		if ctx.isFlow && typ == token.SequenceEndType {
			// [
			// key: value
			// ] <=
			break
		}
		if !isMapToken(tk) {
			return nil, yamlerrors.NewSyntax("a line at the column of a mapping must open an entry: a key and its ':'", tk.RawToken())
		}
		cm := p.parseHeadComment(ctx)
		if typ == token.MappingEndType {
			// a: {
			//  b: c
			// } <=
			ctx.goNext()
			break
		}
		p.markNodes(ctx)
		entry, err := p.parseMapEntry(ctx, ctx.currentToken())
		if err != nil {
			return nil, err
		}
		if err := setHeadComment(cm, entry); err != nil {
			return nil, err
		}
		p.hold(entry)
		p.rewindNodes(ctx)
		if ctx.isComment() {
			tk = ctx.nextNotCommentToken()
		} else {
			tk = ctx.currentToken()
		}
	}
	if !p.walking() || !p.keepsNothing() {
		mapNode.Values = ctx.arena.MappingRun(p.descent.entriesFrom(entryBase))
	}

	if ctx.isComment() {
		if keyTk.Column() <= ctx.currentToken().Column() {
			// A comment at or past the column of the mapping's keys is a foot comment for the last entry,
			// not for the mapping. A walk gathers no entries, so the comment is read and attached to nothing:
			// its entry was handed over before the comment was reached, as Walk's doc describes.
			foot := p.parseFootComment(ctx, keyTk.Column())
			if len(mapNode.Values) != 0 {
				last := mapNode.Values[len(mapNode.Values)-1]
				last.FootComment = foot
				last.FootComment.SetPathNode(last.Key.GetPathNode())
				countFootAttached(last.FootComment)
			}
		}
	}
	return mapNode, nil
}

func (p *Parser) validateMapKeyValueNextToken(ctx context, keyTk, tk *group.TapeToken) error {
	if tk == nil {
		return nil
	}
	if tk.Column() <= keyTk.Column() {
		return nil
	}
	if ctx.isComment() {
		return nil
	}
	if ctx.isFlow && (tk.Type() == token.CollectEntryType || tk.Type() == token.SequenceEndType) {
		return nil
	}
	// a: b
	//  c <= this token is invalid.
	return yamlerrors.NewSyntax("value is not allowed in this context. map key-value is pre-defined", tk.RawToken())
}

func isMapToken(tk *group.TapeToken) bool {
	if tk.Group == nil {
		return tk.Type() == token.MappingStartType || tk.Type() == token.MappingEndType
	}
	g := tk.Group
	return g.Type == group.TokenGroupMapKey || g.Type == group.TokenGroupMapKeyValue
}

// parseMapKeyValue parses an entry whose key and value the grouper holds in g, a [group.TokenGroupMapKeyValue].
//
// Both callers check the group type before calling.
func (p *Parser) parseMapKeyValue(ctx context, g *group.TokenGroup, entryTk *group.TapeToken) (*ast.MappingValueNode, error) {
	if g.First().Group == nil {
		return nil, yamlerrors.NewSyntax(fmt.Sprintf("found %q where a mapping key is expected", g.RawToken().Value), g.RawToken())
	}
	keyGroup := g.First().Group
	p.markKey()
	key, err := p.parseMapKey(ctx.withGroup(p, keyGroup), keyGroup)
	if err != nil {
		return nil, err
	}
	// As in parseMapEntry, the key goes to the walk before its value.
	// This shape holds key and value in one group, so parseMapEntry returns through here before handing anything over.
	// Every flow mapping entry takes this path.
	p.handKey(ctx, key)

	c := p.valueContext(ctx, key)
	// enterEntry records the entry the value is written in,
	// so a property alone at the end of a line finds the indentation its node must be past.
	// parseMapValue does the same for the "k: v" shape.
	// Without it, "? a" over ": &a1" would take the "? b" below as the node the anchor names.
	defer p.descent.enterEntry(int(key.GetToken().Position.Column), true)()

	value, err := p.parseToken(c, g.Last())
	if err != nil {
		return nil, err
	}
	return p.mappingValue(c, keyGroup.Last(), entryTk, key, value)
}

// parseMapKeyValueNode parses the key part of a map-key group.
//
// A key of one scalar token takes the scalar path, which covers every ordinary document.
// A key of more tokens is a flow collection used as a key, and is parsed as a node like any other.
//
// A plain key that spells a timestamp under %YAML 1.1 resolves to a timestamp, as it does as a value or after a "?".
// Read as a string, "2001-12-14" and "2001-12-14 00:00:00" would be two keys,
// and a string key "2001-12-14" beside the timestamp would count as a repeat.
func (p *Parser) parseMapKeyValueNode(ctx context, g *group.TokenGroup) (ast.Node, error) {
	if g.Len() <= 2 {
		node, err := p.parseScalarValue(ctx, g.First())
		if err != nil {
			return nil, err
		}

		return p.resolveTimestamp(ctx, g.First(), node), nil
	}

	return p.parseToken(ctx, g.First())
}

// unreadInGroup returns the first token left in the group at ctx that is not a comment, or nil when the group is spent.
// A comment carries no node and may stand anywhere.
func unreadInGroup(ctx context) *group.TapeToken {
	for !ctx.isTokenNotFound() {
		if tk := ctx.currentToken(); tk.Type() != token.CommentType {
			return tk
		}
		ctx.goNext()
	}

	return nil
}

func (p *Parser) parseMapKey(ctx context, g *group.TokenGroup) (ast.MapKeyNode, error) {
	if g.Type != group.TokenGroupMapKey {
		return nil, yamlerrors.NewSyntax(fmt.Sprintf("found %q where a mapping key is expected", g.RawToken().Value), g.RawToken())
	}
	if g.First().Type() == token.MappingKeyType {
		return p.parseExplicitMapKey(ctx, g)
	}
	if g.Last().Type() != token.MappingValueType {
		return nil, yamlerrors.NewSyntax("a mapping key needs a ':' after it", g.Last().RawToken())
	}

	doneKey := p.descent.enterKey()
	scalar, err := p.parseMapKeyValueNode(ctx, g)
	doneKey()
	if err != nil {
		return nil, err
	}
	key, ok := scalar.(ast.MapKeyNode)
	if !ok {
		return nil, yamlerrors.NewSyntax("this node cannot be a mapping key", scalar.GetToken())
	}
	keyText := p.mapKeyText(key)
	key.SetPathNode(ctx.withChild(p, keyText).path)
	if err := p.validateMapKey(ctx, key, g.Last()); err != nil {
		return nil, err
	}

	return key, nil
}

// parseExplicitMapKey reads the key of group g, which opens on a "?".
func (p *Parser) parseExplicitMapKey(ctx context, g *group.TokenGroup) (ast.MapKeyNode, error) {
	mapKeyTk := g.First()
	if mapKeyTk.Group != nil {
		ctx = ctx.withGroup(p, mapKeyTk.Group)
	}
	key, err := newMappingKeyNode(ctx, mapKeyTk)
	if err != nil {
		return nil, err
	}
	if cm := takeIndicatorComment(ctx, mapKeyTk); cm != nil {
		group := ast.CommentGroup([]*token.Token{cm})
		group.SetPathNode(ctx.path)
		if err := key.SetComment(group); err != nil {
			return nil, err
		}
	}
	if p.explicitMergeKey(ctx) != nil {
		return p.parseExplicitMergeKey(ctx, g, key)
	}

	// A "?" encloses the key node, so it goes to the walk before that node and is left after it,
	// as an anchor and a tag are. Handed over afterwards, as parseMapEntry hands a plain key,
	// it would follow its own content, and "? a\n: b" would read as the three values a, ? and b.
	if err := p.descent.nest(key.GetToken()); err != nil {
		return nil, err
	}
	defer p.descent.unnest()
	p.enterKey(ctx, key, KindKey)
	defer p.leave(ctx, key)

	ctx.goNext() // Skip the '?'.
	if ctx.isTokenNotFound() {
		return nil, yamlerrors.NewSyntax("the '?' of an explicit key has no node after it", mapKeyTk.RawToken())
	}

	// The comment on the '?' line moves to the key's node below, and a walk hands that node over before the move.
	var questionComment pendingComment
	var prev pendingComment
	if cm := key.GetComment(); cm != nil && p.walking() {
		questionComment = pendingComment{line: cm}
		prev = p.pendComment(questionComment)
	}
	doneKey := p.descent.enterKey()
	value, err := p.parseToken(ctx, ctx.currentToken())
	doneKey()
	if questionComment.line != nil {
		p.tookComment(questionComment, prev)
	}
	if err != nil {
		return nil, err
	}
	if p.walking() && p.walk.commentErr != nil {
		return nil, p.walk.commentErr
	}
	// Section 8.2.2 gives the key one node (s-l+block-indented(n, block-out)),
	// and everything indented past the '?' belongs to it.
	// A token left over is a second node the key cannot hold, and "? a" over " : b" would otherwise lose the b.
	if left := unreadInGroup(ctx); left != nil {
		return nil, yamlerrors.NewSyntax("an explicit key names one node, and this stands past it", left.RawToken())
	}
	scalar, ok := value.(ast.MapKeyNode)
	if !ok {
		return nil, yamlerrors.NewSyntax("this node cannot be a mapping key", value.GetToken())
	}
	// A comment closing the line of the '?' belongs to the key, and the renderer writes it on the key's node,
	// as it does for "? a # note". Left on the MappingKeyNode, no renderer writes it,
	// and "? # c" over "  k" over ": v" would render as "? k" over ": v".
	// The comment moves to the key's own line: "? # c" over "  k" comes back as "? k # c".
	if cm := key.GetComment(); cm != nil && value.GetComment() == cm {
		// A walk moved it already, before the node's Leave.
		ast.TakeComment(key)
	} else if cm != nil && value.GetComment() == nil {
		// ast.TakeComment and not SetComment(nil):
		// the tree is being built, and the document's text is not changing.
		// SetComment rejects dropping a comment the document wrote,
		// because the renderer would then have nothing to remove the old text by.
		ast.TakeComment(key)
		if err := value.SetComment(cm); err != nil {
			return nil, err
		}
	}
	key.Value = scalar
	if _, isScalar := value.(ast.ScalarNode); isScalar {
		keyText := p.mapKeyText(scalar)
		key.SetPathNode(ctx.withChild(p, keyText).path)
	}
	// A collection used as a key gets no path: neither YAMLPath nor JSON Pointer has syntax that reaches one.
	// It is still a key, so validateMapKey still checks it for a repeat.
	if err := p.validateMapKey(ctx, key, g.Last()); err != nil {
		return nil, err
	}

	return key, nil
}

// validateMapKey checks key against the mapping key rules, and records it among the keys of the mapping being parsed.
//
// Two entries of one mapping repeat a key when they resolve to the same node.
// mapKeyIdentity reads that as a type and the type's own spelling, so the check needs the key and not its path.
func (p *Parser) validateMapKey(ctx context, key ast.MapKeyNode, colonTk *group.TapeToken) error {
	tk := key.GetToken()
	name, kind := p.mapKeyIdentity(key)
	if key.IsMergeKey() {
		p.recordMergeKeyOnce(ctx, tk, name, kind)
	} else {
		p.recordKeyOnce(ctx, tk, name, kind)
	}
	if ctx.isFlow {
		// A pair written inside a flow sequence is an implicit key: it must fit on one line, with its ':' on that line.
		// A flow mapping's key has neither restriction. It may span lines, and a line break before the ':'
		// is ordinary separation, so "{foo\n: bar}" is as legal as "{foo: bar}".
		if scalar := keyScalarToken(key); ctx.inFlowSequence && scalar != nil && isScalarKeyToken(scalar) {
			// The key's own lines count as well as the break before the ':': "[a" over " b: c]" ends its key on the
			// ':' line and starts it on the line above. The key starts at its first property and ends on its scalar,
			// so "[&a b" over ": c]" breaks the rule too.
			if int(tk.Position.Line) != colonTk.Line() || int(scalar.EndLine()) != colonTk.Line() {
				return yamlerrors.NewSyntax("an implicit key must stand on one line", tk)
			}
		}
		return nil
	}
	if tk.Type != token.StringType && tk.Type != token.SingleQuoteType && tk.Type != token.DoubleQuoteType {
		return nil
	}
	if tk.BreaksAfterLeading() > 0 {
		return yamlerrors.NewSyntax("an implicit key must stand on one line", tk)
	}
	return nil
}

// keyScalarToken returns the token of the node key's properties stand before: the scalar of "&a !!str x", or the
// key's own token where it carries none.
func keyScalarToken(key ast.Node) *token.Token {
	for {
		switch n := key.(type) {
		case *ast.AnchorNode:
			key = n.Value
		case *ast.TagNode:
			key = n.Value
		default:
			if key == nil {
				return nil
			}

			return key.GetToken()
		}
	}
}

// carriesProperty reports whether tk is an anchor or a tag, a property of the node that follows it.
func carriesProperty(tk *group.TapeToken) bool {
	return tk.GroupType() == group.TokenGroupAnchorName || tk.Type() == token.TagType
}

// valueContext returns the context for the value of key.
//
// parseMapKey has already built the key's path and stored it on the key node, so valueContext reads it back.
// A flow collection used as a key has no path, and gets one here from mapKeyText.
func (p *Parser) valueContext(ctx context, key ast.MapKeyNode) context {
	if path := key.GetPathNode(); path != nil {
		return ctx.withPath(path)
	}
	return ctx.withChild(p, p.mapKeyText(key))
}

// refusePropertyBelowKey rejects an anchor or a tag standing alone at or before keyCol, below a key with no value.
//
//	key: <no value>
//	&anchor
//
// Such a property stands on no node: it is not indented past the key, so it is not the key's value, and nothing
// follows it on its line to make it the next entry.
//
// A map key led by a tag opens the next entry of an enclosing mapping instead, as an untagged key does. Its group is
// typed by its first token, the tag, so in "a:" over " b:" over "!!null : 1" the key "!!null :" was refused here.
func refusePropertyBelowKey(tk *group.TapeToken, keyCol int) error {
	if tk == nil || tk.Column() > keyCol || isMapToken(tk) {
		return nil
	}

	switch {
	case tk.GroupType() == group.TokenGroupAnchorName:
		return yamlerrors.NewSyntax("anchor is not indented past its key", tk.RawToken())
	case tk.Type() == token.TagType:
		return yamlerrors.NewSyntax("tag is not indented past its key", tk.RawToken())
	default:
		return nil
	}
}

func (p *Parser) parseMapValue(ctx context, key ast.MapKeyNode, colonTk *group.TapeToken) (ast.Node, error) {
	tk := ctx.currentToken()
	if tk == nil {
		return p.handNull(ctx, ctx.addNullValueToken(colonTk))
	}

	if ctx.isComment() {
		tk = ctx.nextNotCommentToken()
	}
	keyCol := int(key.GetToken().Position.Column)
	keyLine := int(key.GetToken().Position.Line)

	defer p.descent.enterEntry(keyCol, true)()

	if tk.Column() != keyCol && tk.Line() == keyLine && (tk.GroupType() == group.TokenGroupMapKey || tk.GroupType() == group.TokenGroupMapKeyValue) {
		// a: b:
		//    ^
		//
		// a: b: c
		//    ^
		return nil, yamlerrors.NewSyntax("a mapping value cannot open a mapping on the line of its key", tk.RawToken())
	}

	if tk.Column() == keyCol && isMapToken(tk) {
		// key: <no value>
		// next
		return p.handNull(ctx, ctx.insertNullToken(colonTk))
	}

	if ctx.isFlow && closesFlowEntry(tk) {
		// In "[a:]", "[:]" and "[a, :]" the punctuation belongs to the enclosing collection,
		// so the pair's value is an e-node.
		return p.handNull(ctx, ctx.insertNullToken(colonTk))
	}

	if tk.Line() == keyLine {
		if node, done, err := p.parsePropertyOnKeyLine(ctx, tk, keyCol); done {
			return node, err
		}
	}

	if err := refusePropertyBelowKey(tk, keyCol); err != nil {
		return nil, err
	}

	if tk.Column() < keyCol {
		//   key: <no value>
		// next
		return p.handNull(ctx, ctx.insertNullToken(colonTk))
	}

	if tk.Column() == keyCol && tk.Line() != keyLine && tk.Type() != token.SequenceEntryType {
		// a:
		// b
		// ^
		//
		// A value is indented further than its key, and a token level with the key can only open the next entry:
		// another key (handled above) or the '-' of a block sequence, which by convention sits at its key's column.
		//
		// The key's token is where the entry begins: a property in front of the key stands on its line, and a '?' opens
		// the entry. Measured only for a plain or quoted key, "!!str a:" over "b" and "? a" over ":" over "~" read.
		return nil, yamlerrors.NewSyntax("value is not indented past its key", tk.RawToken())
	}

	value, err := p.parseToken(ctx, ctx.currentToken())
	if err != nil {
		return nil, err
	}
	if err := p.validateAnchorValueInMapOrSeq(value, keyCol); err != nil {
		return nil, err
	}
	return value, nil
}

// parsePropertyOnKeyLine reads a property tk on its key's line against next, the first token past it that is not a
// comment.
//
// It rejects a property when next stands at or left of the key and opens no entry, and reads an anchor on a null when
// next opens the next entry or stands left of the key. done is false when neither applies.
func (p *Parser) parsePropertyOnKeyLine(ctx context, tk *group.TapeToken, keyCol int) (node ast.Node, done bool, err error) {
	next := ctx.nextNotCommentToken()
	if nextType := next.Type(); carriesProperty(tk) &&
		next != nil && next.Column() <= keyCol && !isMapToken(next) &&
		nextType != token.SequenceEntryType && nextType != token.DocumentHeaderType && nextType != token.DocumentEndType {
		// key: &anchor
		// next
		// ^
		//
		// The property stands on the key's line, so its node is a block node and must be indented past the key.
		// Level with the key, a token can only open the next entry, and this one opens nothing.
		return nil, true, yamlerrors.NewSyntax("value is not indented past its key", next.RawToken())
	}

	if tk.GroupType() == group.TokenGroupAnchorName && (next.Column() == keyCol && isMapToken(next) || next.Column() < keyCol) {
		// key: &anchor
		// next
		//
		//   key: &anchor
		// next
		//
		// A comment may stand between the two. It belongs to the entry below,
		// so the search for what follows the anchor skips it.
		group := group.NewTokenGroup(group.TokenGroupAnchor, []*group.TapeToken{tk, ctx.createImplicitNullToken(tk)})
		node, err := ctx.passed(p.parseAnchor(ctx.withGroup(p, group), group))

		return node, true, err
	}

	return nil, false, nil
}

// refuseCollectionKey returns the error for a mapping key JSON cannot write, or nil when the key is a scalar.
//
// A "?" key, an anchor and a tag enclose the key, so the loop unwraps them to reach the node a converter would write.
// An alias is followed to the node it names: after "a: &x [1, 2]", the key "? *x" is a sequence.
//
// The loop ends. An anchor's value is never another anchor and never an alias:
// the parser rejects "&x &y 1", and "&x *y" because section 7.1 gives an alias no properties.
// So following a target takes one step and reaches a tag or a node.
func refuseCollectionKey(key ast.MapKeyNode) error {
	var (
		node ast.Node = key
		// at, when set, places the caret of the error. Following an alias lands on the anchored node,
		// elsewhere in the document, so the alias token keeps the caret on the key.
		at *token.Token
	)

	for {
		switch n := node.(type) {
		case *ast.MappingKeyNode:
			node = n.Value
		case *ast.AnchorNode:
			node = n.Value
		case *ast.TagNode:
			node = n.Value
		case *ast.AliasNode:
			at, node = n.GetToken(), n.Target
		case *ast.MappingNode, *ast.MappingValueNode:
			return yamlerrors.NewNotJSON("a mapping cannot be a JSON key", drawnAt(at, node))
		case *ast.SequenceNode:
			return yamlerrors.NewNotJSON("a sequence cannot be a JSON key", drawnAt(at, node))
		default:
			return nil
		}
		if node == nil {
			return nil
		}
	}
}
