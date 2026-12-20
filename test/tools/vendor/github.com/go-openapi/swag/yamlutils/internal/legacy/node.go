// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package legacy

import (
	"fmt"
	"strconv"

	yaml "go.yaml.in/yaml/v3"
)

// defaultMaxNestingDepth caps the recursion depth of the YAML<->JSON transforms to
// guard against stack-overflow on deeply nested (possibly adversarial) input.
//
// It matches the limit enforced by go.yaml.in/yaml/v3's own parser and by
// encoding/json's decoder.
const defaultMaxNestingDepth = 10000

// Bounds on YAML anchor/alias expansion.
//
// go.yaml.in/yaml/v3 enforces these when decoding into Go values, but that guard is
// coupled to the library's own tree walk: when we decode into a low-level [yaml.Node]
// (to preserve key order) and expand aliases ourselves in [yamlWalker.node], we bypass
// it. We therefore reproduce it here, with the same constants and ratio schedule as the
// library's decoder (see go.yaml.in/yaml/v3 decode.go, "excessive aliasing").
const (
	aliasCountThreshold  = 100
	decodeCountThreshold = 1000

	// 400,000 decode operations is ~500kb of dense object declarations, or
	// ~5kb of dense object declarations with 10000% alias expansion.
	aliasRatioRangeLow = 400000
	// 4,000,000 decode operations is ~5MB of dense object declarations.
	aliasRatioRangeHigh = 4000000
	aliasRatioRange     = float64(aliasRatioRangeHigh - aliasRatioRangeLow)

	// tolerated share of alias-driven decodes: from aliasRatioSmall (small/medium documents)
	// down to aliasRatioLarge (very large ones), interpolated with slope aliasRatioSlope.
	aliasRatioSmall = 0.99
	aliasRatioLarge = 0.10
	aliasRatioSlope = aliasRatioSmall - aliasRatioLarge
)

// Bound on the text that aliases write, as in github.com/go-openapi/go-yaml (internal/limits.Text).
//
// The node counts above do not bound the text: 1,000 aliases to one 64 KB scalar pass them,
// and write 64 MB of JSON from 66 KB of YAML. Aliases may write aliasTextFloor bytes, plus
// aliasTextPerByte bytes for each byte of key and scalar text in the document.
const (
	aliasTextFloor   = 1 << 20
	aliasTextPerByte = 256
)

var (
	// errMaxNestingDepth is returned when a document nests deeper than [defaultMaxNestingDepth].
	errMaxNestingDepth = fmt.Errorf("maximum nesting depth of %d exceeded: %w", defaultMaxNestingDepth, ErrYAML)

	// errExcessiveAliasing is returned when anchor/alias expansion is disproportionate to the
	// size of the document, i.e. an "alias bomb".
	errExcessiveAliasing = fmt.Errorf("document contains excessive aliasing: %w", ErrYAML)

	// errExcessiveAliasText is returned when aliases write more text than [aliasTextBudget] allows.
	errExcessiveAliasText = fmt.Errorf("document aliases expand to excessive text: %w", ErrYAML)
)

// allowedAliasRatio scales the tolerated share of alias-driven decode operations from 99%
// for small-to-medium documents down to 10% for very large ones, mirroring go.yaml.in/yaml/v3.
func allowedAliasRatio(decodeCount int) float64 {
	switch {
	case decodeCount <= aliasRatioRangeLow:
		return aliasRatioSmall
	case decodeCount >= aliasRatioRangeHigh:
		return aliasRatioLarge
	default:
		return aliasRatioSmall - aliasRatioSlope*(float64(decodeCount-aliasRatioRangeLow)/aliasRatioRange)
	}
}

// yamlWalker carries the state needed to bound a single YAML-tree traversal:
// anchor/alias expansion accounting and cycle detection.
//
// A fresh walker is created per top-level conversion; it is threaded (not copied) through
// the whole recursive walk so its counters accumulate across the entire document.
type yamlWalker struct {
	decodeCount int
	aliasCount  int
	aliasDepth  int
	aliases     map[*yaml.Node]bool // anchors currently being expanded, for cycle detection

	// root is the tree the walk converts. The first alias measures its text to set textBudget.
	root        *yaml.Node
	textBudget  int
	textWritten int

	// annotated is set once an error has its context, so the levels above return it unchanged.
	// Wrapping it again at each level copies the message, and costs O(depth²) bytes.
	annotated bool
}

func newYAMLWalker(root *yaml.Node) *yamlWalker {
	return &yamlWalker{aliases: make(map[*yaml.Node]bool), root: root}
}

// annotate adds msg to err once per walk: the deepest level that fails names the failure.
func (w *yamlWalker) annotate(err error, msg string) error {
	if w.annotated {
		return err
	}
	w.annotated = true

	return fmt.Errorf("%s: %w: %w", msg, err, ErrYAML)
}

// accountText adds n bytes of key or scalar text written for an alias, and fails past the budget.
func (w *yamlWalker) accountText(n int) error {
	if w.aliasDepth == 0 {
		return nil
	}
	if w.textBudget == 0 {
		w.textBudget = aliasTextBudget(w.root)
	}

	w.textWritten += n
	if w.textWritten > w.textBudget {
		return errExcessiveAliasText
	}

	return nil
}

// aliasTextBudget returns the bytes of text that aliases may write for the tree under root.
func aliasTextBudget(root *yaml.Node) int {
	return aliasTextFloor + aliasTextPerByte*treeText(root)
}

