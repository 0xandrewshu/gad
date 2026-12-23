package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

// withMigration is gad's migrations plus a version 900 that runs sql.
func withMigration(t *testing.T, sql string) fs.FS {
	t.Helper()
	m := fstest.MapFS{"00900_test.sql": {Data: []byte("-- +goose Up\n" + sql + "\n")}}
	names, err := fs.Glob(Migrations(), "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		b, err := fs.ReadFile(Migrations(), n)
		if err != nil {
			t.Fatal(err)
		}
		m[n] = &fstest.MapFile{Data: b}
	}
	return m
}

// oldDB is a closed database at gad's current version, holding one plan. Its name has characters
// that a SQLite URI would read as something else.
func oldDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a#b?c%20.db")
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Backup() != "" {
		t.Errorf("a new database was backed up to %s", s.Backup())
	}
	if _, err := s.DB().Exec(`INSERT INTO plans (id, slug, title, updated_at) VALUES ('p', 'demo', 'Demo', 'now')`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func backups(t *testing.T, path string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if strings.Contains(e.Name(), ".bak-") {
			names = append(names, e.Name())
		}
	}
	return names
}

func TestUpgradeBacksUp(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t)
	newer := withMigration(t, "ALTER TABLE plans ADD COLUMN extra TEXT;")
	s, err := open(ctx, path, newer, nil, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	backup := s.Backup()
	s.Close() //nolint:errcheck // test cleanup after reads
	if got := backups(t, path); len(got) != 1 || filepath.Join(filepath.Dir(path), got[0]) != backup {
		t.Fatalf("backups %v, Backup() %q", got, backup)
	}
	if fi, err := os.Stat(backup); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the backup's mode: %v, %v", fi.Mode(), err)
	}

	// This gad refuses the upgraded database, and opens the backup with its plan.
	if s, err := Open(ctx, path); err == nil {
		s.Close() //nolint:errcheck // the test has already failed
		t.Error("the database wasn't upgraded")
	}
	b, err := Open(ctx, backup)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close() //nolint:errcheck // test cleanup after reads
	var title string
	if err := b.DB().QueryRow(`SELECT title FROM plans`).Scan(&title); err != nil || title != "Demo" {
		t.Errorf("the backup's plan: %q, %v", title, err)
	}

	// Nothing pending: no second backup.
	s, err = open(ctx, path, newer, nil, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test cleanup after reads
	if s.Backup() != "" {
		t.Errorf("backed up again, to %s", s.Backup())
	}
}

// The backup's name has the day and the version it was at. A second one that day, as when a migration failed and the
// next command tries again, doesn't replace the first, and what a gad that was stopped halfway left is no obstacle.
func TestUpgradeBackupName(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t)
	s, err := sql.Open("sqlite", DSN(path))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test cleanup after reads
	p, err := NewProvider(s)
	if err != nil {
		t.Fatal(err)
	}
	version, err := p.GetDBVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Now().Format("20060102")
	first := fmt.Sprintf("migration-%s-v%d", day, version)
	if err := os.WriteFile(path+".bak-"+first+".part", []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := open(ctx, path, withMigration(t, "ALTER TABLE nothing ADD COLUMN extra TEXT;"), nil, BackupOptions{}); err == nil {
			t.Fatal("the migration didn't fail")
		}
	}
	up, err := open(ctx, path, withMigration(t, "ALTER TABLE plans ADD COLUMN extra TEXT;"), nil, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close() //nolint:errcheck // test cleanup after reads
	if want := path + ".bak-" + first + "-3"; up.Backup() != want {
		t.Errorf("the backup is %s, want %s", up.Backup(), want)
	}
	if got, want := names(t, path, "migration"), []string{first, first + "-2", first + "-3"}; !slices.Equal(got, want) {
		t.Errorf("backups %v, want %v", got, want)
	}
	for _, name := range names(t, path, "migration") {
		if n := plansIn(t, path+".bak-"+name); n != 1 {
			t.Errorf("%s has %d plans, want 1", name, n)
		}
	}
}

// Many gads opening an old database at once upgrade it once, and all of them open it.
func TestUpgradeAtOnce(t *testing.T) {
	path := oldDB(t)
	newer := withMigration(t, "ALTER TABLE plans ADD COLUMN extra TEXT;")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			s, err := open(context.Background(), path, newer, nil, BackupOptions{})
			if err != nil {
				t.Error(err)
				return
			}
			s.Close() //nolint:errcheck // test cleanup after reads
		})
	}
	wg.Wait()
	if got := backups(t, path); len(got) != 1 {
		t.Errorf("backups %v", got)
	}
}

