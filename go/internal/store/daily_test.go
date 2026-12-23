package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// addPlan saves a plan with the given name.
func addPlan(t *testing.T, s *Store, slug string) {
	t.Helper()
	d := reID(basic(t))
	d.Plan.Slug = slug
	if _, err := s.Save(context.Background(), d); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, path, kind string) []string {
	t.Helper()
	all, err := Backups(path, BackupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, b := range all {
		if b.Kind == kind {
			out = append(out, b.Name)
		}
	}
	slices.Sort(out)
	return out
}

func plansIn(t *testing.T, path string) int {
	t.Helper()
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // only read from
	n, err := s.planCount(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func dailyStore(t *testing.T) (s *Store, path string, day *time.Time) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "a#b?c%20.db")
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() }) //nolint:errcheck // test cleanup
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local)
	s.clock = func() time.Time { return at }
	return s, path, &at
}

// The first write of a day copies the database as it was before it; later ones that day don't.
func TestDailyBackup(t *testing.T) {
	s, path, day := dailyStore(t)
	addPlan(t, s, "one")
	if got := names(t, path, "daily"); len(got) != 0 {
		t.Errorf("an empty database was backed up: %v", got)
	}
	*day = day.AddDate(0, 0, 1)
	addPlan(t, s, "two")
	addPlan(t, s, "three")
	if got := names(t, path, "daily"); !slices.Equal(got, []string{"day-20261202"}) {
		t.Fatalf("daily backups: %v", got)
	}
	file := path + ".bak-day-20261202"
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the backup's file: %v, %v", fi, err)
	}
	if n := plansIn(t, file); n != 1 {
		t.Errorf("the backup has %d plans, want the 1 from before the day's first write", n)
	}
}

