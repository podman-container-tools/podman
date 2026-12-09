package outline

import (
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/onsi/ginkgo/v2/types"
)

const (
	// undefinedTextAlt is used if the spec/container text cannot be derived
	undefinedTextAlt = "undefined"
)

// ginkgoMetadata holds useful bits of information for every entry in the outline
type ginkgoMetadata struct {
	// Name is the spec or container function name, e.g. `Describe` or `It`
	Name string `json:"name"`

	// Text is the `text` argument passed to specs, and some containers
	Text string `json:"text"`

	// Start is the position of first character of the spec or container block
	Start int `json:"start"`

	// End is the position of first character immediately after the spec or container block
	End int `json:"end"`

	Spec    bool     `json:"spec"`
	Focused bool     `json:"focused"`
	Pending bool     `json:"pending"`
	Labels  []string `json:"labels"`
}

// ginkgoNode is used to construct the outline as a tree
type ginkgoNode struct {
	ginkgoMetadata
	Nodes []*ginkgoNode `json:"nodes"`
}

func (n *ginkgoNode) isTableSubtree() bool {
	return strings.Contains(n.Name, "DescribeTableSubtree")
}

type walkFunc func(n *ginkgoNode)

func (n *ginkgoNode) PreOrder(f walkFunc) {
	f(n)
	for _, m := range n.Nodes {
		m.PreOrder(f)
	}
}

func (n *ginkgoNode) PostOrder(f walkFunc) {
	for _, m := range n.Nodes {
		m.PostOrder(f)
	}
	f(n)
}

func (n *ginkgoNode) Walk(pre, post walkFunc) {
	pre(n)
	for _, m := range n.Nodes {
		m.Walk(pre, post)
	}
	post(n)
}

// PropagateInheritedProperties propagates the Pending and Focused properties
// through the subtree rooted at n.
func (n *ginkgoNode) PropagateInheritedProperties() {
	n.PreOrder(func(thisNode *ginkgoNode) {
		for _, descendantNode := range thisNode.Nodes {
			if thisNode.Pending {
				descendantNode.Pending = true
				descendantNode.Focused = false
			}
			if thisNode.Focused && !descendantNode.Pending {
				descendantNode.Focused = true
			}
		}
	})
}

// BackpropagateUnfocus propagates the Focused property through the subtree
// rooted at n. It applies the rule described in the Ginkgo docs:
// > Nested programmatically focused specs follow a simple rule: if a
// > leaf-node is marked focused, any of its ancestor nodes that are marked
// > focus will be unfocused.
func (n *ginkgoNode) BackpropagateUnfocus() {
	focusedSpecInSubtreeStack := []bool{}
	n.PostOrder(func(thisNode *ginkgoNode) {
		if thisNode.Spec {
			focusedSpecInSubtreeStack = append(focusedSpecInSubtreeStack, thisNode.Focused)
			return
		}
		focusedSpecInSubtree := false
		for range thisNode.Nodes {
			focusedSpecInSubtree = focusedSpecInSubtree || focusedSpecInSubtreeStack[len(focusedSpecInSubtreeStack)-1]
			focusedSpecInSubtreeStack = focusedSpecInSubtreeStack[0 : len(focusedSpecInSubtreeStack)-1]
		}
		focusedSpecInSubtreeStack = append(focusedSpecInSubtreeStack, focusedSpecInSubtree)
		if focusedSpecInSubtree {
			thisNode.Focused = false
		}
	})

}

// dslReferences describes how a file refers to Ginkgo's DSL.
type dslReferences struct {
	// nodePackages and decoratorPackages hold the local names under which the file
	// imports the packages exporting nodes (containers, specs and setup) and
	// decorators. A dot import has the empty name.
	nodePackages      []string
	decoratorPackages []string
	// shadowed holds the identifiers that refer to a local declaration.
	shadowed map[*ast.Ident]struct{}
}

func newDSLReferences(f *ast.File) *dslReferences {
	d := &dslReferences{
		nodePackages:      packageNamesForImports(f, ginkgoImportPath, ginkgoImportPath+"/dsl/core", ginkgoImportPath+"/dsl/table"),
		decoratorPackages: packageNamesForImports(f, ginkgoImportPath, ginkgoImportPath+"/dsl/decorators"),
	}
	if !d.importsDSL() {
		return d
	}
	qualifiers := append(slices.Clone(d.nodePackages), d.decoratorPackages...)
	d.shadowed = shadowedIdents(f, func(name string) bool {
		return ast.IsExported(name) || slices.Contains(qualifiers, name)
	})
	return d
}

func (d *dslReferences) importsDSL() bool {
	return len(d.nodePackages) > 0 || len(d.decoratorPackages) > 0
}

// resolve returns the name of the identifier expr refers to when that identifier
// is exported by one of the given packages.
//
// A bare identifier is Ginkgo's when one of the packages was dot-imported and no
// local declaration shadows the name; a package-level declaration cannot, since
// the compiler rejects it. A qualified identifier is Ginkgo's when its qualifier
// is the local name of one of the packages and no local declaration shadows the
// qualifier.
func (d *dslReferences) resolve(expr ast.Expr, packages []string) (string, bool) {
	switch ex := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return ex.Name, slices.Contains(packages, "") && !d.isShadowed(ex)
	case *ast.SelectorExpr:
		qualifier, ok := ex.X.(*ast.Ident)
		if !ok {
			return "", false
		}
		return ex.Sel.Name, slices.Contains(packages, qualifier.Name) && !d.isShadowed(qualifier)
	default:
		return "", false
	}
}

func (d *dslReferences) isShadowed(id *ast.Ident) bool {
	_, shadowed := d.shadowed[id]
	return shadowed
}

