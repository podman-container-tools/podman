// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package ast

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-openapi/go-yaml/internal/limits"
	"github.com/go-openapi/go-yaml/token"
)

// Layout selects how a [Renderer] writes a tree. The zero value keeps each node's own style.
type Layout uint8

const (
	// LayoutDefault writes each collection in the style its node holds, block or flow.
	LayoutDefault Layout = iota
	// LayoutKYAML writes KYAML, the subset of YAML that kubectl writes with "-o kyaml": every collection in flow
	// style, one entry per line with a trailing comma, every string value double-quoted, a key quoted only where a
	// reader could take it for another type. Aliases and merges are expanded; anchors and tags are dropped.
	//
	// For a document without comments the output matches sigs.k8s.io/yaml/kyaml byte for byte, except where the
	// reference writes text that does not read back: an empty sequence entry is written "null", a key that reads as a
	// number past int64 or float64 range ("0xFFFFFFFFFFFFFFFFFF", "1e400") is quoted, and a cyclic alias or a
	// collection used as a key returns [ErrKYAML]. Comments are written where this parser placed them.
	LayoutKYAML
	// LayoutKYAMLCompact writes KYAML on one line, without comments.
	LayoutKYAMLCompact
	// LayoutBlock writes every non-empty collection in block style. An empty one stays "{}" or "[]", and a
	// collection used as a key stays in flow style.
	LayoutBlock
)

// WithLayout sets the layout of the rendered text. It applies to
// [Renderer.Render] and [Renderer.RenderFile]; [Renderer.Verbatim] and
// [Renderer.VerbatimFile] return [ErrVerbatimLayout] for any layout but
// [LayoutDefault].
func WithLayout(l Layout) RenderOption {
	return func(r *Renderer) { r.layout = l }
}

// kyaml reports whether the layout writes KYAML.
func (l Layout) kyaml() bool {
	return l == LayoutKYAML || l == LayoutKYAMLCompact
}

// ErrKYAML is returned for a tree that KYAML cannot write: a key that is a collection, a tag outside the core
// schema, an alias or a merge that reaches back into itself, a merge naming no mapping.
var ErrKYAML = errors.New("cannot write the tree as KYAML")

const kyamlIndent = "  "

// kyamlFold ends a line inside a double-quoted string: the backslash escapes the line break, so a reader drops it.
const kyamlFold = "\\\n"

// kyamlWriter writes a tree as KYAML. It follows sigs.k8s.io/yaml/kyaml rule for rule, including where that encoder
// indents an alias's target one level further than the node would stand.
type kyamlWriter struct {
	buf       bytes.Buffer
	compact   bool
	resolving map[Node]bool
	// lifted counts, for the comment group above a document's first entry, the comments a reader gives to the
	// document instead: those a blank line keeps off the entry. fileKYAML writes them above the "{".
	lifted map[*CommentGroupNode]int
	// quiet counts the merged entries being written. Their comments stay where the anchor wrote them.
	quiet int
	// budget counts down the nodes left to write. An alias or a merge writes its target again, so a chain of them
	// multiplies the output; the budget follows the ExpandAliases rule.
	budget int
	// merges reads the entries of a mapping holding a "<<". A chain of merges multiplies what it reads, and not the
	// output.
	merges *mergeReader
}

// renderKYAML writes n to w. It builds the text first, so a tree KYAML cannot write leaves w untouched.
func (r *Renderer) renderKYAML(w io.Writer, n Node) error {
	nodes := countNodes(n)
	kw := kyamlWriter{
		compact: r.layout == LayoutKYAMLCompact, budget: limits.Values(nodes), merges: newMergeReader(nodes, kyamlKeyName),
	}
	if err := kw.node(n, 0, kw.compact); err != nil {
		return err
	}
	_, err := w.Write(kw.buf.Bytes())

	return err
}

