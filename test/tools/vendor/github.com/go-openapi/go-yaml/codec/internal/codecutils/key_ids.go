// SPDX-FileCopyrightText: Copyright 2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package codecutils

import (
	"fmt"
	"reflect"

	"github.com/go-openapi/go-yaml/ast"
	yamlerrors "github.com/go-openapi/go-yaml/errors"
	"github.com/go-openapi/go-yaml/token"
)

// KeyID is the YAML identity of a mapping key: its kind and canonical name, as [ast.ComparedKeyName] gives them,
// and its token, for an error.
type KeyID struct {
	Name string
	Kind token.KeyKind
	At   *token.Token
}

// KeyIDs records the identity of each key a mapping wrote, by the Go key it decoded to.
//
// A "<<" lets a mapping's key override a merged key of the same identity. A Go destination may fold two
// identities onto one key: 1 and "1" are one key of a map[string]T and one field of a struct, 1 and 1.0 one key
// of a map[float64]T. A merged key under another identity is then a second key, which the destination cannot
// hold. A nil KeyIDs records nothing and finds no clash.
type KeyIDs map[any]KeyID

// IDOf returns the identity of the key node, and false for a key with no name, such as a collection.
func IDOf(node ast.Node) (KeyID, bool) {
	name, kind, named := ast.ComparedKeyName(node, nil)
	if !named {
		return KeyID{}, false
	}

	return KeyID{Name: name, Kind: kind, At: node.GetToken()}, true
}

// Record records the identity of node under k, the Go key it decoded to.
func (ids KeyIDs) Record(k reflect.Value, node ast.Node) {
	if ids == nil || !k.IsValid() || !k.Comparable() {
		return
	}
	if id, named := IDOf(node); named {
		ids[k.Interface()] = id
	}
}

// Set records id under key, unless id is unknown.
func (ids KeyIDs) Set(key any, id KeyID) {
	if ids == nil || id.At == nil {
		return
	}
	ids[key] = id
}

// Clash returns an error when merged, the identity of a key a "<<" brings in, lands on key under another identity
// than the key written there. It returns nil when either identity is unknown. into is the destination's type,
// for the message.
func (ids KeyIDs) Clash(key any, merged KeyID, into reflect.Type) error {
	held, known := ids[key]
	if !known || merged.At == nil || (held.Kind == merged.Kind && held.Name == merged.Name) {
		return nil
	}

	return yamlerrors.NewDuplicateKey(ClashMessage(key, held, merged, into), merged.At)
}

// NameClash returns the message for a key named name over held, an earlier key of another identity with the same
// name. It matches [yamlerrors.NewDuplicateKeyOf] for two own keys of one name.
func NameClash(name string, held KeyID) string {
	return fmt.Sprintf("two keys name the entry %q, first defined at [%d:%d]",
		name, held.At.Position.Line, held.At.Position.Column)
}

// ClashMessage returns the message for two keys of one mapping that land on one key of a destination of type into.
func ClashMessage(key any, held, merged KeyID, into reflect.Type) string {
	switch {
	case into.Kind() == reflect.Map && into.Key().Kind() == reflect.String:
		return NameClash(fmt.Sprint(key), held)
	case held.Kind == token.KeyFloat && merged.Kind == token.KeyFloat:
		return FloatCollision(held.Name, merged.Name)
	default:
		return fmt.Sprintf(`duplicate key "%v"`, key)
	}
}
