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
	"syscall"
	"time"

	"github.com/pressly/goose/v3"
	"modernc.org/sqlite"
)

// keepBackups is how many backups of a database stay beside it.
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
	// while the rest wait, then find nothing pending. It's on the directory, so it leaves no file.
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer dir.Close()                                                     //nolint:errcheck // opened only for the lock, which this releases
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil { //nolint:gosec // a file descriptor fits an int
		return "", fmt.Errorf("lock %s: %w", dir.Name(), err)
	}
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
		backup = fmt.Sprintf("%s.bak-v%d-%s", path, version, time.Now().UTC().Format("20060102T150405.000000Z"))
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

// pruneBackups deletes all but the newest keepBackups backups of the database at path. A failure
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
