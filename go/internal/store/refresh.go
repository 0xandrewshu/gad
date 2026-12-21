package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gad/internal/store/db"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// What Refresh did, or why it did nothing.
const (
	RefreshCurrent = "current" // the copy has everything the original has
	RefreshDone    = "done"    // the copy has the original's content now
	RefreshOwn     = "own"     // the copy has writes of its own, which would be lost
	RefreshInUse   = "in_use"  // another connection has the copy open
)

// Refreshed is what Refresh did.
type Refreshed struct {
	State  string
	Behind int    // how many writes the original had that the copy didn't
	Own    int    // how many the copy has that the original doesn't
	Backup string // RefreshDone: the copy as it was
}

// Refresh brings the database at path, a copy of the one at from (CopyFile), up to date with it, when it's behind, has no
// writes of its own and nobody else has it open. The copy as it was is kept as a backup, as before a restore, or as before
// an upgrade when it's at an older version. The new content is at this gad's version. The original is only read.
//
// A write is a change, a run, a request or a comment on one, or a machine that joined, was renamed or was revoked. A few
// small ones are in none of these, such as a request's priority and when a machine was last seen: the copy loses those,
// and the backup has them. So it does an update of a request that the original has too and that was updated there later:
// only the last update of each is known.
func Refresh(ctx context.Context, from, path string, o BackupOptions) (Refreshed, error) {
	release, err := lockDir(path)
	if err != nil {
		return Refreshed{}, err
	}
	defer release()
	for _, p := range []string{from, path} {
		if have, known, err := Version(ctx, p); err != nil {
			return Refreshed{}, fmt.Errorf("read the version of %s: %w", p, err)
		} else if have > known {
			return Refreshed{}, &NewerError{Path: p, Have: have, Known: known}
		}
	}
	// A first look, which needs neither a copy nor the database to itself: most times there's nothing to do.
	theirs, err := writesAt(ctx, from)
	if err != nil {
		return Refreshed{}, err
	}
	ours, err := writesAt(ctx, path)
	if err != nil {
		return Refreshed{}, err
	}
	if r := compareWrites(theirs, ours); r.State != RefreshDone {
		return r, nil
	}

	dir, err := os.MkdirTemp("", "gad-refresh-") // readable by the user alone
	if err != nil {
		return Refreshed{}, err
	}
	defer os.RemoveAll(dir) //nolint:errcheck // a copy in the temporary directory
	fresh := filepath.Join(dir, "gad.db")
	if err := CopyFile(ctx, from, fresh); err != nil {
		return Refreshed{}, err
	}
	st, err := Open(ctx, fresh) // upgrades it
	if err != nil {
		return Refreshed{}, err
	}
	theirs, err = readWrites(ctx, st.db)
	if err = errors.Join(err, st.Close()); err != nil {
		return Refreshed{}, err
	}
	r, err := replaceUnused(ctx, path, fresh, theirs, o)
	if r.State == RefreshInUse {
		r.Behind = theirs.notIn(ours)
	}
	return r, err
}

// replaceUnused does Refresh's write: with the database at path to itself, so that nobody can write to it between the
// second look and the end, it puts in what's in fresh, whose writes are theirs.
func replaceUnused(ctx context.Context, path, fresh string, theirs writes, o BackupOptions) (r Refreshed, err error) {
	alone, err := sql.Open("sqlite", exclusiveDSN(path))
	if err != nil {
		return Refreshed{}, err
	}
	defer func() { err = errors.Join(err, alone.Close()) }()
	alone.SetMaxOpenConns(1) // the lock is its one connection's
	ours, err := readWrites(ctx, alone)
	if busy(err) {
		return Refreshed{State: RefreshInUse}, nil
	}
	if err != nil {
		return Refreshed{}, err
	}
	if r = compareWrites(theirs, ours); r.State != RefreshDone {
		return r, nil
	}
	p, err := NewProvider(alone)
	if err != nil {
		return Refreshed{}, err
	}
	version, known, err := p.GetVersions(ctx)
	if err != nil {
		return Refreshed{}, err
	}
	name := prerestoreName(version, time.Now())
	if version < known { // it's an upgrade too, so the backup is kept as one from before an upgrade
		name = o.migrationName(path, version, time.Now())
	}
	if r.Backup, err = o.save(ctx, alone, path, name); err != nil {
		return Refreshed{}, fmt.Errorf("back it up first: %w", err)
	}
	if err := replaceContent(ctx, alone, fresh); err != nil {
		return Refreshed{}, fmt.Errorf("%w (a backup from before is at %s)", err, r.Backup)
	}
	o.pruneAuto(path, name, time.Now())
	return r, nil
}