// fileKYAML writes every document of f, each opening with "---" and ending with a line break, or nothing if one
// of them fails.
func (r *Renderer) fileKYAML(w io.Writer, f *File) error {
	kw := kyamlWriter{compact: r.layout == LayoutKYAMLCompact}
	for _, doc := range f.Docs {
		if doc.Body == nil {
			continue
		}
		nodes := countNodes(doc)
		kw.budget, kw.merges = limits.Values(nodes), newMergeReader(nodes, kyamlKeyName)
		kw.buf.WriteString("---\n")
		if err := kw.document(doc); err != nil {
			return err
		}
		kw.buf.WriteByte('\n')
	}
	_, err := w.Write(kw.buf.Bytes())

	return err
}

func (kw *kyamlWriter) document(doc *DocumentNode) error {
	if !kw.compact {
		for _, head := range []string{kw.text(standsAbove(doc.Body)), kw.liftDocumentHead(doc.Body)} {
			if head != "" {
				kw.comments(head, 0)
				kw.buf.WriteByte('\n')
			}
		}
	}
	if err := kw.node(doc.Body, 0, kw.compact); err != nil {
		return err
	}
	if !kw.compact {
		if line := lineComment(doc.Body); !line.Blank() {
			kw.buf.WriteByte(' ')
			kw.comments(kw.text(line), 0)
		}
		if foot := doc.FootComment; !foot.Blank() {
			kw.buf.WriteByte('\n')
			kw.comments(kw.text(foot), 0)
		}
	}

	return nil
}

// liftDocumentHead returns the comments above the document's first entry that a blank line separates from it.
// go.yaml.in/yaml/v3, which the reference reads with, gives those to the document, and the reference writes them
// above the "{"; this parser gives them to the entry.
func (kw *kyamlWriter) liftDocumentHead(body Node) string {
	var (
		group *CommentGroupNode
		first *token.Token
	)
	switch node := body.(type) {
	case *MappingNode:
		if node.IsFlowStyle || len(node.Values) == 0 {
			return ""
		}
		group, first = node.Values[0].GetComment(), node.Values[0].Key.GetToken()
	case *SequenceNode:
		if node.IsFlowStyle || len(node.Values) == 0 {
			return ""
		}
		group, first = node.GetComment(), node.Start
	}
	visible := group.Visible()
	if len(visible) == 0 || first == nil {
		return ""
	}
	lifted := 0
	next := first.Position.Line
	for i, comment := range slices.Backward(visible) {
		line := comment.Token.Position.Line
		if next-line > 1 {
			lifted = i + 1

			break
		}
		next = line
	}
	if lifted == 0 {
		return ""
	}
	if kw.lifted == nil {
		kw.lifted = make(map[*CommentGroupNode]int)
	}
	kw.lifted[group] = lifted

	return joinComments(visible[:lifted])
}

// text returns the comments of g still to write, one per line, each with its "#".
func (kw *kyamlWriter) text(g *CommentGroupNode) string {
	if kw.quiet > 0 {
		return ""
	}

	return joinComments(g.Visible()[kw.lifted[g]:])
}

func joinComments(comments []*CommentNode) string {
	var b strings.Builder
	for i, c := range comments {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(c.String())
	}

	return b.String()
}

// comments writes text, indenting each line after the first to level.
func (kw *kyamlWriter) comments(text string, level int) {
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			kw.buf.WriteByte('\n')
			kw.indent(level)
		}
		kw.buf.WriteString(line)
	}
}

// lineComment returns the comment after n on its own line: a scalar's comment, or a flow collection's. A block
// collection's own comment stands above its first entry, and that entry writes it.
func lineComment(n Node) *CommentGroupNode {
	switch node := n.(type) {
	case nil:
		return nil
	case *MappingNode:
		if node.IsFlowStyle {
			return node.GetComment()
		}

		return nil
	case *SequenceNode:
		if node.IsFlowStyle {
			return node.GetComment()
		}

		return nil
	case *AnchorNode:
		if own := node.GetComment(); !own.Blank() {
			return own
		}

		return lineComment(node.Value)
	case *TagNode:
		if own := node.GetComment(); !own.Blank() {
			return own
		}

		return lineComment(node.Value)
	default:
		return n.GetComment()
	}
}

