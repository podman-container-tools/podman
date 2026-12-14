// Copyright (C) 2026 Yasuhiro Matsumoto <mattn.jp@gmail.com>.
//
// Use of this source code is governed by an MIT-style
// license that can be found in the LICENSE file.

//go:build sqlite_vec1

package sqlite3

/*
#cgo LDFLAGS: -lm
#cgo !windows LDFLAGS: -lpthread

int sqlite3_vec1_extra_init(const char*);
*/
import "C"

// Register the vec1 vector search extension (sqlite3-vec1.h) as an
// auto-extension so that it is available on every new connection.
func init() {
	C.sqlite3_vec1_extra_init(nil)
}
