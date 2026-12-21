package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gad/internal/plan"
	"gad/internal/store/db"

	"github.com/pressly/goose/v3"
	"modernc.org/sqlite"
)

// upgrade applies the pending migrations to the database at path. One that already has a schema is
// first backed up, and upgrade returns the backup's path; if that fails, nothing is migrated. mayUpgrade and o are as for OpenIf.
func upgrade(ctx context.Context, db *sql.DB, p *goose.Provider, path string, mayUpgrade func(from, to int64) error, o BackupOptions) (backup string, err error) {
	if pending, err := p.HasPending(ctx); err != nil {
		return "", err
	} else if !pending {
		return "", checkVersion(ctx, p, path) // again: a newer gad may have upgraded it since open's check
	}
	// Several gads can open the database at once, just after an update. The lock lets one upgrade it
	// while the rest wait, then find nothing pending.
	release, err := lockDir(path)
	if err != nil {
		return "", err
	}
	defer release()
	// Someone may have upgraded it during the wait, with a newer gad even.
	if err := checkVersion(ctx, p, path); err != nil {
		return "", err
	}
	if pending, err := p.HasPending(ctx); err != nil || !pending {
		return "", err
	}
	version, latest, err := p.GetVersions(ctx)
	if err != nil {
		return "", err
	}
	if mayUpgrade != nil {
		if err := mayUpgrade(version, latest); err != nil {
			return "", err
		}
	}
	if version > 0 {
		if backup, err = o.save(ctx, db, path, o.migrationName(path, version, time.Now())); err != nil {
			return "", fmt.Errorf("back it up first: %w", err)
		}
	}
	if _, err := p.Up(ctx); err != nil {
		if backup != "" {
			err = fmt.Errorf("%w (a backup from before is at %s)", err, backup)
		}
		return backup, err
	}
	if backup != "" {
		o.pruneAuto(path, backupName(path, backup), time.Now())
	}
	return backup, nil
}

// copyDB copies the open database db to a new file at to, with SQLite's online backup, which is
// consistent while others read and write. A copy that fails leaves no file at to.
func copyDB(ctx context.Context, db *sql.DB, to string) (err error) {
	part := to + ".part"
	defer func() {
		if err != nil {
			os.Remove(part) //nolint:errcheck // already returning the real error
		}
	}()
	// Made first, so that it's readable by the user alone whatever the umask.
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // beside the database the user named
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close() //nolint:errcheck // returns the connection to the pool
	err = conn.Raw(func(c any) error {
		src, ok := c.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("the SQLite driver has no backup")
		}
		dsn, _, _ := strings.Cut(DSN(part), "?") // the escaped path, without the pragmas
		b, err := src.NewBackup(dsn)
		if err != nil {
			return err
		}
		_, err = b.Step(-1) // every page
		return errors.Join(err, b.Finish())
	})
	if err != nil {
		return err
	}
	return os.Rename(part, to)
}

// CopyFile copies the shared database at from to a new file at to, for a checkout of its own, with SQLite's online
// backup, so it's consistent while others use from, which is only read. The copy is at this gad's version. A
// missing from is an error, not a new database, and an existing to is os.ErrExist, even one made during the
// copy: the copy is linked in place, which never replaces a file. Of several gads that copy to the same file at once,
// one makes it while the rest wait, then get os.ErrExist.
//
// The copy is apart from the original (setApart): it lets no other machine in, and what waited for the original's agents
// isn't taken by its own.
func CopyFile(ctx context.Context, from, to string) (err error) {
	if _, err := os.Stat(from); err != nil {
		return err
	}
	release, err := lockDir(to)
	if err != nil {
		return err
	}
	defer release()
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("%s: %w", to, os.ErrExist)
	}
	db, err := sql.Open("sqlite", DSN(from))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	staged := to + ".copying"
	// Left by a copy that was cut off, or by a database that was deleted without its -wal and -shm: SQLite would read
	// those with the new file.
	for _, f := range []string{staged, staged + ".part", staged + "-wal", staged + "-shm", to + "-wal", to + "-shm"} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := copyDB(ctx, db, staged); err != nil {
		return err
	}
	defer os.Remove(staged) //nolint:errcheck // linked to to, or failed: either way not needed
	if err := setApart(ctx, staged); err != nil {
		return fmt.Errorf("set the copy apart from %s: %w", from, err)
	}
	return os.Link(staged, to)
}

// CreateEmpty makes an empty database at path, for a checkout whose shared database there's nothing to copy from, under
// the lock CopyFile takes. So a copy made at the same moment either finishes first, or finds the file and leaves it: it
// never takes away the -wal and -shm of a database another gad has open. Sidecars left by a deleted database go first,
// as in CopyFile. An existing path is left as it is.
func CreateEmpty(path string) error {
	release, err := lockDir(path)
	if err != nil {
		return err
	}
	defer release()
	if _, err := os.Lstat(path); err == nil {
		return nil
	}
	for _, f := range []string{path + "-wal", path + "-shm"} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the checkout's own database
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// setApart makes the copy at path a database of its own. It upgrades the copy first, with no backup, since the original is
// one. Then it takes out what lets other machines in, their tokens and the invites that nobody used: they're for the
// server they were made on, and revoking a token there, or using an invite, wouldn't reach the copy. It
// takes out what runs or listens there, which doesn't here. And it marks what's with the original's agents (copied_work),
// which would be done twice if the copy's took it too.
func setApart(ctx context.Context, path string) (err error) {
	d, err := sql.Open("sqlite", DSN(path))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.Close()) }()
	p, err := NewProvider(d)
	if err != nil {
		return err
	}
	if err := checkVersion(ctx, p, path); err != nil {
		return err
	}
	if _, err := p.Up(ctx); err != nil {
		return err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // after a commit there's nothing to roll back
	q := db.New(tx)
	if err := errors.Join(q.ForgetTokens(ctx), q.ForgetInvites(ctx), q.ForgetListeners(ctx), q.ForgetLiveStages(ctx), q.ForgetLiveJobs(ctx)); err != nil {
		return err
	}
	work, err := q.ListWorkToLeave(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(timeFormat)
	for _, w := range work {
		if err := q.InsertCopiedWork(ctx, db.InsertCopiedWorkParams{ID: plan.NewID(), Entity: w.Entity, RowID: w.ID, RowUpdatedAt: w.UpdatedAt, CreatedAt: now}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Known is the newest schema version this gad knows: the one a database it creates is at.
func Known() (int64, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return 0, err
	}
	defer db.Close() //nolint:errcheck // in memory, and only read
	p, err := NewProvider(db)
	if err != nil {
		return 0, err
	}
	var known int64
	for _, s := range p.ListSources() {
		known = max(known, s.Version)
	}
	return known, nil
}

// Version is the schema version of the database at path, and the newest that this gad knows. It's 0 for a file with no
// schema. A missing file is an error, and one with a schema isn't changed.
func Version(ctx context.Context, path string) (have, known int64, err error) {
	if _, err := os.Stat(path); err != nil {
		return 0, 0, err
	}
	db, err := sql.Open("sqlite", DSN(path))
	if err != nil {
		return 0, 0, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	p, err := NewProvider(db)
	if err != nil {
		return 0, 0, err
	}
	have, known, err = p.GetVersions(ctx)
	return have, known, err
}