// treeText returns the bytes of key and scalar text in the tree under root, without following aliases.
func treeText(root *yaml.Node) int {
	if root == nil {
		return 0
	}

	var n int
	stack := []*yaml.Node{root}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if node.Kind == yaml.ScalarNode {
			n += len(node.Value)
		}
		stack = append(stack, node.Content...)
	}

	return n
}

// account records one processed node and fails if alias expansion has become excessive.
func (w *yamlWalker) account() error {
	w.decodeCount++
	if w.aliasDepth > 0 {
		w.aliasCount++
	}

	if w.aliasCount > aliasCountThreshold &&
		w.decodeCount > decodeCountThreshold &&
		float64(w.aliasCount)/float64(w.decodeCount) > allowedAliasRatio(w.decodeCount) {
		return errExcessiveAliasing
	}

	return nil
}

func (w *yamlWalker) node(root *yaml.Node, depth int) (any, error) {
	if depth > defaultMaxNestingDepth {
		return nil, errMaxNestingDepth
	}
	if err := w.account(); err != nil {
		return nil, err
	}

	switch root.Kind {
	case yaml.DocumentNode:
		return w.document(root, depth)
	case yaml.SequenceNode:
		return w.sequence(root, depth)
	case yaml.MappingNode:
		return w.mapping(root, depth)
	case yaml.ScalarNode:
		if err := w.accountText(len(root.Value)); err != nil {
			return nil, err
		}
		return yamlScalar(root)
	case yaml.AliasNode:
		return w.alias(root, depth)
	default:
		return nil, fmt.Errorf("unsupported YAML node type: %v: %w", root.Kind, ErrYAML)
	}
}

// alias resolves an anchor reference, expanding the anchored subtree. It detects cycles
// (an anchor whose expansion transitively references itself) and accounts the expansion
// against the alias-bomb budget via [yamlWalker.aliasDepth].
func (w *yamlWalker) alias(node *yaml.Node, depth int) (any, error) {
	if node.Alias == nil {
		return nil, fmt.Errorf("invalid YAML alias node %q: %w", node.Value, ErrYAML)
	}
	if w.aliases[node.Alias] {
		return nil, fmt.Errorf("anchor %q contains itself: %w", node.Value, ErrYAML)
	}

	w.aliases[node.Alias] = true
	w.aliasDepth++
	out, err := w.node(node.Alias, depth+1)
	w.aliasDepth--
	delete(w.aliases, node.Alias)

	return out, err
}

func (w *yamlWalker) document(node *yaml.Node, depth int) (any, error) {
	if len(node.Content) != 1 {
		return nil, fmt.Errorf("unexpected YAML Document node content length: %d: %w", len(node.Content), ErrYAML)
	}
	return w.node(node.Content[0], depth+1)
}

func (w *yamlWalker) mapping(node *yaml.Node, depth int) (any, error) {
	const sensibleAllocDivider = 2 // nodes concatenate (key,value) sequences
	m := make(YAMLMapSlice, len(node.Content)/sensibleAllocDivider)

	if err := m.unmarshalYAML(w, node, depth); err != nil {
		return nil, err
	}

	return m, nil
}

func (w *yamlWalker) sequence(node *yaml.Node, depth int) (any, error) {
	s := make([]any, 0)

	for i := range len(node.Content) {
		v, err := w.node(node.Content[i], depth+1)
		if err != nil {
			return nil, w.annotate(err, "unable to decode YAML sequence value")
		}
		s = append(s, v)
	}
	return s, nil
}

const ( // See https://yaml.org/type/
	yamlStringScalar = "tag:yaml.org,2002:str"
	yamlIntScalar    = "tag:yaml.org,2002:int"
	yamlBoolScalar   = "tag:yaml.org,2002:bool"
	yamlFloatScalar  = "tag:yaml.org,2002:float"
	yamlTimestamp    = "tag:yaml.org,2002:timestamp"
	yamlNull         = "tag:yaml.org,2002:null"
)

func yamlScalar(node *yaml.Node) (any, error) {
	switch node.LongTag() {
	case yamlStringScalar:
		return node.Value, nil
	case yamlBoolScalar:
		b, err := strconv.ParseBool(node.Value)
		if err != nil {
			return nil, fmt.Errorf("unable to process scalar node. Got %q. Expecting bool content: %w: %w", node.Value, err, ErrYAML)
		}
		return b, nil
	case yamlIntScalar:
		i, err := strconv.ParseInt(node.Value, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("unable to process scalar node. Got %q. Expecting integer content: %w: %w", node.Value, err, ErrYAML)
		}
		return i, nil
	case yamlFloatScalar:
		f, err := strconv.ParseFloat(node.Value, 64)
		if err != nil {
			return nil, fmt.Errorf("unable to process scalar node. Got %q. Expecting float content: %w: %w", node.Value, err, ErrYAML)
		}
		return f, nil
	case yamlTimestamp:
		// YAML timestamp is marshaled as string, not time
		return node.Value, nil
	case yamlNull:
		return nil, nil //nolint:nilnil
	default:
		return nil, fmt.Errorf("YAML tag %q is not supported: %w", node.LongTag(), ErrYAML)
	}
}

func yamlStringScalarC(node *yaml.Node) (string, error) {
	if node.Kind != yaml.ScalarNode {
		return "", fmt.Errorf("expecting a string scalar but got node.Kind(%d): %w", node.Kind, ErrYAML)
	}
	switch node.LongTag() {
	case yamlStringScalar, yamlIntScalar, yamlFloatScalar:
		return node.Value, nil
	default:
		return "", fmt.Errorf("YAML tag %q is not supported as map key: %w", node.LongTag(), ErrYAML)
	}
}