// A migration that fails says where the backup is; without a backup, nothing is migrated.
func TestUpgradeFails(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t)
	if _, err := open(ctx, path, withMigration(t, "ALTER TABLE nothing ADD COLUMN extra TEXT;"), nil, BackupOptions{}); err == nil ||
		!strings.Contains(err.Error(), "(a backup from before is at "+path+".bak-migration-") {
		t.Errorf("a failed migration: %v", err)
	}

	path = oldDB(t)
	dir := filepath.Dir(path)
	s, err := Open(ctx, path) // keeps the -wal and -shm files, which a read-only directory can't make
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()                              //nolint:errcheck // test cleanup after reads
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // a directory needs x
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700) //nolint:errcheck,gosec // so the test's directory can be removed
	if _, err := open(ctx, path, withMigration(t, "ALTER TABLE plans ADD COLUMN extra TEXT;"), nil, BackupOptions{}); err == nil ||
		!strings.Contains(err.Error(), "back it up first") {
		t.Errorf("no backup possible: %v", err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT count(*) FROM pragma_table_info('plans') WHERE name = 'extra'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("migrated without a backup: %d, %v", n, err)
	}
}

func TestPruneBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gad.db")
	at := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	names := []string{"gad.db", "gad.db.bak-mine", "other.db.bak-v1-20200101T000000.000000Z"}
	for i := range 7 { // the version goes up as the time does, past one digit
		names = append(names, "gad.db.bak-v"+[]string{"7", "8", "9", "10", "11", "12", "13"}[i]+"-"+at.Add(time.Duration(i)*time.Hour).Format("20060102T150405.000000Z"))
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	BackupOptions{MaxAuto: 1}.pruneAuto(path, "migration-20261203-v13", time.Now())
	for i, n := range names {
		_, err := os.Stat(filepath.Join(dir, n))
		if gone := os.IsNotExist(err); gone != (i == 3 || i == 4) { // the two oldest backups
			t.Errorf("%s: gone %v", n, gone)
		}
	}
}

// A newer gad can upgrade the database after open's own check, when this gad has nothing to apply.
func TestUpgradeFindsNewer(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t)
	s, err := open(ctx, path, withMigration(t, "ALTER TABLE plans ADD COLUMN extra TEXT;"), nil, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test cleanup after reads
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upgrade(ctx, s.DB(), p, path, nil, BackupOptions{}); err == nil || !strings.Contains(err.Error(), "is at version 900") {
		t.Errorf("upgrade: %v", err)
	}
}

// OpenIf asks before it creates or upgrades a database, and leaves it alone on a no. It doesn't ask
// about one that's up to date.
func TestOpenIf(t *testing.T) {
	ctx := context.Background()
	no := errors.New("no")
	asked := ""
	ask := func(from, to int64) error { asked += fmt.Sprintf("%d to %d;", from, to); return no }
	path := oldDB(t)
	s, err := OpenIf(ctx, path, ask, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s.Close() //nolint:errcheck // test cleanup after reads
	if asked != "" {
		t.Errorf("asked %q with nothing to upgrade", asked)
	}
	known, err := Known()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenIf(ctx, filepath.Join(t.TempDir(), "new.db"), ask, BackupOptions{}); !errors.Is(err, no) || asked != fmt.Sprintf("0 to %d;", known) {
		t.Errorf("a refused create: %v, asked %q", err, asked)
	}
	asked = ""
	if _, err := open(ctx, path, withMigration(t, "ALTER TABLE plans ADD COLUMN extra TEXT;"), ask, BackupOptions{}); !errors.Is(err, no) || asked != fmt.Sprintf("%d to 900;", known) {
		t.Errorf("a refused upgrade: %v, asked %q", err, asked)
	}
	if got := backups(t, path); len(got) != 0 {
		t.Errorf("a refused upgrade made backups %v", got)
	}
	if s, err = Open(ctx, path); err != nil {
		t.Fatalf("after a refused upgrade: %v", err)
	}
	s.Close() //nolint:errcheck // test cleanup after reads
}
