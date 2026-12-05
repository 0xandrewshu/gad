package store

import (
	"context"
	"testing"
)

// TestUserQuestionsMigration: a task of kind decision becomes a question, or an action when it asks nothing, in the
// table and in the history, and back again. Nothing that waited on one starts to wait on something else.
func TestUserQuestionsMigration(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 9); err != nil {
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
	exec(`INSERT INTO plans (id, slug, title, status, updated_at) VALUES ('p', 'p', 'P', 'active', 't')`)
	exec(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at) VALUES ('h', 'p', '1', 'H', 't', 't')`)
	exec(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, kind, status, priority, design, comments, created_at, updated_at) VALUES
		('open', 'p', 'h', '1.1', 'Which?', 'decision', 'todo', 'high', 'Why.', NULL, 't', 't'),
		('done', 'p', 'h', '1.2', 'Pick one', 'decision', 'completed', 'high', 'Why.' || char(10) || '- A: This', 'A: This', 't', 't'),
		('act', 'p', 'h', '1.3', 'Merge it', 'decision', 'blocked', 'high', NULL, NULL, 't', 't'),
		('gone', 'p', 'h', '1.4', 'Or that?', 'decision', 'skipped', 'high', NULL, 'not needed', 't', 't'),
		('back', 'p', 'h', '1.5', 'Really?', 'decision', 'todo', 'high', NULL, 'Clarify: what?', 't', 't'),
		('k', 'p', 'h', '1.6', 'K', 'task', 'blocked', 'high', NULL, NULL, 't', 't'),
		('l', 'p', 'h', '1.7', 'L', 'task', 'todo', 'high', NULL, NULL, 't', 't')`)
	exec(`INSERT INTO blockers (id, plan_id, task_id, blocking_task_id, slug, title, kind, created_at, updated_at) VALUES
		('w1', 'p', 'k', 'open', 'a', '', 'task', 't', 't'), ('w2', 'p', 'l', 'done', 'b', '', 'task', 't', 't'),
		('w3', 'p', 'act', 'l', 'c', '', 'task', 't', 't'), ('w4', 'p', 'k', 'l', 'd', '', 'task', 't', 't')`)
	exec(`INSERT INTO artifacts (id, plan_id, slug, title, kind, target, created_at, updated_at) VALUES ('f', 'p', 'mock-1', 'Mock', 'mock', 'https://x', 't', 't')`)
	exec(`INSERT INTO artifact_tasks (id, plan_id, artifact_id, task_id, created_at, updated_at) VALUES ('ft', 'p', 'f', 'open', 't', 't')`)
	exec(`INSERT INTO comments (id, plan_id, task_id, kind, body, actor, created_at, updated_at) VALUES ('c', 'p', 'done', 'answer', 'A: This', 'user', 't9', 't9')`)
	exec(`INSERT INTO changes (id, actor, command, created_at) VALUES ('c', 'a', 'x', 't')`)
	exec(`INSERT INTO change_items (id, change_id, plan_id, entity, row_id, op, row, created_at)
		SELECT '00000000-0000-7000-8000-0000000000' || (10 + 2 * seq), 'c', plan_id, entity, row_id, op, row, 't' FROM change_pending`)
	exec(`DELETE FROM change_pending`)
	held := func() string {
		return read(`SELECT group_concat(task_id) FROM (SELECT DISTINCT task_id FROM open_blockers WHERE task_id IN ('k', 'l') ORDER BY 1)`)
	}
	before := held()

	for range 2 { // up, down and up again
		if _, err := p.UpTo(ctx, 10); err != nil {
			t.Fatal(err)
		}
		const history = `(SELECT json_extract(row, '$.kind') || coalesce(json_extract(row, '$.outcome'), '-') || coalesce(json_extract(row, '$.relevant_files'), '-') FROM change_items WHERE entity = 'blockers' AND row_id = `
		for _, c := range []struct{ q, want string }{
			{`SELECT group_concat(slug || kind || coalesce(outcome, '-') || (resolved_at IS NULL), ' ') FROM (SELECT * FROM blockers WHERE kind <> 'task' ORDER BY slug)`, "1.1user_question-1 1.2user_questionA: This0 1.3user_action-1 1.4user_questionDropped: not needed0 1.5user_questionClarify: what?1"},
			{`SELECT body || relevant_files FROM blockers WHERE id = 'open'`, "Why.- [Mock](https://x)"},
			{`SELECT resolved_at FROM blockers WHERE id = 'done'`, "t9"}, // when the user answered
			{`SELECT group_concat(id || coalesce(task_id, blocker_id) || coalesce(blocking_task_id, blocking_blocker_id), ' ') FROM (SELECT * FROM blocker_waits ORDER BY id)`, "w1kopen w2ldone w3actl"},
			{`SELECT group_concat(id) FROM blockers WHERE kind = 'task'`, "w4"},
			{`SELECT blocker_id FROM comments WHERE id = 'c'`, "done"},
			{`SELECT group_concat(slug) FROM (SELECT slug FROM tasks ORDER BY slug)`, "1.6,1.7"},
			{`SELECT COUNT(*) FROM artifact_tasks`, "0"},
			{`SELECT COUNT(*) FROM change_pending`, "0"},
			{`SELECT COUNT(*) FROM change_items WHERE json_extract(row, '$.kind') = 'decision' OR entity = 'artifact_tasks'`, "0"},
			{`SELECT ` + history + `'open' ORDER BY id DESC)`, "user_question-- [Mock](https://x)"},
			{`SELECT ` + history + `'done' ORDER BY id DESC)`, "user_questionA: This-"},
		} {
			if got := read(c.q); got != c.want {
				t.Errorf("%s:\ngot  %s\nwant %s", c.q, got, c.want)
			}
		}
		if got := held(); got != before {
			t.Errorf("held up: %s, before %s", got, before)
		}

		if _, err := p.DownTo(ctx, 9); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct{ q, want string }{
			{`SELECT group_concat(slug || kind || status || coalesce(comments, '-'), ' ') FROM (SELECT * FROM tasks WHERE kind = 'decision' ORDER BY slug)`, "1.1decisiontodo- 1.2decisioncompletedA: This 1.4decisionskippednot needed 1.5decisiontodoClarify: what?"},
			{`SELECT COUNT(*) FROM change_pending`, "0"},
			{`SELECT COUNT(*) FROM blockers WHERE kind = 'user_question'`, "0"},
			{`SELECT task_id FROM comments WHERE id = 'c'`, "done"},
		} {
			if got := read(c.q); got != c.want {
				t.Errorf("down: %s:\ngot  %s\nwant %s", c.q, got, c.want)
			}
		}
		if got := held(); got != before {
			t.Errorf("down, held up: %s, before %s", got, before)
		}
	}
}
