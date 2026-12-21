package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseBackupName(t *testing.T) {
	const at = "20261204T195931.009464Z"
	for name, want := range map[string]string{
		"day-20261204":                  "daily",
		"v6-" + at:                      "version",
		"prerestore-" + at + "-v6":      "prerestore",
		"prerestore-" + at:              "",
		"prerestore-" + at + "-6":       "",
		"prerestore-" + at + "-v6-wal":  "",
		"migration-20261204-v6":         "migration",
		"migration-20261204-v6-2":       "migration",
		"migration-20261204":            "",
		"migration-20261204-6":          "",
		"migration-20261399-v6":         "",
		"migration-20261204-v6-wal":     "",
		"migration-20261204-v6-2-shm":   "",
		"migration-20261204-v6.part":    "",
		"manual-" + at:                  "manual",
		"manual-" + at + "-before-x_1":  "manual",
		"manual-" + at + "-wal":         "", // SQLite's files beside an open backup
		"manual-" + at + "-before-shm":  "",
		"v6-" + at + "-x":               "",
		"day-20261399":                  "",
		"manual-" + at + "-":            "",
		"manual-" + at + "-a.part":      "",
		"manual-" + at + "-a/../../x":   "",
		"before-invite-column-20261217": "",
		"":                              "",
	} {
		if kind, _, ok := parseBackupName(name); kind != want || ok != (want != "") {
			t.Errorf("%q: %q, %v; want %q", name, kind, ok, want)
		}
	}
}

// ticking is a clock that goes forward a second at each look. The machine's own can be set back during a test, and
// the order of manual backups is by the time in their names.
func ticking() func() time.Time {
	at := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	return func() time.Time {
		at = at.Add(time.Second)
		return at
	}
}

// A manual backup has what's in the database, and only other manual backups make way for it.
func TestManualBackup(t *testing.T) {
	ctx := context.Background()
	s, path, day := dailyStore(t)
	addPlan(t, s, "one")
	*day = day.AddDate(0, 0, 1)
	addPlan(t, s, "two")
	o := BackupOptions{MaxManual: 3, MaxAuto: 1, clock: ticking()}

	if r, err := ManualBackup(ctx, path, "try", o, true); err != nil || r.Count != 1 || len(names(t, path, "manual")) != 0 {
		t.Errorf("a dry run: %+v, %v", r, err)
	}
	var made []string
	for i := range 3 {
		r, err := ManualBackup(ctx, path, fmt.Sprintf("n%d", i), o, false)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, r.Backup.Name)
		if r.Count != i+1 || r.Limit != 3 || len(r.Deleted) != 0 || (r.Oldest != "") != (i == 2) {
			t.Errorf("backup %d: %+v", i, r)
		}
		if fi, err := os.Stat(r.Backup.Path); err != nil || fi.Mode().Perm() != 0o600 || fi.Size() != r.Backup.Size {
			t.Errorf("its file: %v, %v", fi, err)
		}
	}
	if n := plansIn(t, path+".bak-"+made[0]); n != 2 {
		t.Errorf("the backup has %d plans, want 2", n)
	}
	if r, err := ManualBackup(ctx, path, "", o, true); err != nil || !slices.Equal(r.Deleted, made[:1]) || r.Oldest != made[1] {
		t.Errorf("a dry run at the limit: %+v, %v", r, err)
	}
	r, err := ManualBackup(ctx, path, "", o, false)
	if err != nil || !slices.Equal(r.Deleted, made[:1]) || r.Count != 3 || r.Oldest != made[1] {
		t.Errorf("past the limit: %+v, %v", r, err)
	}
	if got := names(t, path, "manual"); !slices.Equal(got, append(made[1:], r.Backup.Name)) {
		t.Errorf("manual backups: %v", got)
	}
	if got := names(t, path, "daily"); len(got) != 1 {
		t.Errorf("daily backups: %v", got)
	}

	// Nor do automatic ones count manual ones.
	for range 3 {
		*day = day.AddDate(0, 0, 1)
		addPlan(t, s, "p"+day.Format("0102"))
	}
	if got := names(t, path, "manual"); len(got) != 3 {
		t.Errorf("after daily backups: %v", got)
	}
	// And it can be restored.
	if _, n, err := s.Restore(ctx, made[1]); err != nil || n != 2 {
		t.Errorf("restore: %d plans, %v", n, err)
	}
}