// absoluteOffsetsForNode derives the absolute character offsets of the node start and
// end positions.
func absoluteOffsetsForNode(fset *token.FileSet, n ast.Node) (start, end int) {
	return fset.PositionFor(n.Pos(), false).Offset, fset.PositionFor(n.End(), false).Offset
}

// ginkgoNodeFromCallExpr derives an outline entry from a go AST subtree
// corresponding to a Ginkgo container or spec.
func ginkgoNodeFromCallExpr(fset *token.FileSet, ce *ast.CallExpr, dsl *dslReferences) (*ginkgoNode, bool) {
	identName, ok := dsl.resolve(ce.Fun, dsl.nodePackages)
	if !ok {
		return nil, false
	}

	n := ginkgoNode{}
	n.Name = identName
	n.Start, n.End = absoluteOffsetsForNode(fset, ce)
	n.Nodes = make([]*ginkgoNode, 0)
	switch identName {
	case "It", "Specify", "Entry":
		n.Spec = true
		n.Text = textOrAltFromCallExpr(ce, undefinedTextAlt)
		n.Labels = labelFromCallExpr(ce, dsl)
		n.Pending = pendingFromCallExpr(ce, dsl)
		return &n, true
	case "FIt", "FSpecify", "FEntry":
		n.Spec = true
		n.Focused = true
		n.Text = textOrAltFromCallExpr(ce, undefinedTextAlt)
		n.Labels = labelFromCallExpr(ce, dsl)
		return &n, true
	case "PIt", "PSpecify", "XIt", "XSpecify", "PEntry", "XEntry":
		n.Spec = true
		n.Pending = true
		n.Text = textOrAltFromCallExpr(ce, undefinedTextAlt)
		n.Labels = labelFromCallExpr(ce, dsl)
		return &n, true
	case "Context", "Describe", "When", "DescribeTable", "DescribeTableSubtree":
		n.Text = textOrAltFromCallExpr(ce, undefinedTextAlt)
		n.Labels = labelFromCallExpr(ce, dsl)
		n.Pending = pendingFromCallExpr(ce, dsl)
		return &n, true
	case "FContext", "FDescribe", "FWhen", "FDescribeTable", "FDescribeTableSubtree":
		n.Focused = true
		n.Text = textOrAltFromCallExpr(ce, undefinedTextAlt)
		n.Labels = labelFromCallExpr(ce, dsl)
		return &n, true
	case "PContext", "PDescribe", "PWhen", "XContext", "XDescribe", "XWhen", "PDescribeTable", "XDescribeTable", "PDescribeTableSubtree", "XDescribeTableSubtree":
		n.Pending = true
		n.Text = textOrAltFromCallExpr(ce, undefinedTextAlt)
		n.Labels = labelFromCallExpr(ce, dsl)
		return &n, true
	case "By":
		n.Text = textOrAltFromCallExpr(ce, undefinedTextAlt)
		return &n, true
	case "AfterEach", "BeforeEach":
		return &n, true
	case "JustAfterEach", "JustBeforeEach":
		return &n, true
	case "AfterSuite", "BeforeSuite":
		return &n, true
	case "SynchronizedAfterSuite", "SynchronizedBeforeSuite":
		return &n, true
	default:
		return nil, false
	}
}

// textOrAltFromCallExpr tries to derive the "text" of a Ginkgo spec or
// container. If it cannot derive it, it returns the alt text.
func textOrAltFromCallExpr(ce *ast.CallExpr, alt string) string {
	text, defined := textFromCallExpr(ce)
	if !defined {
		return alt
	}
	return text
}

// textFromCallExpr tries to derive the "text" of a Ginkgo spec or container. If
// it cannot derive it, it returns false.
func textFromCallExpr(ce *ast.CallExpr) (string, bool) {
	if len(ce.Args) < 1 {
		return "", false
	}
	text, ok := ce.Args[0].(*ast.BasicLit)
	if !ok {
		return "", false
	}
	switch text.Kind {
	case token.CHAR, token.STRING:
		// For token.CHAR and token.STRING, Value is quoted
		unquoted, err := strconv.Unquote(text.Value)
		if err != nil {
			// If unquoting fails, just use the raw Value
			return text.Value, true
		}
		return unquoted, true
	default:
		return text.Value, true
	}
}

func labelFromCallExpr(ce *ast.CallExpr, dsl *dslReferences) []string {
	labels := []string{}
	if len(ce.Args) < 2 {
		return labels
	}
	for _, arg := range ce.Args[1:] {
		if call, ok := ast.Unparen(arg).(*ast.CallExpr); ok {
			if name, ok := dsl.resolve(call.Fun, dsl.decoratorPackages); ok && name == "Label" {
				labels = append(labels, extractLabels(call)...)
			}
		}
	}
	return labels
}

func extractLabels(expr *ast.CallExpr) []string {
	out := []string{}
	for _, arg := range expr.Args {
		switch expr := arg.(type) {
		case *ast.BasicLit:
			if expr.Kind == token.STRING {
				unquoted, err := strconv.Unquote(expr.Value)
				if err != nil {
					unquoted = expr.Value
				}
				validated, err := types.ValidateAndCleanupLabel(unquoted, types.CodeLocation{})
				if err == nil {
					out = append(out, validated)
				}
			}
		}
	}

	return out
}

func pendingFromCallExpr(ce *ast.CallExpr, dsl *dslReferences) bool {
	if len(ce.Args) < 2 {
		return false
	}
	for _, arg := range ce.Args[1:] {
		if call, ok := ast.Unparen(arg).(*ast.CallExpr); ok {
			arg = call.Fun
		}
		if name, ok := dsl.resolve(arg, dsl.decoratorPackages); ok && name == "Pending" {
			return true
		}
	}
	return false
}
