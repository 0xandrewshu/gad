package store

import (
	"context"
	"database/sql"
	"testing"
)

// TestMigrateSections: migration 3 keeps Project Background and Agent Instructions as columns, moves the Work Log
// into its table and a task's Breakdown text into its design, moves every other piece of real text into one note
// artifact per plan under the headings it had, and drops only gad's own text. Down gives the notes back and keeps
// the note artifact, so nothing is lost.
func TestMigrateSections(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	str := func(q string) string {
		t.Helper()
		var v *string
		if err := s.DB().QueryRow(q).Scan(&v); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if v == nil {
			return "<nil>"
		}
		return *v
	}
	nl := func(s string) string { return "replace('" + s + "', '|', char(10))" }

	// Plan p has a section of every kind, in the order a plan file has them, with gad's own text mixed in. Plan q has
	// only gad's own text. Tasks 1.1 and 1.2 have Breakdown entries and no design; 1.1's heading is its title, as gad
	// writes it, and 1.2's says something else.
	exec(`INSERT INTO plans (id, slug, title, created_at, updated_at) VALUES
		('p', 'p', 'P', '2026-01-05', 'now'), ('q', 'q', 'Q', '2026-01-06', 'now')`)
	exec(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at) VALUES ('ph', 'p', '1', 'One', 'now', 'now')`)
	exec(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, status, priority, created_at, updated_at)
		VALUES ('t11', 'p', 'ph', '1.1', 'T', 'todo', 'high', 'now', 'now'), ('t12', 'p', 'ph', '1.2', 'U', 'todo', 'high', 'now', 'now')`)
	exec(`INSERT INTO notes (id, plan_id, task_id, slug, title, kind, body, rank, created_at, updated_at) VALUES
		('h', 'p', NULL, 'header_1', '', 'header', ` + nl(`- **Created**: 2026-01-05|- **Origin**:|- **Related Plans**:|- **Inspiration**: a paper`) + `, 'V', 'now', 'now'),
		('s1', 'p', NULL, 'section_1', 'Task Update Workflow', 'section', '', 'P', 'now', 'now'),
		('w', 'p', NULL, 'workflow_1', '', 'workflow', 'Never push.', 'V', 'now', 'now'),
		('s2', 'p', NULL, 'section_2', 'Agent Instructions', 'section', '', 'Q', 'now', 'now'),
		('i', 'p', NULL, 'instructions_1', '', 'instructions', 'Ask before spending.', 'V', 'now', 'now'),
		('s3', 'p', NULL, 'section_3', 'Task List', 'section', '', 'R', 'now', 'now'),
		('tl', 'p', NULL, 'task_list_intro_1', '', 'task_list_intro', 'Phase 2 runs first.', 'V', 'now', 'now'),
		('s4', 'p', NULL, 'section_4', 'Project Background', 'section', '', 'S', 'now', 'now'),
		('b1', 'p', NULL, 'background_1', '', 'background', '- one', 'V', 'now', 'now'),
		('b2', 'p', NULL, 'background_2', '', 'background', '- two', 'W', 'now', 'now'),
		('s5', 'p', NULL, 'section_5', 'Task Breakdown', 'section', '', 'T', 'now', 'now'),
		('d1', 'p', NULL, 'breakdown_1', '', 'breakdown', 'Implementation design doc, one entry per task (or per phase). For each, capture:', 'U', 'now', 'now'),
		('d2', 'p', NULL, 'breakdown_2', 'Phase 1', 'breakdown', 'Shared design.', 'V', 'now', 'now'),
		('d3', 'p', 't11', 'breakdown_task_1.1', 'Task 1.1 — T', 'breakdown', 'Cache it.', 'W', 'now', 'now'),
		('d4', 'p', 't12', 'breakdown_task_1.2', 'Task 1.2 — Short name', 'breakdown', 'Index it.', 'X', 'now', 'now'),
		('s6', 'p', NULL, 'section_6', 'Risks', 'section', 'It may be slow.', 'U', 'now', 'now'),
		('s7', 'p', NULL, 'section_7', 'Work Log', 'section', '', 'X', 'now', 'now'),
		('l0', 'p', NULL, 'log_1', '', 'log', 'Task-keyed log. Append an entry each time a task''s status changes.', 'U', 'now', 'now'),
		('l1', 'p', 't11', 'log_task_1.1', 'Task 1.1', 'log', '- did it', 'V', 'now', 'now'),
		('s8', 'p', NULL, 'section_8', 'Future to-dos', 'section', '', 'Y', 'now', 'now'),
		('f', 'p', NULL, 'todos_1', '', 'todos', ` + nl(`When the user tells you to save a task for later (not in scope of this plan), add it here|as a checklist item.||- later`) + `, 'V', 'now', 'now'),
		('qh', 'q', NULL, 'header_1', '', 'header', ` + nl(`- **Created**: 2026-01-06|- **Origin**:|- **Related Plans**:`) + `, 'V', 'now', 'now'),
		('qs', 'q', NULL, 'section_1', 'Future to-dos', 'section', '', 'V', 'now', 'now'),
		('qf', 'q', NULL, 'todos_1', '', 'todos', 'When the user tells you to save a task for later (not in scope of this plan), add it here as a checklist item.', 'V', 'now', 'now'),
		('qc', 'q', NULL, 'section_2', 'Blockers" and "## Links" appendices; nothing was converted.', 'section', 'Add them at the end of the plan, then run convert again.', 'W', 'now', 'now')`)
	exec(`DELETE FROM change_pending`)

	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if got := str(`SELECT background FROM plans WHERE id = 'p'`); got != "- one\n- two" {
		t.Errorf("background %q", got)
	}
	if got := str(`SELECT instructions FROM plans WHERE id = 'p'`); got != "Ask before spending." {
		t.Errorf("instructions %q", got)
	}
	if got := str(`SELECT group_concat(id || ':' || coalesce(task_id, '') || ':' || body) FROM work_log`); got != "l1:t11:- did it" {
		t.Errorf("work_log %q; want 1.1's entry alone, without gad's intro", got)
	}
	if got := str(`SELECT group_concat(design, '|') FROM tasks WHERE plan_id = 'p'`); got != "Cache it.|Index it." {
		t.Errorf("1.1's and 1.2's designs %q", got)
	}
	want := "- **Inspiration**: a paper\n\n## Task Update Workflow\n\nNever push.\n\n## Task List\n\nPhase 2 runs first.\n\n" +
		"## Task Breakdown\n\n### Phase 1\n\nShared design.\n\n### Task 1.2 — Short name\n\n## Risks\n\nIt may be slow.\n\n## Future to-dos\n\n- later"
	if got := str(`SELECT slug || ' ' || title || ' ' || kind || ' ' || target || ' ' || text FROM artifacts WHERE plan_id = 'p'`); got !=
		"note-1 Sections moved from the plan note notes/p-sections.md "+want {
		t.Errorf("p's note:\n%s\nwant its text:\n%s", got, want)
	}
	if got := str(`SELECT count(*) FROM artifacts WHERE plan_id = 'q'`); got != "0" {
		t.Errorf("q, with only gad's text, got %s artifacts", got)
	}
	if got := str(`SELECT count(*) FROM sqlite_master WHERE name = 'notes'`); got != "0" {
		t.Error("the notes table is still there")
	}
	if got := str(`SELECT count(*) FROM change_pending`); got != "0" {
		t.Errorf("the migration left %s rows of history", got)
	}

	// History: a section edit records that section alone, a priority change the plan's row without its text.
	exec(`UPDATE plans SET background = 'new' WHERE id = 'p'`)
	exec(`UPDATE plans SET priority = 'high' WHERE id = 'p'`)
	if got := str(`SELECT group_concat(entity || ' ' || row_id || ' ' || coalesce(json_extract(row, '$.body'), '-'), '; ') FROM change_pending`); got !=
		"plan_sections p/background new; plans p -" {
		t.Errorf("history %q", got)
	}
	exec(`DELETE FROM change_pending`)

	// Down: the sections and the Work Log come back as notes, and the note artifact stays.
	if _, err := p.DownTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if got := str(`SELECT group_concat(kind || '=' || replace(body, char(10), '|'), '; ') FROM (SELECT kind, body FROM notes WHERE plan_id = 'p' ORDER BY kind)`); got !=
		"background=new; header=- **Created**: 2026-01-05|- **Origin**:|- **Related Plans**:; instructions=Ask before spending.; log=- did it" {
		t.Errorf("after Down, p's notes: %s", got)
	}
	if got := str(`SELECT count(*) FROM artifacts WHERE plan_id = 'p' AND title = 'Sections moved from the plan'`); got != "1" {
		t.Errorf("after Down, %s note artifacts; want it kept", got)
	}
}