func TestManualBackupRefuses(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "gad.db")
	if _, err := ManualBackup(ctx, path, "", BackupOptions{}, false); err == nil {
		t.Error("backed up a database that isn't there")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("it made the database: %v", err)
	}
	path = oldDB(t)
	for _, suffix := range []string{"a b", "../x", "a.b", "-a", "wal", "x-journal", strings.Repeat("a", 65)} {
		if _, err := ManualBackup(ctx, path, suffix, BackupOptions{}, false); err == nil || !strings.Contains(err.Error(), "suffix") {
			t.Errorf("suffix %q: %v", suffix, err)
		}
	}
	if got := backups(t, path); len(got) != 0 {
		t.Errorf("a refused backup left %v", got)
	}
}

// Daily and prerestore backups share one limit, by the time in their names. Today's daily one and the one just made
// stay, whatever the limit, and those from before an upgrade have a limit of their own.
func TestPruneAutoTogether(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gad.db")
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.Local)
	made := prerestoreName(7, now)
	early := prerestoreName(6, now.Add(-time.Hour))
	upgrades := []string{"migration-20200101-v3", "migration-20200102-v4"}
	for i := range keepMigrations + 1 { // more than stay after an upgrade: only an upgrade makes room there
		upgrades = append(upgrades, fmt.Sprintf("v2-2019010%dT000000.000000Z", i+1))
	}
	manual := "manual-20200101T000000.000000Z"
	reset := func() {
		for _, n := range append([]string{"day-20261203", "day-20261204", "day-20261205", early, made, manual}, upgrades...) {
			if err := os.WriteFile(path+bak+n, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for limit, want := range map[int][]string{
		1: {"day-20261205", made},
		2: {"day-20261205", made},
		3: {"day-20261205", early, made},
		4: {"day-20261204", "day-20261205", early, made},
		9: {"day-20261203", "day-20261204", "day-20261205", early, made},
	} {
		reset()
		BackupOptions{MaxAuto: limit}.pruneAuto(path, made, now)
		got := append(names(t, path, "daily"), names(t, path, "prerestore")...)
		if !slices.Equal(got, want) {
			t.Errorf("limit %d: %v, want %v", limit, got, want)
		}
		if len(names(t, path, "manual")) != 1 {
			t.Errorf("limit %d: the manual one is gone", limit)
		}
		if got := append(names(t, path, "migration"), names(t, path, "version")...); !slices.Equal(got, upgrades) {
			t.Errorf("limit %d: from before upgrades %v, want %v", limit, got, upgrades)
		}
	}
}

// With a limit of 1, the day's later writes don't make the daily backup again.
func TestDailyBackupOnceWithLowLimit(t *testing.T) {
	s, path, day := dailyStore(t)
	s.backups.MaxAuto = 1
	addPlan(t, s, "one")
	*day = day.AddDate(0, 0, 1)
	other := path + ".bak-prerestore-20261202T120000.000000Z-v3" // newer than the day's start
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	addPlan(t, s, "two")
	addPlan(t, s, "three")
	if n := plansIn(t, path+".bak-day-20261202"); n != 1 {
		t.Errorf("the daily backup has %d plans, want the 1 from before the day's first write", n)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Errorf("the older backup: %v", err)
	}
}

// Every kind of backup goes to Folder, and those beside the database still count.
func TestBackupFolder(t *testing.T) {
	ctx := context.Background()
	folder := filepath.Join(t.TempDir(), "baks")
	path := oldDB(t)
	var warned []string
	o := BackupOptions{Folder: folder, MaxManual: 2, Warn: func(m string) { warned = append(warned, m) }, clock: ticking()}

	// The folder isn't there: the backup is beside the database, and gad doesn't make the folder.
	first, err := ManualBackup(ctx, path, "first", o, false)
	if err != nil || filepath.Dir(first.Backup.Path) != filepath.Dir(path) {
		t.Fatalf("without the folder: %+v, %v", first, err)
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "db.backup_folder") {
		t.Errorf("warnings: %q", warned)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("the folder was made: %v", err)
	}

	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	second, err := ManualBackup(ctx, path, "second", o, false)
	if err != nil || filepath.Dir(second.Backup.Path) != folder || second.Count != 2 {
		t.Fatalf("with the folder: %+v, %v", second, err)
	}
	if got := backups(t, path); len(got) != 1 {
		t.Errorf("beside the database: %v, want only the first", got)
	}
	third, err := ManualBackup(ctx, path, "", o, false)
	if err != nil || !slices.Equal(third.Deleted, []string{first.Backup.Name}) || len(backups(t, path)) != 0 {
		t.Errorf("past the limit, in both places: %+v, %v", third, err)
	}

	// An upgrade, a daily backup and a restore.
	newer, err := open(ctx, path, withMigration(t, "ALTER TABLE plans ADD COLUMN extra TEXT;"), nil, o)
	if err != nil || filepath.Dir(newer.Backup()) != folder {
		t.Fatalf("the upgrade's backup: %v", err)
	}
	newer.Close() //nolint:errcheck // test cleanup

	path = filepath.Join(t.TempDir(), "gad.db")
	s, err := OpenIf(ctx, path, nil, o)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test cleanup
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local)
	s.clock = func() time.Time { return at }
	addPlan(t, s, "one")
	addPlan(t, s, "two")
	if _, err := os.Stat(filepath.Join(folder, "gad.db.bak-day-20261201")); err != nil {
		t.Errorf("the daily backup: %v", err)
	}
	saved, n, err := s.Restore(ctx, "day-20261201")
	if err != nil || n != 1 {
		t.Fatalf("restore: %d plans, %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(folder, "gad.db.bak-"+saved)); err != nil {
		t.Errorf("the restore's backup: %v", err)
	}
	if got := backups(t, path); len(got) != 0 || len(warned) != 1 {
		t.Errorf("beside the database: %v; warnings %q", got, warned)
	}
}

// A backup that someone opened, and that was left with its last writes in the -wal file, is restored with them.
func TestRestoreReadsWAL(t *testing.T) {
	ctx := context.Background()
	s, path, _ := dailyStore(t)
	addPlan(t, s, "one")
	addPlan(t, s, "two")
	name := "manual-20261204T195931.009464Z"
	// The open database's files as they are: the plans are still in its -wal.
	for _, ext := range []string{"", "-wal"} {
		if err := copyFile(path+ext, path+bak+name+ext); err != nil {
			t.Fatal(err)
		}
	}
	if _, n, err := CheckBackup(ctx, path, name, BackupOptions{}); err != nil || n != 2 {
		t.Errorf("%d plans, %v", n, err)
	}
}

// While the folder is away, gad can't see the names in it and can use one again. Both files are listed, a restore
// doesn't choose between them, and making room for another deletes only the one it means to.
func TestBackupFolderComesBack(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	folder, away := filepath.Join(dir, "baks"), filepath.Join(dir, "away")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	path := oldDB(t)
	o := BackupOptions{Folder: folder}
	fails := withMigration(t, "ALTER TABLE nothing ADD COLUMN extra TEXT;")
	upgrade := func() {
		if _, err := open(ctx, path, fails, nil, o); err == nil {
			t.Fatal("the migration didn't fail")
		}
	}
	upgrade()
	if err := os.Rename(folder, away); err != nil {
		t.Fatal(err)
	}
	upgrade()
	if err := os.Rename(away, folder); err != nil {
		t.Fatal(err)
	}
	upgrade()

	all, err := Backups(path, o)
	if err != nil || len(all) != 3 {
		t.Fatalf("%d backups, want 3: %+v, %v", len(all), all, err)
	}
	count := map[string]int{}
	twice := ""
	for _, b := range all {
		if count[b.Name]++; count[b.Name] == 2 {
			twice = b.Name
		}
	}
	if len(count) != 2 || twice == "" {
		t.Fatalf("names %v, want one twice and a new one", count)
	}
	if _, _, err := CheckBackup(ctx, path, twice, o); err == nil || !strings.Contains(err.Error(), "two backups are named "+twice) {
		t.Errorf("restoring a name with two files: %v", err)
	}
	if gone := remove(all[:1]); len(gone) != 1 {
		t.Errorf("deleted %v", gone)
	}
	if left, err := Backups(path, o); err != nil || len(left) != 2 {
		t.Errorf("%d left, want 2: %v", len(left), err)
	}
	if gone := remove(all[:1]); len(gone) != 0 {
		t.Errorf("it says it deleted a file that isn't there: %v", gone)
	}
}

// A folder that's there but can't be looked in doesn't make each write replace the day's backup.
func TestBackupFolderUnsearchable(t *testing.T) {
	s, path, day := dailyStore(t)
	s.backups.Folder = t.TempDir()
	if err := os.Chmod(s.backups.Folder, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.backups.Folder, "x")); os.IsNotExist(err) {
		t.Skip("this user can look in any folder")
	}
	defer os.Chmod(s.backups.Folder, 0o700) //nolint:errcheck,gosec // so it can be removed
	addPlan(t, s, "one")
	*day = day.AddDate(0, 0, 1)
	var warned []string
	s.SetWarn(func(m string) { warned = append(warned, m) })
	addPlan(t, s, "two")
	addPlan(t, s, "three")
	if n := plansIn(t, path+".bak-day-20261202"); n != 1 {
		t.Errorf("the daily backup has %d plans, want the 1 from before the day's first write", n)
	}
	if len(warned) != 1 {
		t.Errorf("warnings: %q", warned)
	}
}

// What's at the copy's temporary name is replaced, not written through, when it's a link to another file.
func TestCopyFileReplacesLink(t *testing.T) {
	dir := t.TempDir()
	from, to, other := filepath.Join(dir, "from"), filepath.Join(dir, "to"), filepath.Join(dir, "other")
	for f, text := range map[string]string{from: "backup", other: "mine"} {
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(other, to+".part"); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(from, to); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]string{to: "backup", other: "mine"} {
		if got, err := os.ReadFile(f); err != nil || string(got) != want { //nolint:gosec // the test's own file
			t.Errorf("%s: %q, %v; want %q", filepath.Base(f), got, err, want)
		}
	}
}

// The upgrade on the way to a restore doesn't delete the backup that's being restored.
func TestUpgradeKeepsRestored(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t)
	var old []string
	for i := range keepMigrations + 2 {
		old = append(old, fmt.Sprintf("migration-2020010%d-v1", i+1))
		if err := os.WriteFile(path+bak+old[i], nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	o := BackupOptions{Restoring: path + bak + old[0]}
	s, err := open(ctx, path, withMigration(t, "ALTER TABLE plans ADD COLUMN extra TEXT;"), nil, o)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test cleanup
	got := names(t, path, "migration")
	if len(got) != keepMigrations || got[0] != old[0] || slices.Contains(got, old[1]) {
		t.Errorf("migration backups %v, want %d with the one being restored, %s", got, keepMigrations, old[0])
	}
}

// A restore takes only the file that was checked, not another with its name that took its place.
func TestRestoreOnlyChecked(t *testing.T) {
	ctx := context.Background()
	s, path, day := dailyStore(t)
	dir := t.TempDir()
	s.backups.Folder = filepath.Join(dir, "baks")
	if err := os.Mkdir(s.backups.Folder, 0o700); err != nil {
		t.Fatal(err)
	}
	addPlan(t, s, "one")
	*day = day.AddDate(0, 0, 1)
	addPlan(t, s, "two")
	const name = "day-20261202"
	file, n, err := CheckBackup(ctx, path, name, s.backups)
	if err != nil || n != 1 || file != filepath.Join(s.backups.Folder, filepath.Base(path)+bak+name) {
		t.Fatalf("checked %s with %d plans, %v", file, n, err)
	}
	s.backups.Restoring = file
	if err := os.Rename(s.backups.Folder, filepath.Join(dir, "away")); err != nil {
		t.Fatal(err)
	}
	addPlan(t, s, "three") // makes the day's backup again, beside the database
	if _, _, err := s.Restore(ctx, name); err == nil || !strings.Contains(err.Error(), "nothing is restored") {
		t.Errorf("restoring another file: %v", err)
	}
	if n, err := s.planCount(ctx); err != nil || n != 3 {
		t.Errorf("%d plans, %v; want the 3 from before", n, err)
	}
	if err := os.Rename(filepath.Join(dir, "away"), s.backups.Folder); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path + bak + name); err != nil {
		t.Fatal(err)
	}
	if _, n, err := s.Restore(ctx, name); err != nil || n != 1 {
		t.Errorf("restoring the checked one: %d plans, %v", n, err)
	}
}

// mode=rw in ManualBackup: a database that's gone by the time it's opened isn't made again.
func TestOpenWithoutCreating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a#b?c%20.db")
	db, err := sql.Open("sqlite", DSN(path)+"&mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck // test cleanup
	if err := db.PingContext(context.Background()); err == nil {
		t.Error("opened a database that isn't there")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("it made the database: %v", err)
	}
}

// Upgrades that fail again and again don't push out the daily backups, and the newest 5 of their own stay.
func TestFailedUpgradesKeepDaily(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t)
	daily := []string{"day-20200101", "day-20200102", "day-20200103"}
	for _, name := range daily {
		if err := os.WriteFile(path+bak+name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fails := withMigration(t, "ALTER TABLE nothing ADD COLUMN extra TEXT;")
	for range DefaultMaxAuto + 5 {
		if _, err := open(ctx, path, fails, nil, BackupOptions{}); err == nil {
			t.Fatal("the migration didn't fail")
		}
	}
	s, err := open(ctx, path, withMigration(t, "ALTER TABLE plans ADD COLUMN extra TEXT;"), nil, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test cleanup
	if got := names(t, path, "daily"); !slices.Equal(got, daily) {
		t.Errorf("daily backups %v, want %v", got, daily)
	}
	got := names(t, path, "migration")
	if len(got) != keepMigrations || !slices.Contains(got, backupName(path, s.Backup())) {
		t.Errorf("migration backups %v, want %d with %s", got, keepMigrations, s.Backup())
	}
}

// TestCreateEmpty: with nothing to copy, a checkout's database starts as an empty file, made under the copy's lock, without
// the sidecars of a database deleted before it; a copy then finds it and leaves it alone, and so does a second make.
func TestCreateEmpty(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "gad.db")
	if err := os.WriteFile(path+"-wal", []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CreateEmpty(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + "-wal"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the stale -wal is still there: %v", err)
	}
	savePlan(t, path, "kept") // it opens as a database
	if err := CreateEmpty(path); err != nil {
		t.Fatal(err)
	}
	if n := planCountAt(t, path); n != 1 {
		t.Errorf("made again: %d plans, want the 1 kept", n)
	}
	from := filepath.Join(dir, "shared.db")
	savePlan(t, from, "shared")
	if err := CopyFile(ctx, from, path); !errors.Is(err, os.ErrExist) {
		t.Errorf("a copy onto it: %v, want os.ErrExist", err)
	}
}
