package store

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/store/db"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gad.db")
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() }) //nolint:errcheck // test cleanup after reads
	return s, path
}

func schemaSQL(t *testing.T, s *Store) string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT name, sql FROM sqlite_schema
		WHERE name NOT LIKE 'sqlite_%' AND name != 'goose_db_version' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // test cleanup after reads
	var b strings.Builder
	for rows.Next() {
		var name string
		var sqlText *string
		if err := rows.Scan(&name, &sqlText); err != nil {
			t.Fatal(err)
		}
		b.WriteString(name + "\n")
		if sqlText != nil {
			b.WriteString(*sqlText + "\n")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// A filename with URI metacharacters opens that file, not a truncated or decoded one.
func TestOpenPathWithURICharacters(t *testing.T) {
	for _, name := range []string{"a#b.db", "a?b.db", "a%20b.db", "a b.db"} {
		dir := t.TempDir()
		s, err := Open(context.Background(), filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s.Close() //nolint:errcheck // test cleanup after reads
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s: file not created: %v", name, err)
		}
	}
}

func TestOpenCreatesSchema(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)

	var n int
	err := s.DB().QueryRow(`SELECT count(*) FROM sqlite_schema
		WHERE type = 'table' AND name IN ('plans', 'phases', 'tasks', 'work_log', 'changes', 'change_items', 'blockers', 'links', 'workspaces', 'runs')`).Scan(&n)
	if err != nil || n != 10 {
		t.Fatalf("tables: got %d, %v; want 10", n, err)
	}

	// Where each change was made (provenance columns).
	err = s.DB().QueryRow(`SELECT count(*) FROM pragma_table_info('changes')
		WHERE name IN ('agent', 'host', 'user', 'cwd', 'session', 'workspace_id', 'commit_hash')`).Scan(&n)
	if err != nil || n != 7 {
		t.Fatalf("changes provenance columns: got %d, %v; want 7", n, err)
	}

	// The sqlc pipeline works.
	if c, err := db.New(s.DB()).CountPlans(ctx); err != nil || c != 0 {
		t.Fatalf("CountPlans: got %d, %v", c, err)
	}

	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	known, err := Known()
	if err != nil {
		t.Fatal(err)
	}
	if v, err := p.GetDBVersion(ctx); err != nil || v != known {
		t.Fatalf("goose version: got %d, %v; want %d", v, err, known)
	}

	// Reopening the same file runs nothing new.
	s.Close() //nolint:errcheck // test cleanup after reads
	s2, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close() //nolint:errcheck // test cleanup after reads
	p2, _ := NewProvider(s2.DB())
	if res, err := p2.Up(ctx); err != nil || len(res) != 0 {
		t.Fatalf("second Up: ran %d, %v; want 0", len(res), err)
	}
}

func TestForeignKeysOnEveryConnection(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	s.DB().SetMaxOpenConns(4)
	// Hold several connections at once so the pool has to open new ones.
	var conns []interface{ Close() error }
	for i := 0; i < 4; i++ {
		c, err := s.DB().Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
		var fk int
		if err := c.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
			t.Fatalf("conn %d: foreign_keys = %d, %v; want 1", i, fk, err)
		}
		var mode string
		if err := c.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
			t.Fatalf("conn %d: journal_mode = %q, %v; want wal", i, mode, err)
		}
	}
	for _, c := range conns {
		c.Close() //nolint:errcheck // test cleanup after reads
	}
}