func (kw *kyamlWriter) indent(level int) {
	for range level {
		kw.buf.WriteString(kyamlIndent)
	}
}

func (kw *kyamlWriter) node(n Node, level int, compact bool) error {
	if n == nil {
		return nil
	}
	if kw.budget--; kw.budget < 0 {
		return fmt.Errorf("%w: %w", ErrKYAML, ErrAliasBudget)
	}

	switch node := n.(type) {
	case nil:
		return nil
	case *DocumentNode:
		return kw.node(node.Body, level, compact)
	case *AnchorNode:
		return kw.node(node.Value, level, compact)
	case *AliasNode:
		return kw.alias(node, level, compact)
	case *TagNode:
		return kw.tagged(node, level, compact)
	case *MappingNode:
		return kw.mapping(node, node.FootComment, level, compact)
	case *MappingValueNode:
		return kw.mapping(node, nil, level, compact)
	case *SequenceNode:
		return kw.sequence(node, level, compact)
	case *StringNode:
		kw.quoted(node.Value, level+1, compact)
	case *LiteralNode:
		kw.quoted(node.Value.Value, level+1, compact)
	case *IntegerNode, *FloatNode, *BoolNode, *NullNode, *InfinityNode, *NanNode:
		kw.buf.WriteString(plainText(node))
	default:
		return fmt.Errorf("%w: a %s node", ErrKYAML, n.Type())
	}

	return nil
}

func isImplicitNull(n Node) bool {
	null, ok := n.(*NullNode)

	return ok && null.Token != nil && null.Token.Type == token.ImplicitNullType
}

// plainText returns a scalar as the document spelled it.
func plainText(n Node) string {
	if tk := n.GetToken(); tk != nil {
		return tk.Value
	}

	return ""
}

func (kw *kyamlWriter) alias(n *AliasNode, level int, compact bool) error {
	if n.Target == nil {
		return nil
	}
	if kw.resolving[n] {
		return fmt.Errorf("%w: the alias %s reaches back into its own anchor", ErrKYAML, n)
	}
	if kw.resolving == nil {
		kw.resolving = make(map[Node]bool)
	}
	kw.resolving[n] = true
	defer delete(kw.resolving, n)

	return kw.node(n.Target, level+1, compact)
}

func (kw *kyamlWriter) tagged(n *TagNode, level int, compact bool) error {
	switch n.Start.Value {
	case "!!str", "!!timestamp":
		text, err := scalarText(n.Value)
		if err != nil {
			return err
		}
		kw.quoted(text, level+1, compact)

		return nil
	case "!!int", "!!float", "!!bool", "!!null", "!!map", "!!seq":
		return kw.node(n.Value, level, compact)
	default:
		return fmt.Errorf("%w: the tag %s", ErrKYAML, n.Start.Value)
	}
}

// scalarText returns the text of a scalar: a string's value, or the spelling of any other scalar.
func scalarText(n Node) (string, error) {
	switch node := n.(type) {
	case nil:
		return "", nil
	case *StringNode:
		return node.Value, nil
	case *LiteralNode:
		return node.Value.Value, nil
	case *AnchorNode:
		return scalarText(node.Value)
	case *TagNode:
		return scalarText(node.Value)
	case *MappingKeyNode:
		return scalarText(node.Value)
	case *AliasNode:
		return scalarText(node.Target)
	case *IntegerNode, *FloatNode, *BoolNode, *NullNode, *InfinityNode, *NanNode, *MergeKeyNode:
		return plainText(node), nil
	default:
		return "", fmt.Errorf("%w: a %s used as a key", ErrKYAML, n.Type())
	}
}

// kyamlKeyName compares two keys by the text they are written with, so a merge never writes the same text twice: 1 and
// "1" are one key.
func kyamlKeyName(key Node) (string, bool, error) {
	name, err := scalarText(key)

	return name, err == nil, err
}

