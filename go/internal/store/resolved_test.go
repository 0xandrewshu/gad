package store

import (
	"context"
	"path/filepath"
	"testing"
)

// TestResolvedAtMigration: 00008 renames cleared_at, also in the open_blockers view and the history, and back.
func TestResolvedAtMigration(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "gad.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // a test's
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 7); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB().ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(q string) (n int) {
		t.Helper()
		if err := s.DB().QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	exec(`INSERT INTO plans (id, slug, title, status, updated_at) VALUES ('p', 'p', 'P', 'active', 't')`)
	exec(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at) VALUES ('h', 'p', '1', 'H', 't', 't')`)
	exec(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, status, priority, created_at, updated_at) VALUES ('k', 'p', 'h', '1.1', 'K', 'todo', 'medium', 't', 't')`)
	exec(`INSERT INTO blockers (id, plan_id, task_id, slug, title, kind, outcome, cleared_at, created_at, updated_at) VALUES
		('b1', 'p', 'k', 'user_1.1_1', 'x', 'user', NULL, NULL, 't', 't'), ('b2', 'p', 'k', 'user_1.1_2', 'y', 'user', 'yes', '2026-12-01T00:00:00Z', 't', 't')`)
	exec(`INSERT INTO changes (id, actor, command, created_at) VALUES ('c', 'a', 'x', 't')`)
	exec(`INSERT INTO change_items (id, change_id, plan_id, entity, row_id, op, row, created_at)
		SELECT 'i' || seq, 'c', plan_id, entity, row_id, op, row, 't' FROM change_pending`)

	check := func(is, was string) {
		t.Helper()
		if n := count(`SELECT COUNT(*) FROM open_blockers`); n != 1 {
			t.Errorf("%s: %d open blockers, want 1", is, n)
		}
		for _, table := range []string{"change_items", "change_pending"} {
			if n := count(`SELECT COUNT(*) FROM ` + table + ` WHERE entity = 'blockers' AND json_extract(row, '$.` + is + `') = '2026-12-01T00:00:00Z'`); n != 1 {
				t.Errorf("%s: %d times in %s, want 1", is, n, table)
			}
			if n := count(`SELECT COUNT(*) FROM ` + table + ` WHERE json_type(row, '$.` + was + `') IS NOT NULL`); n != 0 {
				t.Errorf("%s is still %d times in %s", was, n, table)
			}
		}
	}
	check("cleared_at", "resolved_at")
	if _, err := p.UpTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	check("resolved_at", "cleared_at")
	exec(`UPDATE blockers SET resolved_at = '2026-12-02T00:00:00Z' WHERE id = 'b1'`)
	if n := count(`SELECT COUNT(*) FROM change_pending WHERE json_extract(row, '$.resolved_at') = '2026-12-02T00:00:00Z'`); n != 1 {
		t.Errorf("the history trigger wrote resolved_at %d times, want 1", n)
	}
	exec(`UPDATE blockers SET resolved_at = NULL WHERE id = 'b1'`)
	if _, err := p.DownTo(ctx, 7); err != nil {
		t.Fatal(err)
	}
	check("cleared_at", "resolved_at")
}
