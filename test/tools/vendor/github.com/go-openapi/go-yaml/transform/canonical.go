// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package transform

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/go-openapi/go-yaml/ast"
	"github.com/go-openapi/go-yaml/token"
)

// CanonicalScalars writes every plain scalar in a spelling YAML 1.1 and YAML 1.2 read alike, and drops the tags that
// spelling makes redundant. The output reads the same under either version.
//
// Each scalar is resolved under its document's version, then written:
//
//   - a boolean as true or false: a 1.1 "yes" or "Off" too;
//   - a null as null, "~" included;
//   - an integer in decimal: "0x1F" is 31, and a 1.1 "017" is 15 where a 1.2 one is 17;
//   - a float as written where both versions read it as the same float; otherwise with its digits kept, a digit on
//     each side of the ".", no "_", no padding zeros, and the signed exponent 1.1 needs: "1e3" is 1.0e+3, and a 1.1
//     "1_000.50" is 1000.5;
//   - an infinity as .inf or -.inf, and a NaN as .nan;
//   - a string that either version would read as something else, quoted: "on" under 1.2;
//   - a 1.1 timestamp with the tag 1.2 needs: "!!timestamp 2001-12-14";
//   - a 1.1 merge key "<<" as "!!merge <<".
//
// A tag the canonical spelling makes redundant goes: "!!int 0x1F" is 31, "!!str 123" is "123", "!!map" over a
// mapping goes. A tag that carries a meaning stays, and the scalar after it is left as written: "!!timestamp",
// "!!binary", "!!merge", a local tag such as "!foo".
//
// A string is quoted in the style [QuoteStyle] sets, and in double quotes where none is set.
func CanonicalScalars() Rewrite {
	return func(n *normalizer) { n.canonical = true }
}

// redundantTags are the tags whose type the canonical spelling of a node already resolves to.
var redundantTags = map[string]ast.NodeType{
	"!!str":   ast.StringType,
	"!!int":   ast.IntegerType,
	"!!float": ast.FloatType,
	"!!bool":  ast.BoolType,
	"!!null":  ast.NullType,
	"!!map":   ast.MappingType,
	"!!seq":   ast.SequenceType,
}

// heldTag is a tag waiting for the piece that shows what it stands on, with the anchor pieces written after it.
type heldTag struct {
	node  *ast.TagNode
	lead  []byte
	text  []byte
	depth int
	props []Piece
}

// releaseHeldTag passes p to the tag CanonicalScalars holds, if any, and reports whether it took p.
//
// forced is the type a dropped tag gives the scalar p holds, and keep reports that p stays as written, as
// [normalizer.releaseTag] returns them.
func (n *normalizer) releaseHeldTag(w io.Writer, p Piece) (forced ast.NodeType, keep, done bool, err error) {
	switch {
	case n.tag != nil && p.Role == RoleAnchor:
		n.tag.props = append(n.tag.props, Piece{Lead: p.Lead, Text: p.Text, Node: p.Node})

		return 0, false, true, nil
	case n.tag != nil && p.Role == RoleComment && n.stripComments:
		// The comment goes and the tag stays held, ending on the comment's line break.
		n.tag.endLine(p.Text)

		return 0, false, true, nil
	case n.tag != nil:
		// A comment that stays releases the tag, which is written before it.
		if forced, keep, err = n.releaseTag(w, p); err != nil {
			return 0, false, true, err
		}
	}

	switch p.Role {
	case RoleComment:
		// "!!str # c" over "0x1": the tag stays, and so does the scalar after the comment. A key after the comment
		// starts the mapping the tag stands on, and is rewritten.
		n.keepNext = n.keepNext || keep
	case RoleValue:
		keep = keep || n.keepNext
		n.keepNext = false
	default:
		n.keepNext = false
	}

	return forced, keep, false, nil
}

// holdTag takes a tag piece under CanonicalScalars, and reports whether it took it.
//
// A 1.1 timestamp is written at once: the parser puts an implicit "!!timestamp" on the scalar, and the walk hands
// the scalar over as the tag's piece. 1.2 reads the text as a string, so the tag is written out.
//
// An explicit tag is held. The walk hands a tag over before the parse reads what the tag stands on, so the next
// pieces decide whether it goes.
func (n *normalizer) holdTag(w io.Writer, p Piece) (bool, error) {
	node, ok := p.Node.(*ast.TagNode)
	if !ok || p.Token == nil {
		return false, nil
	}
	if p.Token.Type != token.TagType {
		if err := n.writeFiller(w); err != nil {
			return true, err
		}
		if err := n.writeLead(w, p.Lead); err != nil {
			return true, err
		}

		return true, n.writeText(w, append([]byte("!!timestamp "), p.Text...))
	}

	n.tag = &heldTag{node: node, lead: p.Lead, text: p.Text, depth: p.Depth}

	return true, nil
}