func (kw *kyamlWriter) mapping(n MapNode, foot *CommentGroupNode, level int, compact bool) error {
	entries, merged, err := kw.merges.mergedEntries(n)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrKYAML, err)
	}
	if len(entries) == 0 {
		kw.buf.WriteString("{}")

		return nil
	}
	if compact {
		kw.buf.WriteByte('{')
		for i, entry := range entries {
			if i > 0 {
				kw.buf.WriteString(", ")
			}
			if err := kw.entry(entry, 0, compact); err != nil {
				return err
			}
		}
		kw.buf.WriteByte('}')

		return nil
	}

	kw.buf.WriteString("{\n")
	for _, entry := range entries {
		if err := kw.mappingEntry(entry, merged[entry], level, compact); err != nil {
			return err
		}
	}
	kw.foot(foot, level)
	kw.indent(level)
	kw.buf.WriteByte('}')

	return nil
}

// mappingEntry writes one entry on its own lines, with its comments unless it came in through a merge.
//
// A key and its value may both close the entry's line with a comment, as "a: # c" over "  1 # d". The reference
// returns an error there; the comments are written one after the other, "# c # d", as the default layout does.
func (kw *kyamlWriter) mappingEntry(entry *MappingValueNode, merged bool, level int, compact bool) error {
	if merged {
		kw.quiet++
		defer func() { kw.quiet-- }()
	}
	kw.indent(level + 1)
	if head := kw.text(entry.GetComment()); head != "" {
		kw.comments(head, level+1)
		kw.buf.WriteByte('\n')
		kw.indent(level + 1)
	}
	if err := kw.entry(entry, level+1, compact); err != nil {
		return err
	}
	kw.buf.WriteByte(',')
	for _, line := range []string{kw.text(lineComment(entry.Key)), kw.text(lineComment(entry.Value))} {
		if line != "" {
			kw.buf.WriteByte(' ')
			kw.comments(line, 0)
		}
	}
	kw.buf.WriteByte('\n')
	if foot := kw.text(entry.FootComment); foot != "" {
		kw.indent(level + 1)
		kw.comments(foot, level+1)
		kw.buf.WriteByte('\n')
	}

	return nil
}

func (kw *kyamlWriter) entry(entry *MappingValueNode, level int, compact bool) error {
	key, err := scalarText(entry.Key)
	if err != nil {
		return err
	}
	kw.key(key)
	kw.buf.WriteString(": ")
	if isImplicitNull(entry.Value) {
		// The reference writes nothing for a value the document left out, so "a:" becomes "a: ,", which reads back
		// as null. A sequence keeps "null": "[ , ]" does not parse.
		return nil
	}

	return kw.node(entry.Value, level, compact)
}

func (kw *kyamlWriter) sequence(n *SequenceNode, level int, compact bool) error {
	values := n.Values
	switch {
	case len(values) == 0:
		kw.buf.WriteString("[]")

		return nil
	case compact:
		return kw.cuddled(values, 0, compact)
	case kw.cuddles(n):
		return kw.cuddled(values, level, compact)
	}

	kw.buf.WriteString("[\n")
	for i, value := range values {
		kw.indent(level + 1)
		if head := kw.text(kw.itemHead(n, i)); head != "" {
			kw.comments(head, level+1)
			kw.buf.WriteByte('\n')
			kw.indent(level + 1)
		}
		if isImplicitNull(value) {
			kw.buf.WriteString("null")
		} else if err := kw.node(value, level+1, compact); err != nil {
			return err
		}
		kw.buf.WriteByte(',')
		if line := lineComment(value); !line.Blank() {
			kw.buf.WriteByte(' ')
			kw.comments(kw.text(line), 0)
		}
		kw.buf.WriteString("\n")
	}
	kw.foot(n.FootComment, level)
	kw.indent(level)
	kw.buf.WriteByte(']')

	return nil
}

// foot writes the comments after a collection's last entry, inside its closing bracket.
func (kw *kyamlWriter) foot(g *CommentGroupNode, level int) {
	if text := kw.text(g); text != "" {
		kw.indent(level + 1)
		kw.comments(text, level+1)
		kw.buf.WriteByte('\n')
	}
}

