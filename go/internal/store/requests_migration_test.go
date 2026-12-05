package store

import (
	"context"
	"testing"
)

// TestRequestsMigration: the rebuild of comments keeps every comment and reply, up, down and up again. A comment is on one
// thing, and only one on a request has no plan. Down drops requests and their comments, and keeps the rest.
func TestRequestsMigration(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 11); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) error { _, err := s.DB().ExecContext(ctx, q); return err }
	must := func(q string) {
		t.Helper()
		if err := exec(q); err != nil {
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
	must(`INSERT INTO plans (id, slug, title, status, updated_at) VALUES ('p', 'p', 'P', 'active', 't')`)
	must(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at) VALUES ('h', 'p', '1', 'H', 't', 't')`)
	must(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, kind, status, priority, created_at, updated_at) VALUES ('k', 'p', 'h', '1.1', 'K', 'task', 'todo', 'high', 't', 't')`)
	// Three deep: the replies must survive the rebuild, which deletes them when the old table is dropped last.
	must(`INSERT INTO comments (id, plan_id, task_id, parent_id, kind, body, actor, created_at, updated_at) VALUES
		('c1', 'p', 'k', NULL, 'comment', 'one', 'user', 't1', 't1'),
		('c2', 'p', 'k', 'c1', 'comment', 'two', 'agent', 't2', 't2'),
		('c3', 'p', 'k', 'c2', 'comment', 'three', 'user', 't3', 't3')`)
	for i := range 2 {
		if _, err := p.UpTo(ctx, 12); err != nil {
			t.Fatal(err)
		}
		if n := count(`SELECT count(*) FROM comments WHERE parent_id IS NOT NULL`); n != 2 {
			t.Fatalf("round %d: %d replies left", i, n)
		}
		if i == 1 {
			break
		}
		must(`INSERT INTO requests (id, slug, title, kind, status, actor, created_at, updated_at) VALUES ('r', '1', 'Close p', 'close', 'queued', 'user', 't', 't')`)
		must(`INSERT INTO request_plans (id, request_id, plan_id, plan_slug, role, created_at, updated_at) VALUES ('rp', 'r', 'p', 'p', 'source', 't', 't')`)
		must(`INSERT INTO comments (id, request_id, kind, body, actor, created_at, updated_at) VALUES ('c4', 'r', 'issue', 'Which?', 'agent', 't4', 't4')`)
		for q, why := range map[string]string{
			`INSERT INTO comments (id, plan_id, task_id, request_id, kind, body, actor, created_at, updated_at) VALUES ('x1', 'p', 'k', 'r', 'comment', 'b', 'u', 't', 't')`: "on two things",
			`INSERT INTO comments (id, plan_id, kind, body, actor, created_at, updated_at) VALUES ('x2', 'p', 'comment', 'b', 'u', 't', 't')`:                                "on nothing",
			`INSERT INTO comments (id, plan_id, request_id, kind, body, actor, created_at, updated_at) VALUES ('x3', 'p', 'r', 'comment', 'b', 'u', 't', 't')`:               "on a request, with a plan",
			`INSERT INTO comments (id, task_id, kind, body, actor, created_at, updated_at) VALUES ('x4', 'k', 'comment', 'b', 'u', 't', 't')`:                                "on a task, without a plan",
		} {
			if exec(q) == nil {
				t.Errorf("a comment %s was stored", why)
			}
		}
		if n := count(`SELECT count(*) FROM change_pending WHERE row_id = 'c4'`); n != 0 {
			t.Errorf("a request's comment is in the history")
		}
		// The plan goes; the request and its comment stay.
		must(`DELETE FROM plans WHERE id = 'p'`)
		if n := count(`SELECT count(*) FROM requests r JOIN request_plans rp ON rp.request_id = r.id JOIN comments c ON c.request_id = r.id WHERE rp.plan_slug = 'p'`); n != 1 {
			t.Errorf("after the plan was deleted: %d", n)
		}
		must(`INSERT INTO plans (id, slug, title, status, updated_at) VALUES ('p', 'p', 'P', 'active', 't')`)
		must(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at) VALUES ('h', 'p', '1', 'H', 't', 't')`)
		must(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, kind, status, priority, created_at, updated_at) VALUES ('k', 'p', 'h', '1.1', 'K', 'task', 'todo', 'high', 't', 't')`)
		must(`INSERT INTO comments (id, plan_id, task_id, parent_id, kind, body, actor, created_at, updated_at) VALUES
			('c1', 'p', 'k', NULL, 'comment', 'one', 'user', 't1', 't1'), ('c2', 'p', 'k', 'c1', 'comment', 'two', 'agent', 't2', 't2'),
			('c3', 'p', 'k', 'c2', 'comment', 'three', 'user', 't3', 't3')`)
		if _, err := p.DownTo(ctx, 11); err != nil {
			t.Fatal(err)
		}
		if n := count(`SELECT count(*) FROM comments`); n != 3 {
			t.Errorf("down kept %d comments, want the 3 on the plan", n)
		}
	}
	must(`DELETE FROM change_pending`)
}