// TestMigrateSectionsHistory: on a database with history, migration 3 records what it moved as one baseline change:
// each note deleted, each section and Work Log entry created, each changed plan and task updated, one item per row.
func TestMigrateSectionsHistory(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	str := func(q string) string {
		t.Helper()
		var v sql.NullString
		if err := s.DB().QueryRow(q).Scan(&v); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return v.String
	}
	exec(`INSERT INTO plans (id, slug, title, updated_at) VALUES ('p', 'p', 'P', 'now')`)
	exec(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at) VALUES ('ph', 'p', '1', 'One', 'now', 'now')`)
	exec(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, status, priority, created_at, updated_at)
		VALUES ('t11', 'p', 'ph', '1.1', 'T', 'todo', 'high', 'now', 'now')`)
	exec(`INSERT INTO notes (id, plan_id, task_id, slug, title, kind, body, rank, created_at, updated_at) VALUES
		('b', 'p', NULL, 'background_1', '', 'background', 'Why.', 'V', 'now', 'now'),
		('d', 'p', 't11', 'breakdown_task_1.1', 'Task 1.1 — T', 'breakdown', 'Cache it.', 'V', 'now', 'now'),
		('l', 'p', 't11', 'log_task_1.1', 'Task 1.1', 'log', '- did it', 'V', 'now', 'now')`)
	exec(`INSERT INTO changes (id, actor, command, created_at) VALUES ('01a00000-0000-7000-8000-000000000001', 'gad', 'baseline', 'then')`)
	exec(`DELETE FROM change_pending`)

	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if got := str(`SELECT group_concat(actor || ' ' || command) FROM changes WHERE id > '01a00000-0000-7000-8000-000000000001'`); got != "gad baseline" {
		t.Fatalf("changes after Up: %q; want one baseline", got)
	}
	if got := str(`SELECT group_concat(entity || ' ' || row_id || ' ' || op, '; ') FROM (
		SELECT entity, row_id, op FROM change_items ORDER BY entity, row_id)`); got !=
		"notes b delete; notes d delete; notes l delete; plan_sections p/background update; tasks t11 update; work_log l create" {
		t.Errorf("items: %s", got)
	}
	if got := str(`SELECT count(*) FROM change_items i JOIN changes c ON c.id = i.change_id WHERE substr(i.id, 1, 18) <> substr(c.id, 1, 18)`); got != "0" {
		t.Errorf("%s items don't sort with their change", got)
	}
	if got := str(`SELECT count(*) FROM change_pending`); got != "0" {
		t.Errorf("the migration left %s rows of history pending", got)
	}
}
