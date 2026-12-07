package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestMigrate14Keeps: migration 00014 keeps a spin-off's tasks, by ID and in its body, and a comment on a task,
// as a note in the plan's Additional Notes about that task. A reply on a question to that comment starts a thread there.
func TestMigrate14Keeps(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "gad.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test cleanup
	d := save(t, s, basic(t)).Doc
	task := d.Tasks[0]
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 13); err != nil {
		t.Fatal(err)
	}
	const at = "2026-12-01T00:00:00.000000Z"
	for _, q := range []string{
		`INSERT INTO requests (id, slug, title, kind, status, body, actor, created_at, updated_at)
		 VALUES ('01a00000-0000-7000-8000-000000000001', '1', 'Spin off', 'spin_off', 'queued', 'Keep it small.', 'user', '` + at + `', '` + at + `')`,
		`INSERT INTO request_plans (id, request_id, plan_id, plan_slug, role, created_at, updated_at)
		 VALUES ('01a00000-0000-7000-8000-000000000006', '01a00000-0000-7000-8000-000000000001', '` + d.Plan.ID + `', '` + d.Plan.Slug + `', 'source', '` + at + `', '` + at + `')`,
		`INSERT INTO request_tasks (id, request_id, task_id, task_slug, created_at, updated_at)
		 VALUES ('01a00000-0000-7000-8000-000000000002', '01a00000-0000-7000-8000-000000000001', '` + task.ID + `', '` + task.Slug + `', '` + at + `', '` + at + `')`,
		`INSERT INTO comments (id, plan_id, task_id, kind, body, actor, created_at, updated_at)
		 VALUES ('01a00000-0000-7000-8000-000000000003', '` + d.Plan.ID + `', '` + task.ID + `', 'comment', 'Watch the size.', 'user', '` + at + `', '` + at + `')`,
		// A reply on a question to the comment on the task, which becomes a note.
		`INSERT INTO blockers (id, plan_id, slug, title, kind, created_at, updated_at)
		 VALUES ('01a00000-0000-7000-8000-000000000004', '` + d.Plan.ID + `', 'B9', 'Which?', 'user_question', '` + at + `', '` + at + `')`,
		`INSERT INTO comments (id, plan_id, blocker_id, parent_id, kind, body, actor, created_at, updated_at)
		 VALUES ('01a00000-0000-7000-8000-000000000005', '` + d.Plan.ID + `', '01a00000-0000-7000-8000-000000000004', '01a00000-0000-7000-8000-000000000003', 'comment', 'Agreed.', 'agent', '` + at + `', '` + at + `')`,
	} {
		if _, err := s.DB().ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var body string
	if err := s.DB().QueryRowContext(ctx, `SELECT body FROM requests WHERE slug = '1'`).Scan(&body); err != nil || body != "Keep it small.\n\n"+SpinOffLabel+task.Slug {
		t.Errorf("spin-off body %q, %v", body, err)
	}
	// It keeps its task by ID too, for the check and carry-out, which find it by its number now.
	var tasks []SpinOffTask
	err = s.View(ctx, func(tx *Tx) error {
		r, err := tx.Request(ctx, "1")
		if err != nil {
			return err
		}
		tasks, err = tx.SpinOffTasks(ctx, r)
		return err
	})
	if err != nil || len(tasks) != 1 || tasks[0] != (SpinOffTask{ID: task.ID, AskedSlug: task.Slug, Slug: task.Slug}) {
		t.Errorf("spin-off tasks %+v, %v", tasks, err)
	}
	var parent *string
	if err := s.DB().QueryRowContext(ctx, `SELECT parent_id, body FROM comments WHERE id = '01a00000-0000-7000-8000-000000000005'`).Scan(&parent, &body); err != nil || parent != nil || body != "Agreed." {
		t.Errorf("the reply to the task's comment: parent %v, body %q, %v", parent, body, err)
	}
	got := load(t, s, d.Plan.Slug)
	found := false
	for _, n := range got.Notes {
		if n.Kind == "additional" && strings.HasPrefix(n.Title, "Comment on task "+task.Slug+" (user, 2026-12-01)") && n.Body == "Watch the size." {
			found = true
		}
	}
	if !found {
		t.Errorf("no note for the task's comment: %+v", got.Notes)
	}
	if _, err := s.Save(ctx, got); err != nil { // the next save derives the note's slug
		t.Errorf("save after the migration: %v", err)
	}
	// Down keeps the spin-off's task as it was.
	if _, err := p.DownTo(ctx, 13); err != nil {
		t.Fatal(err)
	}
	var slug string
	if err := s.DB().QueryRowContext(ctx, `SELECT task_slug FROM request_tasks WHERE task_id = ?`, task.ID).Scan(&slug); err != nil || slug != task.Slug {
		t.Errorf("after Down, the spin-off's task: %q, %v", slug, err)
	}
}
