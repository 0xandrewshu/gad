package store

import (
	"errors"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Locked reports whether err is a write that gave up on the database's write lock, which another connection held for all
// of busy_timeout (DSN). It's worth trying again, unlike a change that was refused.
func Locked(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_BUSY // the low byte: the rest says which kind
}
