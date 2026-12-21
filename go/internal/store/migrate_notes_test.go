package store

import (
	"context"
	"regexp"
	"testing"

	"gad/internal/plan"
)

// TestMigrateAdditionalNotes: migration 2 moves each plan's Additional Notes into one note artifact, numbered after
// the plan's notes so far (deleted ones included), tied to the tasks the notes named, and Down puts the text back.
func TestMigrateAdditionalNotes(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Plan p has notes in the section: one titled and tied to 1.1, others without a title before and after it in rank
	// order (they render first), two of them list items (one newline between them), an artifact
	// note-1 and a deleted note-2 in its history. Plan q has only an empty section. Plan r has none.
	exec(`INSERT INTO plans (id, slug, title, updated_at) VALUES
		('01a20000-0000-7000-8000-000000000001', 'p', 'P', 'now'),
		('01a20000-0000-7000-8000-000000000002', 'q', 'Q', 'now'),
		('01a20000-0000-7000-8000-000000000003', 'r', 'R', 'now')`)
	exec(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at)
		VALUES ('ph', '01a20000-0000-7000-8000-000000000001', '1', 'One', 'now', 'now')`)
	exec(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, status, priority, created_at, updated_at)
		VALUES ('t11', '01a20000-0000-7000-8000-000000000001', 'ph', '1.1', 'T', 'todo', 'high', 'now', 'now')`)
	exec(`INSERT INTO notes (id, plan_id, task_id, slug, title, kind, body, rank, created_at, updated_at) VALUES
		('n1', '01a20000-0000-7000-8000-000000000001', NULL, 'section_1', 'Additional Notes', 'section', '', 'V', 'now', 'now'),
		('n2', '01a20000-0000-7000-8000-000000000001', 't11', 'additional_2', 'Why the cache', 'additional', 'Because it was slow.' || char(10), 'W', 'now', 'now'),
		('n3', '01a20000-0000-7000-8000-000000000001', NULL, 'additional_1', '', 'additional', 'First, a finding.', 'U', 'now', 'now'),
		('n4', '01a20000-0000-7000-8000-000000000001', NULL, 'background_1', '', 'background', 'Context.', 'V', 'now', 'now'),
		('n7', '01a20000-0000-7000-8000-000000000001', NULL, 'additional_3', '', 'additional', '- one', 'X', 'now', 'now'),
		('n8', '01a20000-0000-7000-8000-000000000001', NULL, 'additional_4', '', 'additional', ' 2) two' || char(10) || '   more', 'Y', 'now', 'now'),
		('n5', '01a20000-0000-7000-8000-000000000002', NULL, 'section_1', 'Additional Notes', 'section', '', 'V', 'now', 'now'),
		('n6', '01a20000-0000-7000-8000-000000000002', NULL, 'additional_1', '', 'additional', '', 'V', 'now', 'now')`)
	exec(`INSERT INTO artifacts (id, plan_id, slug, title, kind, target, created_at, updated_at)
		VALUES ('a1', '01a20000-0000-7000-8000-000000000001', 'note-1', 'Old', 'note', 'notes/p-old.md', 'now', 'now')`)
	exec(`INSERT INTO changes (id, actor, command, created_at) VALUES ('c1', 'unknown', 'artifacts delete', 'now')`)
	exec(`INSERT INTO change_items (id, change_id, plan_id, entity, row_id, op, row, created_at)
		VALUES ('ci1', 'c1', '01a20000-0000-7000-8000-000000000001', 'artifacts', 'a2', 'delete', '{"slug": "note-2"}', 'now')`)
	exec(`DELETE FROM change_pending`)

	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	type art struct{ id, slug, title, kind, target, text string }
	arts := func(plan string) []art {
		t.Helper()
		rows, err := s.DB().Query(`SELECT id, slug, title, kind, target, coalesce(text, '') FROM artifacts WHERE plan_id = ? ORDER BY slug`, plan)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close() //nolint:errcheck // read-only
		var out []art
		for rows.Next() {
			var a art
			if err := rows.Scan(&a.id, &a.slug, &a.title, &a.kind, &a.target, &a.text); err != nil {
				t.Fatal(err)
			}
			out = append(out, a)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	count := func(q string) int {
		t.Helper()
		var n int
		if err := s.DB().QueryRow(q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}

	got := arts("01a20000-0000-7000-8000-000000000001")
	if len(got) != 2 {
		t.Fatalf("plan p's artifacts: %+v; want note-1 and the moved notes", got)
	}
	moved := got[1]
	want := "First, a finding.\n\n- one\n 2) two\n   more\n\n### Why the cache\n\nBecause it was slow."
	if moved.slug != "note-3" || moved.kind != "note" || moved.title != "Additional Notes (moved from the plan)" ||
		moved.target != "notes/p-notes-additional.md" || moved.text != want {
		t.Errorf("moved: %+v; want note-3, the notes in rank order, text %q", moved, want)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(moved.id) {
		t.Errorf("moved artifact's ID %q isn't a UUIDv7", moved.id)
	}
	if n := count(`SELECT count(*) FROM artifact_tasks WHERE artifact_id = '` + moved.id + `' AND task_id = 't11'`); n != 1 {
		t.Errorf("ties to 1.1: %d; want 1", n)
	}
	if n := count(`SELECT count(*) FROM notes WHERE kind = 'additional' OR title = 'Additional Notes'`); n != 0 {
		t.Errorf("%d Additional Notes notes left; want none", n)
	}
	if n := count(`SELECT count(*) FROM notes WHERE id = 'n4'`); n != 1 {
		t.Error("another section's note went too")
	}
	if a := arts("01a20000-0000-7000-8000-000000000002"); len(a) != 0 {
		t.Errorf("plan q, whose section was empty, got %+v", a)
	}
	if a := arts("01a20000-0000-7000-8000-000000000003"); len(a) != 0 {
		t.Errorf("plan r, with no section, got %+v", a)
	}
	// History has the move, for the next write to record as a change made outside gad.
	if n := count(`SELECT count(*) FROM change_pending WHERE entity = 'artifacts' AND op = 'create'`); n != 1 {
		t.Errorf("pending history of the new artifact: %d rows; want 1", n)
	}
	doc, err := s.LoadByID(ctx, "01a20000-0000-7000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range doc.Notes {
		if n.Kind == plan.NoteAdditional {
			t.Errorf("loaded plan still has %+v", n)
		}
	}

	// Down puts the text back as one entry, about the artifact's one task, and Up moves it again.
	if _, err := p.DownTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	var body, task string
	if err := s.DB().QueryRow(`SELECT body, coalesce(task_id, '') FROM notes WHERE kind = 'additional' AND plan_id = '01a20000-0000-7000-8000-000000000001'`).Scan(&body, &task); err != nil || body != want || task != "t11" {
		t.Errorf("after Down: %q about %q, %v; want %q about t11", body, task, err, want)
	}
	if n := count(`SELECT count(*) FROM artifacts WHERE title = 'Additional Notes (moved from the plan)'`); n != 0 {
		t.Errorf("after Down: %d moved artifacts left", n)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if got := arts("01a20000-0000-7000-8000-000000000001"); len(got) != 2 || got[1].text != want || got[1].slug != "note-4" {
		t.Errorf("after Down and Up: %+v; want the same text, as note-4 (note-3 was used)", got)
	} else if n := count(`SELECT count(*) FROM artifact_tasks WHERE artifact_id = '` + got[1].id + `' AND task_id = 't11'`); n != 1 {
		t.Errorf("after Down and Up, ties to 1.1: %d; want 1", n)
	}
}