// itemHead returns the comments above item i of n. Above the first item of a block sequence they are the
// sequence's own comment, since the sequence opens on that item's "-".
func (kw *kyamlWriter) itemHead(n *SequenceNode, i int) *CommentGroupNode {
	if i < len(n.ValueHeadComments) && !n.ValueHeadComments[i].Blank() {
		return n.ValueHeadComments[i]
	}
	if i == 0 && !n.IsFlowStyle {
		return n.GetComment()
	}

	return nil
}

func (kw *kyamlWriter) cuddled(values []Node, level int, compact bool) error {
	kw.buf.WriteByte('[')
	for i, value := range values {
		if i > 0 {
			kw.buf.WriteString(", ")
		}
		if err := kw.node(value, level, compact); err != nil {
			return err
		}
	}
	kw.buf.WriteByte(']')

	return nil
}

// cuddles reports whether every value of n is a collection and no value carries a comment, so the sequence opens
// "[{" and joins its values with "}, {".
func (kw *kyamlWriter) cuddles(n *SequenceNode) bool {
	if !n.FootComment.Blank() {
		return false
	}
	for i, value := range n.Values {
		if !kyamlCollection(value, 0) || kw.text(kw.itemHead(n, i)) != "" || !lineComment(value).Blank() {
			return false
		}
	}

	return true
}

func kyamlCollection(n Node, depth int) bool {
	const maxAliasHops = 64
	switch node := n.(type) {
	case *MappingNode, *MappingValueNode, *SequenceNode:
		return true
	case *AnchorNode:
		return kyamlCollection(node.Value, depth)
	case *TagNode:
		return kyamlCollection(node.Value, depth)
	case *AliasNode:
		return depth < maxAliasHops && kyamlCollection(node.Target, depth+1)
	default:
		return false
	}
}

// key writes a mapping key, bare where no reader could take it for anything but that string.
func (kw *kyamlWriter) key(s string) {
	if !strings.Contains(s, "\n") && !kyamlNeedsQuotes(s) {
		kw.buf.WriteString(s)

		return
	}
	kw.quoted(s, 0, true)
}

// quoted writes s double-quoted. Outside compact mode a string holding a line break is folded: it opens `"\`, each
// line ends `\n\`, and each line after the first is indented to level, with one more space, or a backslash where the
// line opens on a blank, so that the reader keeps the blank.
func (kw *kyamlWriter) quoted(s string, level int, compact bool) {
	multi := !compact && strings.Contains(s, "\n")
	kw.buf.WriteByte('"')
	if multi {
		kw.buf.WriteString(kyamlFold)
	}
	for len(s) > 0 {
		r, width := utf8.DecodeRuneInString(s)
		if width == 1 && r == utf8.RuneError {
			fmt.Fprintf(&kw.buf, `\x%02x`, s[0])
		} else {
			kw.rune(r, level, compact)
		}
		s = s[width:]
	}
	if multi {
		if !kw.afterBreak() {
			kw.buf.WriteString(kyamlFold)
		}
		kw.indent(level)
	}
	kw.buf.WriteByte('"')
}

func (kw *kyamlWriter) afterBreak() bool {
	b := kw.buf.Bytes()

	return len(b) > 0 && b[len(b)-1] == '\n'
}

func (kw *kyamlWriter) rune(r rune, level int, compact bool) {
	if kw.afterBreak() {
		kw.indent(level)
		if unicode.IsSpace(r) && r != '\n' {
			kw.buf.WriteByte('\\')
		} else {
			kw.buf.WriteByte(' ')
		}
	}
	switch {
	case r == '\n' && compact:
		kw.buf.WriteString(`\n`)
	case r == '\n':
		kw.buf.WriteString(`\n` + kyamlFold)
	case r == '\t' && compact:
		kw.buf.WriteString(`\t`)
	case r == '\t':
		kw.buf.WriteByte('\t')
	case r == '"' || r == '\\':
		kw.buf.WriteByte('\\')
		kw.buf.WriteRune(r)
	case unicode.IsPrint(r):
		kw.buf.WriteRune(r)
	default:
		kw.buf.WriteString(kyamlEscape(r))
	}
}

