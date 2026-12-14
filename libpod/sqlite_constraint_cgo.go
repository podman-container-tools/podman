//go:build !remote && (linux || freebsd) && cgo

package libpod

import (
	"errors"

	sqlite3 "github.com/mattn/go-sqlite3"
)

// isSQLiteConstraintUnique reports whether err is a UNIQUE or PRIMARY KEY
// constraint violation. Other constraint failures (foreign key, NOT NULL, …)
// return false so callers can map only name/ID collisions to “already exists”.
func isSQLiteConstraintUnique(err error) bool {
	return errors.Is(err, sqlite3.ErrConstraintUnique) || errors.Is(err, sqlite3.ErrConstraintPrimaryKey)
}
