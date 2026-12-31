// Copyright © 2014 Steve Francia <spf@spf13.com>.
//
// Use of this source code is governed by an MIT-style
// license that can be found in the LICENSE file.

// Package cast provides easy and safe casting in Go.
package cast

import "time"

const errorMsg = "unable to cast %#v of type %T to %T"
const errorMsgWith = "unable to cast %#v of type %T to %T: %w"

// Basic is a type parameter constraint for functions accepting basic types.
//
// It represents the supported basic types this package can cast to.
type Basic interface {
	string | bool | Number | time.Time | time.Duration
}

// ToE casts any value to a [Basic] type.
func ToE[T Basic](i any) (T, error) {
	var t T

	var v any
	var err error

	switch any(t).(type) {
	case string:
		v, err = ToStringE(i)
	case bool:
		v, err = ToBoolE(i)
	case int:
		v, err = ToIntE(i)
	case int8:
		v, err = ToInt8E(i)
	case int16:
		v, err = ToInt16E(i)
	case int32:
		v, err = ToInt32E(i)
	case int64:
		v, err = ToInt64E(i)
	case uint:
		v, err = ToUintE(i)
	case uint8:
		v, err = ToUint8E(i)
	case uint16:
		v, err = ToUint16E(i)
	case uint32:
		v, err = ToUint32E(i)
	case uint64:
		v, err = ToUint64E(i)
	case float32:
		v, err = ToFloat32E(i)
	case float64:
		v, err = ToFloat64E(i)
	case time.Time:
		v, err = ToTimeE(i)
	case time.Duration:
		v, err = ToDurationE(i)
	}

	if err != nil {
		return t, err
	}

	return v.(T), nil
}

// Must is a helper that wraps a call to a cast function and panics if the error is non-nil.
func Must[T any](i any, err error) T {
	if err != nil {
		panic(err)
	}

	return i.(T)
}

// To casts any value to a [Basic] type.
func To[T Basic](i any) T {
	v, _ := ToE[T](i)

	return v
}