// replaceContent replaces everything in the open database with what's in the one at from, in one transaction.
func replaceContent(ctx context.Context, to *sql.DB, from string) error {
	conn, err := to.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close() //nolint:errcheck // returns the connection to the pool
	return conn.Raw(func(c any) error {
		dst, ok := c.(interface {
			NewRestore(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("the SQLite driver has no restore")
		}
		dsn, _, _ := strings.Cut(DSN(from), "?") // the escaped path, without the pragmas
		b, err := dst.NewRestore(dsn)
		if err != nil {
			return err
		}
		_, err = b.Step(-1) // every page, in one transaction
		return errors.Join(err, b.Finish())
	})
}

// exclusiveDSN opens the database at path for this connection alone, until it's closed. Reading fails as busy while any
// other connection is open, even an idle one: each holds a shared lock. The wait is for commands that are about to end.
func exclusiveDSN(path string) string {
	file, _, _ := strings.Cut(DSN(path), "?")
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(1000)")
	q.Add("_pragma", "locking_mode(EXCLUSIVE)")
	return file + "?" + q.Encode()
}

// busy reports whether err is SQLite's for a database that another connection has locked.
func busy(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_BUSY
}

// writes names everything that was written to a database: the IDs of its changes and runs, and those of its requests,
// the comments on them and its machines, each with its last update.
type writes struct {
	logged  map[string]bool
	stamped map[string]string
	invites map[string]bool // open: unused and unexpired
}

func writesAt(ctx context.Context, path string) (w writes, err error) {
	d, err := sql.Open("sqlite", DSN(path))
	if err != nil {
		return writes{}, err
	}
	defer func() { err = errors.Join(err, d.Close()) }()
	return readWrites(ctx, d)
}

func readWrites(ctx context.Context, d *sql.DB) (writes, error) {
	q := db.New(d)
	changes, err := q.ListChangeIDs(ctx)
	if err != nil {
		return writes{}, err
	}
	runs, err := q.ListRunIDs(ctx)
	if err != nil {
		return writes{}, err
	}
	stamps, err := q.ListStamps(ctx)
	if err != nil {
		return writes{}, err
	}
	invites, err := q.ListOpenInvites(ctx)
	if err != nil {
		return writes{}, err
	}
	w := writes{
		logged: make(map[string]bool, len(changes)+len(runs)), stamped: make(map[string]string, len(stamps)),
		invites: make(map[string]bool, len(invites)),
	}
	for _, id := range invites {
		w.invites[id] = true
	}
	for _, id := range append(changes, runs...) {
		w.logged[id] = true
	}
	for _, s := range stamps {
		w.stamped[s.ID] = s.UpdatedAt
	}
	return w, nil
}

// compareWrites says what a refresh of a copy with the writes ours, from an original with theirs, has to do.
func compareWrites(theirs, ours writes) Refreshed {
	r := Refreshed{State: RefreshDone, Behind: theirs.notIn(ours), Own: ours.notIn(theirs) + ours.openInvites(theirs)}
	switch {
	case r.Behind == 0:
		r.State = RefreshCurrent
	case r.Own > 0:
		r.State = RefreshOwn
	}
	return r
}

// openInvites counts the open invites of a copy, w, that its original, o, doesn't have. A copy has none of the original's
// (CopyFile), so they never put it behind, but one made in the copy is for a machine that hasn't joined yet, and a
// refresh would take it away.
func (w writes) openInvites(o writes) int {
	n := 0
	for id := range w.invites {
		if !o.invites[id] {
			n++
		}
	}
	return n
}

// notIn counts the writes of w that o doesn't have.
func (w writes) notIn(o writes) int {
	n := 0
	for id := range w.logged {
		if !o.logged[id] {
			n++
		}
	}
	for id, at := range w.stamped {
		if at > o.stamped[id] { // RFC 3339 in UTC, all equally long
			n++
		}
	}
	return n
}