// The newest daily backups stay, up to the limit, and older ones go. The ones made before an upgrade stay.
func TestDailyBackupPrunes(t *testing.T) {
	s, path, day := dailyStore(t)
	addPlan(t, s, "one")
	old := path + ".bak-v3-20200101T000000.000000Z"
	if err := os.WriteFile(old, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range DefaultMaxAuto + 3 {
		*day = day.AddDate(0, 0, 1)
		addPlan(t, s, "p"+strings.Repeat("x", i+1))
	}
	got := names(t, path, "daily")
	if len(got) != DefaultMaxAuto || got[0] != "day-20261205" || got[len(got)-1] != "day-20261224" {
		t.Errorf("daily backups: %v", got)
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("the older backup from an upgrade: %v", err)
	}
}

// A backup that fails warns, and the write goes on.
func TestDailyBackupFails(t *testing.T) {
	s, path, day := dailyStore(t)
	addPlan(t, s, "one")
	*day = day.AddDate(0, 0, 1)
	// A directory that isn't empty, where the copy would be written.
	if err := os.MkdirAll(path+".bak-day-20261202.part/x", 0o700); err != nil {
		t.Fatal(err)
	}
	var warned []string
	s.SetWarn(func(m string) { warned = append(warned, m) })
	addPlan(t, s, "two")
	if len(warned) != 1 || !strings.Contains(warned[0], "backup of the database failed") {
		t.Errorf("warnings: %q", warned)
	}
	if n, err := s.planCount(context.Background()); err != nil || n != 2 {
		t.Errorf("%d plans, %v", n, err)
	}
	// The next write tries again.
	if err := os.RemoveAll(path + ".bak-day-20261202.part"); err != nil {
		t.Fatal(err)
	}
	addPlan(t, s, "three")
	if got := names(t, path, "daily"); len(got) != 1 {
		t.Errorf("after the retry: %v", got)
	}
}

// dumpTable writes every row of a table, with every column.
func dumpTable(t *testing.T, s *Store, table string, out *strings.Builder) {
	t.Helper()
	rows, err := s.db.Query("SELECT * FROM " + table + " ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // test cleanup after reads
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(out, "%s|%v\n", table, vals)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// A restore puts everything back, history and comments included, also for a Store that was open all along.
// Restoring the copy it made first goes back again.
func TestRestore(t *testing.T) {
	ctx := context.Background()
	s, path, day := dailyStore(t)
	addPlan(t, s, "one")
	if _, err := s.db.Exec(`INSERT INTO comments (id, request_id, kind, body, actor, created_at, updated_at)
		VALUES ('c', NULL, 'comment', 'hello', 'user', 'now', 'now')`); err == nil {
		t.Fatal("a comment on nothing was stored")
	}
	if _, err := s.db.Exec(`INSERT INTO blockers (id, plan_id, slug, title, kind, created_at, updated_at)
		SELECT 'b', id, 'B1', 'say yes', 'user_action', 'now', 'now' FROM plans LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO comments (id, plan_id, blocker_id, kind, body, actor, created_at, updated_at)
		SELECT 'c', plan_id, id, 'comment', 'hello', 'user', 'now', 'now' FROM blockers LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	dump := func(st *Store) string {
		var out strings.Builder
		for _, table := range []string{"plans", "phases", "tasks", "work_log", "comments", "blockers", "changes", "change_items"} {
			dumpTable(t, st, table, &out)
		}
		return out.String()
	}
	before := dump(s)
	if !strings.Contains(before, "comments|") {
		t.Fatal("the test needs a comment")
	}
	*day = day.AddDate(0, 0, 1)
	addPlan(t, s, "two")
	later := dump(s)

	other, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close() //nolint:errcheck // test cleanup
	file, err := os.ReadFile(path + ".bak-day-20261202")
	if err != nil {
		t.Fatal(err)
	}
	if _, n, err := CheckBackup(ctx, path, "day-20261202", BackupOptions{}); err != nil || n != 1 {
		t.Errorf("CheckBackup: %d, %v", n, err)
	}
	saved, n, err := other.Restore(ctx, "day-20261202")
	if err != nil || n != 1 || saved == "" {
		t.Fatalf("Restore: %q, %d, %v", saved, n, err)
	}
	if got := dump(s); got != before {
		t.Errorf("after the restore:\n%s\nwant:\n%s", got, before)
	}
	if now, err := os.ReadFile(path + ".bak-day-20261202"); err != nil || string(now) != string(file) {
		t.Errorf("the restore changed the backup (%v)", err)
	}
	if _, _, err := s.Restore(ctx, saved); err != nil {
		t.Fatal(err)
	}
	if got := dump(other); got != later {
		t.Errorf("after restoring %s:\n%s\nwant:\n%s", saved, got, later)
	}
	addPlan(t, s, "three") // and it can be written
}

// A backup that can't be restored leaves the database alone.
func TestRestoreRefuses(t *testing.T) {
	ctx := context.Background()
	s, path, _ := dailyStore(t)
	addPlan(t, s, "one")
	if err := os.WriteFile(path+".bak-day-20200101", []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	// A real copy with some pages overwritten: it opens, and only the check finds it.
	damaged := path + ".bak-day-20200103"
	if err := copyDB(ctx, s.db, damaged); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(damaged)
	if err != nil {
		t.Fatal(err)
	}
	for i := len(b) / 2; i < len(b); i++ {
		b[i] = 0xff
	}
	if err := os.WriteFile(damaged, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := CheckBackup(ctx, path, "day-20200103", BackupOptions{}); err == nil || !strings.Contains(err.Error(), "backup day-20200103") {
		t.Errorf("a damaged backup: %v", err)
	}
	for _, name := range []string{"day-20200101", "day-20200102", "day-20200103", "../x", ""} {
		if _, _, err := s.Restore(ctx, name); err == nil {
			t.Errorf("restored %q", name)
		}
	}
	if n, err := s.planCount(ctx); err != nil || n != 1 {
		t.Errorf("%d plans, %v", n, err)
	}
	if got := names(t, path, "prerestore"); len(got) != 0 {
		t.Errorf("a refused restore made backups: %v", got)
	}
}
