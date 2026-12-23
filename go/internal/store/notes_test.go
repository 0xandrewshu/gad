package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"gad/internal/mdplan"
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
	rows, err := s.DB().Query(`SELECT id, rank FROM work_log UNION ALL SELECT id, rank FROM tasks WHERE rank IS NOT NULL`)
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
func TestNotesAndTodosKeepOrder(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	d := basic(t)
	for i, b := range []string{"- one", "- two", "- three", "- four"} {
		d.Notes = append(d.Notes, plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, Slug: fmt.Sprintf("log-%d", i+1), Kind: plan.NoteLog, Body: b})
	}
	for i, title := range []string{"a", "b", "c"} {
		d.Tasks = append(d.Tasks, plan.Task{
			ID: plan.NewID(), PlanID: d.Plan.ID, Slug: fmt.Sprintf("todo-%d", i+1), Title: title,
			Kind: plan.KindTodo, Status: plan.StatusTodo, Priority: plan.PriorityMedium,
		})
	}
	stored := save(t, s, d).Doc
	if got := notesBodies(stored, plan.NoteLog); !slices.Equal(got, []string{"- one", "- two", "- three", "- four"}) {
		t.Fatalf("log order %q", got)
	}
	before := ranks(t, s)
	stamp := updatedAt(t, s, "work_log", stored.Notes[len(stored.Notes)-1].ID)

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
	logs = append([]plan.Note{logs[3]}, logs[:3]...)
	moved.Notes = append(other, logs...)
	k := len(moved.Tasks) - 1
	moved.Tasks = append(moved.Tasks[:k-2], moved.Tasks[k], moved.Tasks[k-2], moved.Tasks[k-1])
	var res SaveResult
	err := s.Update(ctx, func(tx *Tx) (err error) { res, err = tx.SaveByID(ctx, moved); return err })
	if err != nil {
		t.Fatal(err)
	}
	if got := notesBodies(res.Doc, plan.NoteLog); !slices.Equal(got, []string{"- four", "- one", "- two", "- three"}) {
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
	if got := updatedAt(t, s, "work_log", logs[0].ID); got != stamp {
		t.Errorf("moving a note changed its updated_at: %s -> %s", stamp, got)
	}
}

// TestNoteSlugsDerived: the slugs a document gives its Work Log entries are ignored; every entry's slug is derived
// from its task, or its place among the entries without a task.
func TestNoteSlugsDerived(t *testing.T) {
	s, _ := openTemp(t)
	d := basic(t)
	d.Notes = append(d.Notes,
		plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, Slug: "log-9", Kind: plan.NoteLog, Body: "- one"},
		plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(task(d, "1.1").ID), Kind: plan.NoteLog, Title: "Task 1.1", Body: "- did it"})
	stored := save(t, s, d).Doc
	again := clone(stored)
	for i := range again.Notes {
		if again.Notes[i].Slug == "log_1" {
			again.Notes[i].Slug = "log-7" // ignored: the stored entry keeps log_1
		}
	}
	// A new entry given a stored entry's slug, about no task.
	again.Notes = append(again.Notes, plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, Slug: "log_1", Kind: plan.NoteLog, Body: "- two"})
	got := save(t, s, again).Doc
	slugs := map[string]int{}
	for _, x := range got.Notes {
		slugs[x.Slug]++
	}
	if slugs["log_1"] != 1 || slugs["log_2"] != 1 || slugs["log_task_1.1"] != 1 || slugs["log-7"] != 0 || slugs["background"] != 1 {
		t.Errorf("slugs %v", slugs)
	}
}

// TestSectionsReadBack: Project Background and Agent Instructions are stored as one text each, and a render of the plan
// read back and saved changes nothing, though reading it back splits each section into notes.
func TestSectionsReadBack(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	d := basic(t)
	d.Notes = []plan.Note{
		{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.NoteInstructions, Body: "Ask before spending."},
		{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.NoteBackground, Body: "Why."},
		{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.NoteBackground, Body: "- one"},
		{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.NoteBackground, Body: "- two"},
		{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.NoteBackground, Title: "Sub", Body: "More."},
	}
	stored := save(t, s, d).Doc
	var bg, in string
	if err := s.DB().QueryRow(`SELECT background, instructions FROM plans`).Scan(&bg, &in); err != nil {
		t.Fatal(err)
	}
	if bg != "Why.\n\n- one\n- two\n\n### Sub\n\nMore." || in != "Ask before spending." {
		t.Errorf("stored background %q, instructions %q", bg, in)
	}
	want := []plan.Note{
		{ID: plan.SectionNoteID(d.Plan.ID, plan.NoteInstructions), PlanID: d.Plan.ID, Slug: "instructions", Kind: plan.NoteInstructions, Body: in},
		{ID: plan.SectionNoteID(d.Plan.ID, plan.NoteBackground), PlanID: d.Plan.ID, Slug: "background", Kind: plan.NoteBackground, Body: bg},
	}
	if !slices.Equal(stored.Notes, want) {
		t.Errorf("loaded notes %+v\nwant %+v", stored.Notes, want)
	}
	md := mdplan.Render(stored)
	back, _, err := mdplan.Parse(md, d.Plan.Slug, plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Notes) < 3 {
		t.Fatalf("read back as %d notes; the test wants the background split", len(back.Notes))
	}
	var res SaveResult
	if err := s.Update(ctx, func(tx *Tx) (err error) { res, err = tx.SaveByID(ctx, back); return err }); err != nil {
		t.Fatal(err)
	}
	if res.Changed {
		t.Errorf("saving the render changed the plan:\n%s", md)
	}
}

// TestUnkeptTextRefused: a save with text a plan no longer keeps is refused, naming where it is, and nothing is saved.
func TestUnkeptTextRefused(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	d := basic(t)
	d.Notes = append(d.Notes,
		plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.NoteSection, Title: "Risks", Body: "It may be slow."},
		plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.NoteHeader, Body: "- **Inspiration**: a paper"},
		plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.NoteBreakdown, Title: "Phase 1", Body: "Shared design."})
	err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Save(ctx, d); return err })
	if err == nil {
		t.Fatal("saved")
	}
	for _, want := range []string{"## Risks", `the lines under the objective, "- **Inspiration**: a paper"`, "### Phase 1 in ## Task Breakdown", "note artifact"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q doesn't say %q", err, want)
		}
	}
	if _, err := s.Load(ctx, d.Plan.Slug); err == nil {
		t.Error("the plan was stored")
	}
}
