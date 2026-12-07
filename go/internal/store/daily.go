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
	"strconv"
	"strings"
	"syscall"
	"time"

	"gad/internal/store/db"

	"modernc.org/sqlite"
)

// Besides the copy before an upgrade (backup.go), the first write of each day copies the database as it was
// before that write. They're on the same disk, so they help against mistakes and not against a broken disk.

// keepDaily is how many daily backups of a database stay beside it.
const keepDaily = 14

const backupTime = "20060102T150405.000000Z"

// backupNameRe matches a backup's name: "day-20261204", or "v6-20261204T195931.009464Z" for one made before
// an upgrade or a restore.
var backupNameRe = regexp.MustCompile(`^(?:day-([0-9]{8})|v([0-9]+)-([0-9]{8}T[0-9]{6}\.[0-9]{6}Z))$`)

// BackupFile is a backup of a database, beside it.
type BackupFile struct {
	Name      string `json:"name"` // what names it in `gad db backup-restore`: its filename after "<database>.bak-"
	Kind      string `json:"kind"` // daily, or version: made before an upgrade or a restore
	Path      string `json:"path"`
	Size      int64  `json:"size"`       // in bytes
	CreatedAt string `json:"created_at"` // when it was finished (RFC 3339, UTC)
}

// Backups lists the backups of the database at path, newest first. The database itself may be gone.
func Backups(path string) ([]BackupFile, error) {
	out := []BackupFile{}
	entries, err := os.ReadDir(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		name, ok := strings.CutPrefix(e.Name(), filepath.Base(path)+".bak-")
		m := backupNameRe.FindStringSubmatch(name)
		if !ok || m == nil || !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue // just pruned
		}
		if err != nil {
			return nil, err
		}
		b := BackupFile{Name: name, Kind: "daily", Path: filepath.Join(filepath.Dir(path), e.Name()), Size: fi.Size()}
		at := fi.ModTime()
		if m[3] != "" {
			b.Kind = "version"
			if t, err := time.Parse(backupTime, m[3]); err == nil {
				at = t
			}
		}
		b.CreatedAt = at.UTC().Format(timeFormat)
		out = append(out, b)
	}
	slices.SortStableFunc(out, func(a, b BackupFile) int { return strings.Compare(b.CreatedAt, a.CreatedAt) })
	return out, nil
}

// lockDir takes the lock that gads making, pruning or restoring backups in a database's directory wait for.
// It's on the directory, so it leaves no file. release gives it back.
func lockDir(path string) (release func(), err error) {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil { //nolint:gosec // a file descriptor fits an int
		dir.Close() //nolint:errcheck // already returning the real error
		return nil, fmt.Errorf("lock %s: %w", dir.Name(), err)
	}
	return func() { dir.Close() }, nil //nolint:errcheck // opened only for the lock, which this releases
}

// dailyBackup copies the database before the first write of the day (the user's day, in local time). One that
// fails is only warned about, and the next write tries again.
func (s *Store) dailyBackup(ctx context.Context) {
	if s.path == "" {
		return
	}
	now := time.Now()
	if s.clock != nil {
		now = s.clock()
	}
	to := s.path + ".bak-day-" + now.Local().Format("20060102")
	if _, err := os.Stat(to); err == nil {
		return
	}
	if err := s.makeDaily(ctx, to); err != nil && s.warn != nil {
		s.warn(fmt.Sprintf("today's backup of the database failed, and this command goes on without it: %v", err))
	}
}