func kyamlEscape(r rune) string {
	switch r {
	case '\a':
		return `\a`
	case '\b':
		return `\b`
	case '\f':
		return `\f`
	case '\r':
		return `\r`
	case '\v':
		return `\v`
	case 0:
		return `\0`
	case '\x1b':
		return `\e`
	case '\u0085':
		return `\N`
	case ' ':
		return `\_`
	case ' ':
		return `\L`
	case ' ':
		return `\P`
	}
	switch {
	case r < ' ' || r == 0x7f:
		return fmt.Sprintf(`\x%02x`, r)
	case !utf8.ValidRune(r):
		return `�`
	case r <= 0xFFFF: //nolint:mnd // the last code point a \u escape can write
		return fmt.Sprintf(`\u%04x`, r)
	default:
		return fmt.Sprintf(`\U%08x`, r)
	}
}

// kyamlNeedsQuotes reports whether a key needs quotes: it is empty, a reader could take it for another type, or it
// holds a rune other than a letter, a digit, '_', or a '-', '.' or '/' between two others.
func kyamlNeedsQuotes(s string) bool {
	if s == "" || kyamlAmbiguous(s) {
		return true
	}
	runes := []rune(s)
	for i, r := range runes {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' {
			continue
		}
		if i > 0 && i < len(runes)-1 && (r == '-' || r == '.' || r == '/') {
			continue
		}

		return true
	}

	return false
}

var kyamlSexagesimal = regexp.MustCompile(`^[+-]?[1-9][0-9_]*(:[0-5]?[0-9])+(\.[0-9_]*)?$`)

// kyamlAmbiguous reports whether s, written plain, could read as a null, a boolean, a number or a timestamp. It
// follows sigs.k8s.io/yaml/kyaml, which asks Go's strconv as well as YAML: "t", "f", "1" and "0" are booleans to
// strconv.ParseBool, so a key spelled that way is quoted.
func kyamlAmbiguous(s string) bool {
	const shortWord = 5
	if len(s) <= shortWord {
		switch strings.ToLower(s) {
		case "null", "~", "",
			"true", "y", "yes", "on", "false", "n", "no", "off",
			".inf", "-.inf", "+.inf", ".nan":
			return true
		}
	}
	if _, err := strconv.ParseBool(s); err == nil {
		return true
	}
	digits := strings.ReplaceAll(s, "_", "")
	if _, err := strconv.ParseInt(digits, 0, 64); err == nil {
		return true
	}
	if _, err := strconv.ParseFloat(digits, 64); err == nil {
		return true
	}
	if isYAMLNumber(s, token.Schema12) || isYAMLNumber(s, token.Schema11) {
		return true
	}
	if kyamlSexagesimal.MatchString(s) {
		return true
	}

	return looksLikeTimestamp(s)
}

// isYAMLNumber reports whether schema reads s, written plain, as a number of any size. The strconv calls in
// [kyamlAmbiguous] reject a number past int64 or float64 range, such as "0xFFFFFFFFFFFFFFFFFF" or "1e400", which
// every YAML reader still reads as a number.
func isYAMLNumber(s string, schema token.Schema) bool {
	switch typ := token.ScalarType(s, schema); typ {
	case token.FloatType, token.InfinityType, token.NanType:
		return true
	default:
		return typ.IsInteger()
	}
}

var kyamlTimestamps = []string{
	"2006-1-2T15:4:5.999999999Z07:00",
	"2006-1-2t15:4:5.999999999Z07:00",
	"2006-1-2 15:4:5.999999999",
	"2006-1-2",
}

func looksLikeTimestamp(s string) bool {
	const yearDigits = 4
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i != yearDigits || i == len(s) || s[i] != '-' {
		return false
	}
	for _, layout := range kyamlTimestamps {
		if _, err := time.Parse(layout, s); err == nil {
			return true
		}
	}

	return false
}