// releaseTag writes or drops the held tag, now that p shows what it stands on, and returns the type the tag gives
// the scalar p holds where the tag goes, or 0. keep reports that the tag stays, so the scalar stays as written.
func (n *normalizer) releaseTag(w io.Writer, p Piece) (forced ast.NodeType, keep bool, err error) {
	tag := n.tag
	n.tag = nil

	want := redundantTagType(tag.node)
	content := contentType(p, tag.depth, tag.breakAfter(p))
	if tag.standsOn(p.Node) {
		// A key the tag is written on, such as "!!merge <<:", is the tag's scalar and not the start of a mapping.
		content = p.Node.Type()
	}
	scalar := content != ast.MappingType && content != ast.SequenceType
	// The parser sets the tag's value once it has read a scalar, so a scalar tag goes only from the node it stands
	// on: "h: !!str" stands on an empty string, and the key after it shows nothing about the tag.
	own := !scalar || tag.standsOn(p.Node)
	drop := want != 0 && own && tagMatches(want, content, p)

	if drop {
		n.dropTag(tag)
	} else {
		if err := n.writeFiller(w); err != nil {
			return 0, false, err
		}
		if err := n.writeLead(w, tag.lead); err != nil {
			return 0, false, err
		}
		if err := n.writeText(w, tag.text); err != nil {
			return 0, false, err
		}
	}
	for _, prop := range tag.props {
		if err := n.writeFiller(w); err != nil {
			return 0, false, err
		}
		if err := n.writeLead(w, prop.Lead); err != nil {
			return 0, false, err
		}
		if err := n.writeText(w, prop.Text); err != nil {
			return 0, false, err
		}
	}

	switch {
	case !scalar:
		return 0, false, nil
	case !own:
		// The tag may stand on p all the same; leave p as written.
		return 0, true, nil
	case drop:
		return want, false, nil
	default:
		return 0, true, nil
	}
}

// dropTag leaves tag out of the output, and sets the blanks held before the next piece.
func (n *normalizer) dropTag(tag *heldTag) {
	lead := tag.lead
	if !n.written {
		// As writeLead does: no line break opens the output.
		lead = lead[lastBreakEnd(lead):]
	}
	trailing := tag.text[len(bytes.TrimRight(tag.text, " \t\r\n")):]
	end := lastBreakEnd(trailing)
	switch {
	case end == 0:
		// The tag shares its line with what follows, which takes the tag's column: "- !!str  a: 1" is "- a: 1", and
		// the key stays above the next one.
		n.filler = append(n.filler, lead...)
		n.trimLead = true
	case lastBreakEnd(n.filler) > 0:
		// The tag stood on a line of its own, and the line goes.
		n.filler = append(n.filler[:lastBreakEnd(n.filler)], trailing[end:]...)
	case n.atLineStart || !n.written:
		n.filler = append(n.filler[:0], trailing[end:]...)
	default:
		// "e: !!map" and a line break: the break stays, and the space before the tag goes.
		n.filler = append(n.filler[:0], trailing...)
	}
}

// endLine ends the held tag, or the last anchor after it, on the line break that ends comment, unless a line
// break already follows it.
func (t *heldTag) endLine(comment []byte) {
	last := &t.text
	if len(t.props) > 0 {
		last = &t.props[len(t.props)-1].Text
	}
	trimmed := bytes.TrimRight(*last, " \t\r\n")
	if lastBreakEnd((*last)[len(trimmed):]) > 0 {
		return
	}
	*last = slices.Concat(trimmed, comment[len(bytes.TrimRight(comment, "\r\n")):])
}

// standsOn reports whether the tag, or an anchor written after it, has node as its value.
func (t *heldTag) standsOn(node ast.Node) bool {
	if node == nil {
		return false
	}
	if ast.Unwrap(t.node.Value) == node {
		return true
	}
	for _, prop := range t.props {
		if prop.Node != nil && ast.Unwrap(prop.Node) == node {
			return true
		}
	}

	return false
}