func TestConstraints(t *testing.T) {
	s, _ := openTemp(t)
	d := s.DB()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`INSERT INTO plans (id, slug, title, updated_at) VALUES ('p1', 'x', 'X', 'now')`)
	mustExec(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at)
		VALUES ('ph1', 'p1', '1', 'One', 'now', 'now')`)

	insertTask := `INSERT INTO tasks
		(id, plan_id, phase_id, slug, title, status, priority, created_at, updated_at)
		VALUES (?, 'p1', ?, ?, 'T', ?, 'high', 'now', 'now')`
	if _, err := d.Exec(insertTask, "t1", "missing", "1.1", "todo"); err == nil ||
		!strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Fatalf("bad phase_id: want FOREIGN KEY failure, got %v", err)
	}
	// Status is deliberately not constrained in SQL; Go validation checks the JSON instead.
	mustExec(insertTask, "t1", "ph1", "1.1", "done")
	if _, err := d.Exec(insertTask, "t2", "ph1", "1.1", "todo"); err == nil ||
		!strings.Contains(err.Error(), "UNIQUE") {
		t.Fatalf("duplicate slug: want UNIQUE failure, got %v", err)
	}

	// Deleting the plan cascades to phases and tasks.
	mustExec(`DELETE FROM plans WHERE id = 'p1'`)
	var n int
	if err := d.QueryRow(`SELECT (SELECT count(*) FROM phases) + (SELECT count(*) FROM tasks)`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("cascade: %d rows left", n)
	}
}

func TestDownUpRestoresSchema(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	before := schemaSQL(t, s)
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if got := schemaSQL(t, s); got != "" {
		t.Fatalf("after Down, schema not empty:\n%s", got)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if after := schemaSQL(t, s); after != before {
		t.Fatalf("schema changed after Down+Up:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// TestTaskRowsAndHistory checks the parts of the tasks schema that SQL alone decides: a to-do has
// no phase, deleting a task keeps its notes (unlinked), and history records a change to a Task
// Breakdown field but not an update that changes nothing.
func TestTaskRowsAndHistory(t *testing.T) {
	s, _ := openTemp(t)
	d := s.DB()
	exec := func(q string) {
		t.Helper()
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO plans (id, slug, title, updated_at) VALUES ('p1', 'x', 'X', 'now')`)
	exec(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at) VALUES ('ph1', 'p1', '1', 'One', 'now', 'now')`)
	exec(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, status, priority, created_at, updated_at)
		VALUES ('t1', 'p1', 'ph1', '1.1', 'T', 'todo', 'high', 'now', 'now')`)
	exec(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, kind, status, priority, rank, created_at, updated_at)
		VALUES ('t2', 'p1', NULL, 'todo-1', 'Later', 'todo', 'todo', 'medium', 'V', 'now', 'now')`)

	var kind, status string
	if err := d.QueryRow(`SELECT t.kind, p.status FROM tasks t JOIN plans p ON p.id = t.plan_id
		WHERE t.id = 't1'`).Scan(&kind, &status); err != nil || kind != "task" || status != "active" {
		t.Fatalf("defaults: kind %q, plan status %q, %v; want task, active", kind, status, err)
	}

	exec(`DELETE FROM change_pending`)
	exec(`UPDATE tasks SET verification = 'go test ./...' WHERE id = 't1'`)
	var got string
	if err := d.QueryRow(`SELECT json_extract(row, '$.verification') FROM change_pending
		WHERE entity = 'tasks' AND op = 'update'`).Scan(&got); err != nil || got != "go test ./..." {
		t.Fatalf("history of a field change: %q, %v", got, err)
	}
	exec(`DELETE FROM change_pending`)
	exec(`UPDATE tasks SET verification = 'go test ./...' WHERE id = 't1'`)
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM change_pending`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("history of a no-op update: %d rows, %v; want 0", n, err)
	}

	exec(`INSERT INTO work_log (id, plan_id, task_id, slug, title, body, rank, created_at, updated_at)
		VALUES ('n1', 'p1', 't1', 'log-1', '', '- did it', 'V', 'now', 'now')`)
	exec(`DELETE FROM tasks WHERE id = 't1'`)
	var tid sql.NullString
	if err := d.QueryRow(`SELECT task_id FROM work_log WHERE id = 'n1'`).Scan(&tid); err != nil || tid.Valid {
		t.Fatalf("Work Log entry after its task's delete: task_id %v, %v; want NULL", tid, err)
	}
}

// A database that a newer gad upgraded is refused, and left as it was.
func TestOpenRefusesNewer(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	if _, err := s.DB().Exec(`INSERT INTO goose_db_version (version_id, is_applied) VALUES (999, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil { // the last close checkpoints the WAL into the file
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := Open(ctx, path); err == nil {
		s.Close() //nolint:errcheck // the test has already failed
		t.Fatal("opened a database at version 999")
	} else if !strings.Contains(err.Error(), path+" is at version 999, but this gad only knows versions up to ") {
		t.Errorf("error %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("the refused database changed")
	}
}