func (s *Store) makeDaily(ctx context.Context, to string) error {
	if saved, err := db.New(s.db).AnyChange(ctx); err != nil || !saved {
		return err // nothing was ever saved in it
	}
	release, err := lockDir(s.path)
	if err != nil {
		return err
	}
	defer release()
	if _, err := os.Stat(to); err == nil {
		return nil // another gad made it during the wait
	}
	// What a gad that was stopped halfway left. Nobody else is writing it, with the lock held.
	if err := os.Remove(to + ".part"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := copyDB(ctx, s.db, to); err != nil {
		return err
	}
	all, err := Backups(s.path)
	if err != nil {
		return err
	}
	all = slices.DeleteFunc(all, func(b BackupFile) bool { return b.Kind != "daily" })
	slices.SortFunc(all, func(a, b BackupFile) int { return strings.Compare(b.Name, a.Name) })
	for _, b := range all[min(keepDaily, len(all)):] {
		os.Remove(b.Path) //nolint:errcheck // it only leaves an extra file
	}
	return nil
}

// checkedBackup copies a backup of the database at path to a temporary file, checks it and upgrades it to
// this gad's version. The backup itself isn't changed. remove deletes the copy.
func checkedBackup(ctx context.Context, path, name string) (copied string, plans int, remove func(), err error) {
	if !backupNameRe.MatchString(name) {
		return "", 0, nil, notFound{"backup", name}
	}
	from := path + ".bak-" + name
	if _, err := os.Stat(from); errors.Is(err, os.ErrNotExist) {
		return "", 0, nil, notFound{"backup", name}
	} else if err != nil {
		return "", 0, nil, err
	}
	dir, err := os.MkdirTemp("", "gad-restore-") // readable by the user alone
	if err != nil {
		return "", 0, nil, err
	}
	cleanup := func() { os.RemoveAll(dir) } //nolint:errcheck // a copy in the temporary directory
	defer func() {
		if err != nil {
			cleanup()
		}
	}()
	src, err := sql.Open("sqlite", DSN(from))
	if err != nil {
		return "", 0, nil, err
	}
	defer src.Close() //nolint:errcheck // only read from
	if check, err := db.New(src).QuickCheck(ctx); err != nil {
		return "", 0, nil, fmt.Errorf("backup %s can't be read: %w", name, err)
	} else if check != "ok" {
		return "", 0, nil, fmt.Errorf("backup %s is damaged, so restore another one", name)
	}
	copied = filepath.Join(dir, "gad.db")
	if err := copyDB(ctx, src, copied); err != nil {
		return "", 0, nil, err
	}
	st, err := Open(ctx, copied)
	if err != nil {
		return "", 0, nil, fmt.Errorf("backup %s: %w", name, err)
	}
	plans, err = st.planCount(ctx)
	if err = errors.Join(err, st.Close()); err != nil {
		return "", 0, nil, err
	}
	return copied, plans, cleanup, nil
}

func (s *Store) planCount(ctx context.Context) (int, error) {
	n := 0
	err := s.View(ctx, func(tx *Tx) error {
		ids, err := tx.PlanIDs(ctx)
		n = len(ids)
		return err
	})
	return n, err
}

// CheckBackup reports whether the named backup of the database at path can be restored, and how many plans
// it has. It's what Restore does before it changes anything.
func CheckBackup(ctx context.Context, path, name string) (plans int, err error) {
	_, plans, remove, err := checkedBackup(ctx, path, name)
	if err == nil {
		remove()
	}
	return plans, err
}

// Restore puts the named backup back in place of everything in the database, history included, after copying
// the database as it is now to a backup of its own, whose name it returns ("" for a database nothing was ever
// saved in). It's one write, so other gads that have the database open go on with the restored plans.
func (s *Store) Restore(ctx context.Context, name string) (saved string, plans int, err error) {
	release, err := lockDir(s.path)
	if err != nil {
		return "", 0, err
	}
	defer release()
	from, plans, remove, err := checkedBackup(ctx, s.path, name)
	if err != nil {
		return "", 0, err
	}
	defer remove()
	used, err := db.New(s.db).AnyChange(ctx)
	if err != nil {
		return "", 0, err
	}
	if used {
		p, err := NewProvider(s.db)
		if err != nil {
			return "", 0, err
		}
		version, err := p.GetDBVersion(ctx)
		if err != nil {
			return "", 0, err
		}
		saved = "v" + strconv.FormatInt(version, 10) + "-" + time.Now().UTC().Format(backupTime)
		if err := copyDB(ctx, s.db, s.path+".bak-"+saved); err != nil {
			return "", 0, fmt.Errorf("back up the database as it is now: %w", err)
		}
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return saved, 0, err
	}
	defer conn.Close() //nolint:errcheck // returns the connection to the pool
	err = conn.Raw(func(c any) error {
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
	if err != nil {
		return saved, 0, fmt.Errorf("restore %s: %w", name, err)
	}
	pruneBackups(s.path)
	return saved, plans, nil
}
