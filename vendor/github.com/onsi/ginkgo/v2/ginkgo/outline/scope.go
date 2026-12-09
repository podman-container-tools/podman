package outline

import (
	"go/ast"
	"go/token"
)

// shadowedIdents returns the identifiers in f that refer to a declaration made
// inside a function (a parameter, a result, a variable, a constant or a type)
// rather than to something at file or package scope. Only identifiers for which
// watch returns true are reported.
//
// This is the part of name resolution the outline needs and ast.Object does
// not reliably provide: it lets a bare identifier be attributed to a
// dot-imported package. It does not need package-level declarations, because
// the compiler rejects a package-level declaration that collides with a
// dot-imported name.
func shadowedIdents(f *ast.File, watch func(name string) bool) map[*ast.Ident]struct{} {
	found := map[*ast.Ident]struct{}{}
	ast.Walk(&scopeWalker{watch: watch, found: found}, f)
	return found
}

// scope is one lexical block; the package and file scopes are the nil scope.
type scope struct {
	parent *scope
	names  map[string]struct{}
}

func (s *scope) has(name string) bool {
	for ; s != nil; s = s.parent {
		if _, ok := s.names[name]; ok {
			return true
		}
	}
	return false
}

type scopeWalker struct {
	scope *scope
	watch func(string) bool
	found map[*ast.Ident]struct{}
}

func (w *scopeWalker) child() *scopeWalker {
	return &scopeWalker{&scope{parent: w.scope, names: map[string]struct{}{}}, w.watch, w.found}
}

func (w *scopeWalker) declare(names ...*ast.Ident) {
	if w.scope == nil {
		return
	}
	for _, name := range names {
		w.scope.names[name.Name] = struct{}{}
	}
}

func (w *scopeWalker) declareFields(lists ...*ast.FieldList) {
	for _, list := range lists {
		if list == nil {
			continue
		}
		for _, field := range list.List {
			w.declare(field.Names...)
		}
	}
}

// declareReceiverTypeParams declares the type parameters of a generic receiver, as in `func (r G[T, U]) m()`.
func (w *scopeWalker) declareReceiverTypeParams(recv *ast.FieldList) {
	if recv == nil {
		return
	}
	for _, field := range recv.List {
		typ := field.Type
		if star, ok := typ.(*ast.StarExpr); ok {
			typ = star.X
		}
		var params []ast.Expr
		switch t := ast.Unparen(typ).(type) {
		case *ast.IndexExpr:
			params = []ast.Expr{t.Index}
		case *ast.IndexListExpr:
			params = t.Indices
		}
		for _, param := range params {
			if id, ok := param.(*ast.Ident); ok {
				w.declare(id)
			}
		}
	}
}

func (w *scopeWalker) walkFunction(recv *ast.FieldList, typ *ast.FuncType, body *ast.BlockStmt) {
	fw := w.child()
	fw.declareFields(recv, typ.TypeParams, typ.Params, typ.Results)
	fw.declareReceiverTypeParams(recv)
	if body != nil {
		ast.Walk(fw, body)
	}
}

func (w *scopeWalker) Visit(node ast.Node) ast.Visitor {
	switch n := node.(type) {
	case *ast.Ident:
		if w.watch(n.Name) && w.scope.has(n.Name) {
			w.found[n] = struct{}{}
		}
	case *ast.FuncDecl:
		w.walkFunction(n.Recv, n.Type, n.Body)
		return nil
	case *ast.FuncLit:
		w.walkFunction(nil, n.Type, n.Body)
		return nil
	case *ast.BlockStmt, *ast.IfStmt, *ast.ForStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.CaseClause, *ast.CommClause:
		return w.child()
	case *ast.RangeStmt:
		if n.Tok != token.DEFINE {
			return w
		}
		// The ranged-over expression is resolved before the loop variables come into scope.
		ast.Walk(w, n.X)
		rw := w.child()
		for _, expr := range []ast.Expr{n.Key, n.Value} {
			if id, ok := expr.(*ast.Ident); ok {
				rw.declare(id)
			}
		}
		ast.Walk(rw, n.Body)
		return nil
	case *ast.AssignStmt:
		if n.Tok != token.DEFINE {
			return w
		}
		for _, expr := range n.Rhs {
			ast.Walk(w, expr)
		}
		for _, expr := range n.Lhs {
			if id, ok := expr.(*ast.Ident); ok {
				w.declare(id)
			}
		}
		return nil
	case *ast.ValueSpec:
		if n.Type != nil {
			ast.Walk(w, n.Type)
		}
		for _, expr := range n.Values {
			ast.Walk(w, expr)
		}
		w.declare(n.Names...)
		return nil
	case *ast.TypeSpec:
		w.declare(n.Name)
	}
	return w
}
