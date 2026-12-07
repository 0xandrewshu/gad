package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
	"modernc.org/sqlite"
)

// keepBackups is how many backups made before an upgrade or a restore stay beside a database.
const keepBackups = 5

// backupRe matches what follows a database's filename in its backups' names, capturing the time,
// which sorts as text.
var backupRe = regexp.MustCompile(`^\.bak-v[0-9]+-([0-9]{8}T[0-9]{6}\.[0-9]{6}Z)$`)

// upgrade applies the pending migrations to the database at path. One that already has a schema is
// first copied beside itself, and upgrade returns the copy's path; if that fails, nothing is
// migrated. mayUpgrade is as for OpenIf.
func upgrade(ctx context.Context, db *sql.DB, p *goose.Provider, path string, mayUpgrade func(from, to int64) error) (backup string, err error) {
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
		backup = fmt.Sprintf("%s.bak-v%d-%s", path, version, time.Now().UTC().Format(backupTime))
		if err := copyDB(ctx, db, backup); err != nil {
			return "", fmt.Errorf("back it up first: %w", err)
		}
	}
	if _, err := p.Up(ctx); err != nil {
		if backup != "" {
			err = fmt.Errorf("%w (a backup from before is at %s)", err, backup)
		}
		return backup, err
	}
	pruneBackups(path)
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

// pruneBackups deletes all but the newest keepBackups of those backups of the database at path. A failure
// only leaves an extra file, so it isn't reported.
func pruneBackups(path string) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return
	}
	type backup struct{ name, at string }
	var all []backup
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), filepath.Base(path))
		if m := backupRe.FindStringSubmatch(rest); ok && m != nil {
			all = append(all, backup{e.Name(), m[1]})
		}
	}
	slices.SortFunc(all, func(a, b backup) int { return strings.Compare(b.at, a.at) })
	for _, b := range all[min(keepBackups, len(all)):] {
		os.Remove(filepath.Join(filepath.Dir(path), b.name)) //nolint:errcheck // see above
	}
}

// CopyFile copies the database at from to a new file at to, with SQLite's online backup, so it's
// consistent while others use from. It doesn't migrate either one: the copy is at from's version. A
// missing from is an error, not a new database, and so is an existing to, even one made during the
// copy: the copy is linked in place, which never replaces a file.
func CopyFile(ctx context.Context, from, to string) (err error) {
	if _, err := os.Stat(from); err != nil {
		return err
	}
	if _, err := os.Stat(to); err == nil {
		return fmt.Errorf("%s: %w", to, os.ErrExist)
	}
	db, err := sql.Open("sqlite", DSN(from))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	staged := to + ".copying"
	for _, f := range []string{staged, staged + ".part"} { // left by a copy that was cut off
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := copyDB(ctx, db, staged); err != nil {
		return err
	}
	defer os.Remove(staged) //nolint:errcheck // linked to to, or failed: either way not needed
	return os.Link(staged, to)
}
