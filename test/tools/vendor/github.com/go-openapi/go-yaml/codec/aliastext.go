// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package codec

import (
	"github.com/go-openapi/go-yaml/ast"
	"github.com/go-openapi/go-yaml/codec/internal/astutils"
	yamlerrors "github.com/go-openapi/go-yaml/errors"
	"github.com/go-openapi/go-yaml/internal/limits"
	"github.com/go-openapi/go-yaml/token"
)

// aliasText counts the bytes of text that a stream copies once an alias has been read. See limits.Text.
//
// An alias to a string shares the string, and costs nothing here. A []byte, a RawMessage and the argument of an
// unmarshaler belong to the caller, so each alias needs a copy.
//
// Text copied before the first alias does not count: without an alias, a document copies its own text once.
type aliasText struct {
	written int
	budget  int
	// tree is the node being decoded, for a decode without a source. add measures it when it first needs a budget.
	tree ast.Node
	// alias holds a copy of the token of the last alias read, for the error. followed is false before the first one.
	alias    token.Token
	followed bool
}

// follow records that the decode reads the node named by the alias at tk.
func (a *aliasText) follow(tk *token.Token) {
	if a == nil {
		return
	}
	a.followed = true
	if tk != nil {
		a.alias = *tk
	}
}

// add counts n bytes of text, and returns an error past the budget.
func (a *aliasText) add(n int) error {
	if a == nil || !a.followed {
		return nil
	}
	if a.tree != nil {
		a.budget, a.tree = limits.Text(astutils.CountText(a.tree)), nil
	}
	a.written = limits.Add(a.written, n)
	if a.written > a.budget {
		tk := a.alias

		return yamlerrors.NewExcessiveAliasText(a.written, a.budget, &tk)
	}

	return nil
}
