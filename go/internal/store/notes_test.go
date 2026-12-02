package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"gad/internal/plan"
)

func notesBodies(d plan.Document, kind plan.NoteKind) []string {
	var out []string
	for _, n := range d.Notes {
		if n.Kind == kind {
			out = append(out, n.Body)
		}
	}
	return out
}

func ranks(t *testing.T, s *Store) map[string]string {
	t.Helper()
	rows, err := s.DB().Query(`SELECT id, rank FROM notes UNION ALL SELECT id, rank FROM tasks WHERE rank IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // test cleanup after reads
	m := map[string]string{}
	for rows.Next() {
		var id string
		var r sql.NullString
		if err := rows.Scan(&id, &r); err != nil {
			t.Fatal(err)
		}
		m[id] = r.String
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestNotesAndTodosKeepOrder saves notes and to-dos, moves one, and checks the order comes back
// and only the moved row's rank changed, with no updated_at moving.
// logIntro is the Work Log intro basic.json carries.
const logIntro = "Task-keyed log. Append an entry each time a task's status changes."

func TestNotesAndTodosKeepOrder(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	d := basic(t)
	for i, b := range []string{"- one", "- two", "- three", "- four"} {
		d.Notes = append(d.Notes, plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, Slug: fmt.Sprintf("log-%d", i+2), Kind: plan.NoteLog, Body: b}) // log-1 is the section's opening text
	}
	for i, title := range []string{"a", "b", "c"} {
		d.Tasks = append(d.Tasks, plan.Task{
			ID: plan.NewID(), PlanID: d.Plan.ID, Slug: fmt.Sprintf("todo-%d", i+1), Title: title,
			Kind: plan.KindTodo, Status: plan.StatusTodo, Priority: plan.PriorityMedium,
		})
	}
	stored := save(t, s, d).Doc
	if got := notesBodies(stored, plan.NoteLog); !slices.Equal(got, []string{logIntro, "- one", "- two", "- three", "- four"}) {
		t.Fatalf("log order %q", got)
	}
	before := ranks(t, s)
	stamp := updatedAt(t, s, "notes", stored.Notes[len(stored.Notes)-1].ID)

	// Move "four" to the front, and the last to-do to the front.
	moved := clone(stored)
	var logs, other []plan.Note
	for _, n := range moved.Notes {
		if n.Kind == plan.NoteLog {
			logs = append(logs, n)
		} else {
			other = append(other, n)
		}
	}
	logs = append([]plan.Note{logs[0], logs[4]}, logs[1:4]...) // the intro stays first
	moved.Notes = append(other, logs...)
	k := len(moved.Tasks) - 1
	moved.Tasks = append(moved.Tasks[:k-2], moved.Tasks[k], moved.Tasks[k-2], moved.Tasks[k-1])
	var res SaveResult
	err := s.Update(ctx, func(tx *Tx) (err error) { res, err = tx.SaveByID(ctx, moved); return err })
	if err != nil {
		t.Fatal(err)
	}
	if got := notesBodies(res.Doc, plan.NoteLog); !slices.Equal(got, []string{logIntro, "- four", "- one", "- two", "- three"}) {
		t.Fatalf("log order after move %q", got)
	}
	var todos []string
	for _, tk := range res.Doc.Tasks {
		if tk.Kind == plan.KindTodo {
			todos = append(todos, tk.Title)
		}
	}
	if !slices.Equal(todos, []string{"c", "a", "b"}) {
		t.Fatalf("todo order after move %q", todos)
	}
	after := ranks(t, s)
	changed := 0
	for id, r := range before {
		if after[id] != r {
			changed++
		}
	}
	if changed != 2 {
		t.Errorf("%d ranks changed, want 2 (the moved note and the moved to-do)", changed)
	}
	if got := updatedAt(t, s, "notes", logs[0].ID); got != stamp {
		t.Errorf("moving a note changed its updated_at: %s -> %s", stamp, got)
	}
}

// TestNoteSlugsDerived: the slugs a document gives its notes are ignored; every note's slug is
// derived from its kind and task, or its place among its kind's notes without a task.
func TestNoteSlugsDerived(t *testing.T) {
	s, _ := openTemp(t)
	d := basic(t)
	stored := save(t, s, d).Doc
	n := len(stored.Notes)
	again := clone(stored)
	for i := range again.Notes {
		if again.Notes[i].Slug == "breakdown_1" {
			again.Notes[i].Slug = "breakdown-7" // ignored: the stored note keeps breakdown_1
		}
	}
	// A new note given a stored note's slug, about no stored task.
	again.Notes = append(again.Notes, plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, Slug: "breakdown_1", Kind: plan.NoteBreakdown, Title: "Task 9.9 — later"})
	got := save(t, s, again).Doc
	if len(got.Notes) != n+1 {
		t.Fatalf("%d notes", len(got.Notes))
	}
	slugs := map[string]int{}
	for _, x := range got.Notes {
		slugs[x.Slug]++
	}
	if slugs["breakdown_1"] != 1 || slugs["breakdown_6"] != 1 || slugs["breakdown_task_1.1"] != 1 || slugs["breakdown-7"] != 0 {
		t.Errorf("slugs %v", slugs)
	}
}
