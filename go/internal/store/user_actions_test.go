package store

import (
	"context"
	"testing"
)

// TestUserActionsMigration: a blocker of kind user becomes an action that its task waits on, in the table and in the
// history, and back again. The migration's own edits aren't recorded, or the next change would hold them.
func TestUserActionsMigration(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB().ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	read := func(q string) (v string) {
		t.Helper()
		if err := s.DB().QueryRowContext(ctx, q).Scan(&v); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return v
	}
	const id, gone = "00000000-0000-7000-8000-00000000000f", "00000000-0000-7000-8000-000000000020"
	exec(`INSERT INTO plans (id, slug, title, status, updated_at) VALUES ('p', 'p', 'P', 'active', 't')`)
	exec(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at) VALUES ('h', 'p', '1', 'H', 't', 't')`)
	exec(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, status, priority, created_at, updated_at) VALUES ('k', 'p', 'h', '1.1', 'K', 'blocked', 'medium', 't', 't')`)
	exec(`INSERT INTO blockers (id, plan_id, task_id, slug, title, kind, created_at, updated_at) VALUES
		('` + id + `', 'p', 'k', 'user_1.1_1', 'say yes', 'user', 't2', 't2'), ('` + gone + `', 'p', 'k', 'user_1.1_2', 'never mind', 'user', 't1', 't1'), ('x', 'p', 'k', 'external_1.1_1', 'a release', 'external', 't', 't')`)
	exec(`INSERT INTO comments (id, plan_id, blocker_id, kind, body, actor, created_at, updated_at) VALUES ('c', 'p', '` + id + `', 'comment', 'Soon', 'user', 't', 't')`)
	// A reply on the task to a comment on the blocker: the drop would cascade to it.
	exec(`INSERT INTO comments (id, plan_id, task_id, parent_id, kind, body, actor, created_at, updated_at) VALUES ('r', 'p', 'k', 'c', 'comment', 'Thanks', 'user', 't', 't')`)
	exec(`DELETE FROM blockers WHERE id = '` + gone + `'`)
	exec(`INSERT INTO changes (id, actor, command, created_at) VALUES ('c', 'a', 'x', 't')`)
	exec(`INSERT INTO change_items (id, change_id, plan_id, entity, row_id, op, row, created_at)
		SELECT '00000000-0000-7000-8000-0000000000' || (10 + 2 * seq), 'c', plan_id, entity, row_id, op, row, 't' FROM change_pending`)
	exec(`DELETE FROM change_pending`)

	if _, err := p.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ q, want string }{
		{`SELECT slug || kind || title || coalesce(task_id, '-') FROM blockers WHERE id = '` + id + `'`, "B1user_actionsay yes-"},
		{`SELECT id || task_id || blocking_blocker_id FROM blocker_waits`, "00000000-0000-7000-8000-000000000000k" + id},
		{`SELECT group_concat(slug) FROM (SELECT slug FROM open_blockers WHERE task_id = 'k' ORDER BY slug)`, "B1,external_1.1_1"},
		{`SELECT body FROM comments WHERE blocker_id = '` + id + `'`, "Soon"},
		{`SELECT body FROM comments WHERE parent_id = 'c'`, "Thanks"},
		{`SELECT COUNT(*) FROM change_pending`, "0"},
		{`SELECT COUNT(*) FROM change_items WHERE json_extract(row, '$.kind') = 'user'`, "0"},
		// The deleted one has the number after it.
		{`SELECT group_concat(op || json_extract(row, '$.slug') || coalesce(json_extract(row, '$.task_id'), '-')) FROM (SELECT * FROM change_items WHERE entity = 'blockers' AND json_extract(row, '$.kind') = 'user_action' ORDER BY id)`, "createB1-,createB2-,deleteB2-"},
		{
			`SELECT group_concat(op || row_id || json_extract(row, '$.task_id')) FROM (SELECT * FROM change_items WHERE entity = 'blocker_waits' ORDER BY id)`,
			"create00000000-0000-7000-8000-000000000000k,create00000000-0000-7000-8000-000000000021k,delete00000000-0000-7000-8000-000000000021k",
		},
	} {
		if got := read(c.q); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", c.q, got, c.want)
		}
	}

	if _, err := p.DownTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	if got := read(`SELECT slug || kind || title || task_id FROM blockers WHERE id = '` + id + `'`); got != "user_1.1_1usersay yesk" {
		t.Errorf("down: %s", got)
	}
	if got := read(`SELECT COUNT(*) FROM change_pending`); got != "0" {
		t.Errorf("down left %s rows pending", got)
	}
	if got := read(`SELECT COUNT(*) FROM change_items WHERE entity = 'blocker_waits' OR json_extract(row, '$.kind') = 'user_action' OR entity = 'blockers' AND json_extract(row, '$.task_id') IS NULL`); got != "0" {
		t.Errorf("down left %s new rows in the history", got)
	}
}