// redundantTagType returns the type a core tag names, or 0 for a tag the canonical spelling cannot stand for.
//
// It reads the tag's URI, so "!TAG2!int" under "%TAG !TAG2! tag:yaml.org,2002:" is an int tag, and "!!int" under a
// "%TAG !!" line that points elsewhere is not.
func redundantTagType(tag *ast.TagNode) ast.NodeType {
	keyword, reserved := token.ReservedTagOf(tag.URI)
	if !reserved {
		return 0
	}

	return redundantTags[string(keyword)]
}

// contentType returns what the piece after a tag at depth shows the tag stands on: a mapping or a sequence, the
// type of a scalar, or 0 where the piece shows nothing a tag can go from.
func contentType(p Piece, depth int, breakBefore bool) ast.NodeType {
	if p.Token != nil && p.Role == RoleIndicator {
		switch p.Token.Type {
		case token.MappingStartType:
			return ast.MappingType
		case token.SequenceStartType:
			return ast.SequenceType
		case token.SequenceEntryType:
			if p.Depth > depth {
				return ast.SequenceType
			}
		default:
			// nothing a tag stands on
		}

		return 0
	}
	if p.Role != RoleKey && p.Role != RoleValue || p.Node == nil {
		return 0
	}
	if p.Key && breakBefore {
		// Properties on a line of their own stand on the block mapping below them; on the key's line they stand on
		// the key.
		return ast.MappingType
	}

	return p.Node.Type()
}

// breakAfter reports whether a line break follows the held tag and its anchors before p.
func (t *heldTag) breakAfter(p Piece) bool {
	last := t.text
	if len(t.props) > 0 {
		last = t.props[len(t.props)-1].Text
	}

	return bytes.ContainsAny(last, "\r\n") || bytes.ContainsAny(p.Lead, "\r\n")
}

// tagMatches reports whether a tag of type want can go from content: the canonical spelling of content resolves to
// want with no tag.
func tagMatches(want, content ast.NodeType, p Piece) bool {
	switch want {
	case ast.StringType:
		// Any scalar the document wrote: canonicalText quotes the text where a version would read another type.
		return content != 0 && content != ast.MappingType && content != ast.SequenceType &&
			p.Token != nil && p.Token.Value != "" && content != ast.MergeKeyType
	case ast.FloatType:
		return content == ast.FloatType || content == ast.IntegerType || content == ast.InfinityType ||
			content == ast.NanType
	case ast.NullType:
		return content == ast.NullType && p.Token != nil && p.Token.Value != ""
	default:
		return content == want
	}
}

// canonicalText returns the canonical spelling of a key or value piece, or nil to leave it as written.
//
// forced is the type a tag the rewrite dropped gave the scalar, or 0.
func (n *normalizer) canonicalText(p Piece, forced ast.NodeType) []byte {
	if p.Node == nil || p.Token == nil {
		return nil
	}

	text := string(bytes.TrimRight(p.Text, " \t\r\n"))
	quotedText := p.Token.Type == token.SingleQuoteType || p.Token.Type == token.DoubleQuoteType

	switch forced {
	case ast.StringType:
		if quotedText || p.Node.Type() == ast.LiteralType || !readsAsAnotherType(p.Token.Value) {
			return nil
		}

		return []byte(quoted(p.Token.Value, n.stringQuote(p.Token.Value)))
	case ast.FloatType:
		if integer, ok := p.Node.(*ast.IntegerNode); ok {
			// The integer in decimal, which keeps every digit, with ".0" after it.
			if spelled, ok := spellDecimal(fmt.Sprint(integer.GetValue())); ok && readsAsFloat(spelled) {
				return []byte(spelled)
			}

			return nil
		}
	default:
		// the scalar's own type stands
	}

	var canonical string
	switch node := p.Node.(type) {
	case *ast.BoolNode:
		canonical = strconv.FormatBool(node.Value)
	case *ast.NullNode:
		if text == "" {
			return nil
		}
		canonical = "null"
	case *ast.IntegerNode:
		canonical = fmt.Sprint(node.GetValue())
	case *ast.FloatNode:
		canonical = canonicalFloat(text, node.GetValue(), quotedText)
	case *ast.InfinityNode:
		canonical = ".inf"
		if node.Value < 0 {
			canonical = "-.inf"
		}
	case *ast.NanNode:
		canonical = ".nan"
	case *ast.MergeKeyNode:
		canonical = "!!merge <<"
	case *ast.StringNode:
		if quotedText || !readsAsAnotherType(node.Value) {
			return nil
		}
		canonical = quoted(node.Value, n.stringQuote(node.Value))
	default:
		return nil
	}
	if canonical == "" || canonical == text {
		return nil
	}

	return []byte(canonical)
}

