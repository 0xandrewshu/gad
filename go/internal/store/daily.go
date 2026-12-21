package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"gad/internal/store/db"
)

// Besides the copy before an upgrade (backup.go), the first write of each day copies the database as it was
// before that write. Unless BackupOptions.Folder is on another disk, they help against mistakes and not against a
// broken disk.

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
	name := dayName(now)
	if s.backups.has(s.path, name) {
		return
	}
	if err := s.makeDaily(ctx, name, now); err != nil && s.warn != nil {
		s.warn(fmt.Sprintf("today's backup of the database failed, and this command goes on without it: %v", err))
	}
}

func (s *Store) makeDaily(ctx context.Context, name string, now time.Time) error {
	if saved, err := db.New(s.db).AnyChange(ctx); err != nil || !saved {
		return err // nothing was ever saved in it
	}
	release, err := lockDir(s.path)
	if err != nil {
		return err
	}
	defer release()
	if s.backups.has(s.path, name) {
		return nil // another gad made it during the wait
	}
	o := s.backups
	o.Warn = s.warn
	if _, err := o.save(ctx, s.db, s.path, name); err != nil {
		return err
	}
	o.pruneAuto(s.path, name, now)
	return nil
}

// checkedBackup copies a backup of the database at path to a temporary file, checks it and upgrades it to
// this gad's version. The backup itself isn't opened, since SQLite can't work on every disk it may be on (save).
// remove deletes the copy.
func checkedBackup(ctx context.Context, path, name string, o BackupOptions) (copied string, plans int, remove func(), err error) {
	from, err := o.find(path, name)
	if err != nil {
		return "", 0, nil, err
	}
	if o.Restoring != "" && from != o.Restoring {
		return "", 0, nil, fmt.Errorf("backup %s was at %s when it was checked, and now there's another at %s: nothing is restored, so try again", name, o.Restoring, from)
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
	copied = filepath.Join(dir, "gad.db")
	// A gad or sqlite3 that had the backup open, and was stopped, leaves its last writes in the -wal file.
	for _, ext := range []string{"", "-wal"} {
		if err := copyFile(from+ext, copied+ext); err != nil && (ext == "" || !errors.Is(err, os.ErrNotExist)) {
			return "", 0, nil, fmt.Errorf("read backup %s: %w", name, err)
		}
	}
	if err := quickCheck(ctx, copied, name); err != nil {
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

// quickCheck checks the copy at path of the backup called name.
func quickCheck(ctx context.Context, path, name string) (err error) {
	src, err := sql.Open("sqlite", DSN(path))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, src.Close()) }()
	if check, err := db.New(src).QuickCheck(ctx); err != nil {
		return fmt.Errorf("backup %s can't be read: %w", name, err)
	} else if check != "ok" {
		return fmt.Errorf("backup %s is damaged, so restore another one", name)
	}
	return nil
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

// CheckBackup reports whether the named backup of the database at path can be restored, its file, and how many plans
// it has. It's what Restore does before it changes anything.
func CheckBackup(ctx context.Context, path, name string, o BackupOptions) (file string, plans int, err error) {
	if file, err = o.find(path, name); err != nil {
		return "", 0, err
	}
	o.Restoring = file
	_, plans, remove, err := checkedBackup(ctx, path, name, o)
	if err == nil {
		remove()
	}
	return file, plans, err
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
	from, plans, remove, err := checkedBackup(ctx, s.path, name, s.backups)
	if err != nil {
		return "", 0, err
	}
	defer remove()
	o := s.backups
	o.Warn = s.warn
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
		saved = prerestoreName(version, time.Now())
		if _, err := o.save(ctx, s.db, s.path, saved); err != nil {
			return "", 0, fmt.Errorf("back up the database as it is now: %w", err)
		}
	}
	if err := replaceContent(ctx, s.db, from); err != nil {
		return saved, 0, fmt.Errorf("restore %s: %w", name, err)
	}
	if saved != "" {
		o.pruneAuto(s.path, saved, time.Now())
	}
	return saved, plans, nil
}
