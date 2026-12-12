package store

import (
	"context"
	"fmt"
	"testing"

	"gad/internal/store/db"
)

// TestMigrate22 takes plans, blockers and requests from version 21 to 22: each starts at
// Medium. A blocker that a deleted task splits gives its priority to each part, and putting back a row recorded before
// rows had a priority keeps the one it has now.
func TestMigrate22(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	d := save(t, s, basic(t)).Doc
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 21); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB().ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	priority := func(table, id string) (got string) {
		t.Helper()
		if err := s.DB().QueryRowContext(ctx, fmt.Sprintf("SELECT priority FROM %s WHERE id = ?", table), id).Scan(&got); err != nil {
			t.Fatalf("%s %s: %v", table, id, err)
		}
		return got
	}
	const at = "2026-12-11T00:00:00Z"
	plan := d.Plan.ID
	task := func(id, slug string) {
		t.Helper()
		exec(`INSERT INTO tasks (id, plan_id, slug, title, kind, status, priority, created_at, updated_at)
			VALUES (?, ?, ?, 'x', 'todo', 'todo', 'medium', ?, ?)`, id, plan, slug, at, at)
	}
	task("watched", "todo-91")
	task("waiting1", "todo-92")
	task("waiting2", "todo-93")
	exec(`INSERT INTO blockers (id, plan_id, watched_task_id, slug, title, kind, created_at, updated_at)
		VALUES ('b', ?, 'watched', 'task_todo-91', '', 'task', ?, ?)`, plan, at, at)
	for _, n := range []string{"1", "2"} {
		exec(`INSERT INTO blocker_waits (id, plan_id, task_id, blocker_id, created_at, updated_at) VALUES (?, ?, ?, 'b', ?, ?)`,
			"w"+n, plan, "waiting"+n, at, at)
	}
	exec(`INSERT INTO requests (id, slug, title, kind, status, actor, created_at, updated_at) VALUES ('r', '1', 'x', 'close', 'open', 'user', ?, ?)`, at, at)

	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	for table, id := range map[string]string{"plans": plan, "blockers": "b", "requests": "r"} {
		if got := priority(table, id); got != "medium" {
			t.Errorf("%s after the migration: %q, want medium", table, got)
		}
	}

	exec(`UPDATE blockers SET priority = 'highest' WHERE id = 'b'`)
	exec(`DELETE FROM tasks WHERE id = 'watched'`)
	for _, w := range []string{"w1", "w2"} {
		var kind, got string
		if err := s.DB().QueryRowContext(ctx, `SELECT b.kind, b.priority FROM blocker_waits w JOIN blockers b ON b.id = w.blocker_id WHERE w.id = ?`, w).Scan(&kind, &got); err != nil {
			t.Fatal(err)
		}
		if kind != "external" || got != "highest" {
			t.Errorf("%s waits on a blocker of kind %s, priority %s; want external, highest", w, kind, got)
		}
	}

	exec(`UPDATE plans SET priority = 'low' WHERE id = ?`, plan)
	q := db.New(s.DB())
	before := fmt.Sprintf(`{"id": %q, "slug": %q, "title": "Old title", "status": "active", "updated_at": %q}`, plan, d.Plan.Slug, at)
	if err := q.RestorePlan(ctx, before); err != nil {
		t.Fatal(err)
	}
	if got := priority("plans", plan); got != "low" {
		t.Errorf("the plan after restoring a row with no priority: %q, want low, as it was", got)
	}
	before = fmt.Sprintf(`{"id": "new", "plan_id": %q, "slug": "B90", "title": "x", "kind": "user_question", "created_at": %q, "updated_at": %q}`, plan, at, at)
	if err := q.RestoreBlocker(ctx, before); err != nil {
		t.Fatal(err)
	}
	if got := priority("blockers", "new"); got != "medium" {
		t.Errorf("a blocker put back from a row with no priority: %q, want medium", got)
	}
}