// stringQuote returns the quote style a string takes under CanonicalScalars.
func (n *normalizer) stringQuote(value string) Quote {
	if n.quote == SingleQuote && singleQuotable(value) {
		return SingleQuote
	}

	return DoubleQuote
}

// readsAsAnotherType reports whether a plain scalar spelling value reads as something other than a string under
// YAML 1.1 or YAML 1.2.
func readsAsAnotherType(value string) bool {
	if token.ScalarType(value, token.Schema11) != token.StringType ||
		token.ScalarType(value, token.Schema12) != token.StringType {
		return true
	}
	if value == "<<" {
		return true
	}
	_, timestamp := token.ParseTimestamp(value)

	return timestamp
}

// canonicalFloat returns the spelling of a float both versions read alike, or "" to leave the text as written.
//
// The text stays where both versions read it as a float, and is read alike: a "_" or a ":" is 1.1 only. Otherwise
// spellDecimal rewrites the text and keeps its digits. A 1.1 base-60 float such as "20:30.15" is spelled from its
// float64 value, as encoding/json writes it.
func canonicalFloat(text string, value any, quotedText bool) string {
	if !quotedText && readsAsFloat(text) && !strings.ContainsAny(text, "_:") {
		return text
	}

	spelled, ok := spellDecimal(text)
	if strings.Contains(text, ":") {
		f, isFloat := value.(float64)
		spelled, ok = formatFloat(f), isFloat && !math.IsInf(f, 0) && !math.IsNaN(f)
	}
	if !ok || !readsAsFloat(spelled) {
		return ""
	}

	return spelled
}

// readsAsFloat reports whether YAML 1.1 and YAML 1.2 both read text as a float.
func readsAsFloat(text string) bool {
	return token.ScalarType(text, token.Schema11) == token.FloatType &&
		token.ScalarType(text, token.Schema12) == token.FloatType
}

// spellDecimal rewrites a decimal number in the form both versions read as a float, and keeps its digits.
//
// It drops the "_" separators, a "+" sign, the zeros that lead the whole part and those that end the fraction, and the
// zeros that pad the exponent. It writes a digit on each side of the ".", and a sign on the exponent, which YAML 1.1
// needs: "1e3" is "1.0e+3", "+007.50" is "7.5". It reports false where text is not a decimal number.
func spellDecimal(text string) (string, bool) {
	s := strings.ReplaceAll(text, "_", "")
	sign := ""
	if s != "" && (s[0] == '-' || s[0] == '+') {
		if s[0] == '-' {
			sign = "-"
		}
		s = s[1:]
	}

	mantissa, exponent, hasExponent := strings.Cut(strings.ToLower(s), "e")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	if !allDigits(whole+fraction) || whole+fraction == "" {
		return "", false
	}
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	fraction = strings.TrimRight(fraction, "0")
	if fraction == "" {
		fraction = "0"
	}
	spelled := sign + whole + "." + fraction
	if !hasExponent {
		return spelled, true
	}

	expSign := "+"
	if exponent != "" && (exponent[0] == '-' || exponent[0] == '+') {
		if exponent[0] == '-' {
			expSign = "-"
		}
		exponent = exponent[1:]
	}
	if exponent == "" || !allDigits(exponent) {
		return "", false
	}
	exponent = strings.TrimLeft(exponent, "0")
	if exponent == "" {
		exponent = "0"
	}

	return spelled + "e" + expSign + exponent, true
}

func allDigits(s string) bool {
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return false
		}
	}

	return true
}

// formatFloat spells a 1.1 base-60 float's value as encoding/json does -- plain digits from 1e-6 to 1e21, an exponent
// outside, with no zero padding in it -- and adds the "." YAML 1.1 reads a float by: 1000 is "1000.0".
func formatFloat(f float64) string {
	abs := math.Abs(f)
	format := byte('f')
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		format = 'e'
	}
	s := strconv.FormatFloat(f, format, -1, 64)

	mantissa, exponent, hasExponent := strings.Cut(s, "e")
	if !strings.Contains(mantissa, ".") {
		mantissa += ".0"
	}
	if !hasExponent {
		return mantissa
	}
	sign, digits := exponent[:1], strings.TrimLeft(exponent[1:], "0")
	if digits == "" {
		digits = "0"
	}

	return mantissa + "e" + sign + digits
}
