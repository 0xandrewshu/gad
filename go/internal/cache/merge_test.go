package cache

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

// fixture is a small stored plan: one phase, two tasks, a todo and a log note on task 1.1.
func fixture() plan.Document {
	id := plan.SeqIDs()
	p := id()
	ph := id()
	t1, t2, todo, n1 := id(), id(), id(), id()
	return plan.Document{
		Plan:   plan.Plan{ID: p, Slug: "x", Title: "X"},
		Phases: []plan.Phase{{ID: ph, PlanID: p, Slug: "1", Title: "One"}},
		Tasks: []plan.Task{
			{ID: t1, PlanID: p, PhaseID: plan.NullID(ph), Slug: "1.1", Title: "A", Kind: plan.KindTask, Status: plan.StatusTodo, Priority: plan.PriorityHigh},
			{ID: t2, PlanID: p, PhaseID: plan.NullID(ph), Slug: "1.2", Title: "B", Kind: plan.KindTask, Status: plan.StatusTodo, Priority: plan.PriorityLow},
			{ID: todo, PlanID: p, Slug: "todo-1", Title: "Later", Kind: plan.KindTodo, Status: plan.StatusTodo, Priority: plan.PriorityMedium},
		},
		Notes: []plan.Note{{ID: n1, PlanID: p, TaskID: plan.NullID(t1), Slug: "log-1", Kind: plan.NoteLog, Body: "- **1.1** started"}},
	}
}

func encode(t *testing.T, d plan.Document) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := plan.Encode(&b, d); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// edit changes a document's JSON with fn, working on generic maps.
func edit(t *testing.T, d plan.Document, fn func(m map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(encode(t, d), &m); err != nil {
		t.Fatal(err)
	}
	fn(m)
	b, _ := json.Marshal(m)
	return b
}

func list(m map[string]any, key string) []any { return m[key].([]any) }

func at(m map[string]any, key string, i int) map[string]any { return list(m, key)[i].(map[string]any) }

func merge(t *testing.T, cache []byte, base, stored plan.Document) Result {
	t.Helper()
	r, err := Merge(cache, &base, &stored, plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestNoEditsIsStored(t *testing.T) {
	base := fixture()
	stored := fixture()
	stored.Tasks[1].Title = "B changed in SQLite"
	r := merge(t, encode(t, base), base, stored)
	if len(r.Conflicts) > 0 || !bytes.Equal(encode(t, r.Doc), encode(t, stored)) {
		t.Fatalf("got %s, conflicts %v", encode(t, r.Doc), r.Conflicts)
	}
}

func TestFieldsMergeThreeWays(t *testing.T) {
	base := fixture()
	stored := fixture()
	stored.Tasks[0].Title = "A in SQLite"           // SQLite changed the title...
	cache := edit(t, base, func(m map[string]any) { // ...the agent the status, and B's priority
		at(m, "tasks", 0)["status"] = "completed"
		at(m, "tasks", 1)["priority"] = "high"
	})
	r := merge(t, cache, base, stored)
	if len(r.Conflicts) > 0 {
		t.Fatal(r.Conflicts)
	}
	a, b := r.Doc.Tasks[0], r.Doc.Tasks[1]
	if a.Title != "A in SQLite" || a.Status != plan.StatusCompleted || b.Priority != plan.PriorityHigh {
		t.Errorf("got %+v, %+v", a, b)
	}
}

func TestSameFieldBothSidesIsConflict(t *testing.T) {
	base := fixture()
	stored := fixture()
	stored.Tasks[0].Title = "theirs"
	stored.Tasks[1].Title = "same"
	cache := edit(t, base, func(m map[string]any) {
		at(m, "tasks", 0)["title"] = "mine"
		at(m, "tasks", 1)["title"] = "same" // both made the same change: not a conflict
		at(m, "tasks", 2)["status"] = "completed"
	})
	r := merge(t, cache, base, stored)
	if len(r.Conflicts) != 1 || r.Conflicts[0].Field != "title" || !strings.Contains(r.Conflicts[0].String(), `yours "mine", stored "theirs"`) {
		t.Fatalf("conflicts %v", r.Conflicts)
	}
	// With no side to settle it, nothing is merged; the same merge again refuses again.
	if len(r.Doc.Tasks) != 0 {
		t.Errorf("merged a document despite the conflict: %+v", r.Doc.Tasks)
	}
	if again := merge(t, cache, base, stored); len(again.Conflicts) != 1 {
		t.Errorf("second merge: %v", again.Conflicts)
	}
}

func TestMissingItemRefused(t *testing.T) {
	base := fixture()
	cache := edit(t, base, func(m map[string]any) { m["notes"] = []any{} })
	_, err := Merge(cache, &base, &base, plan.NewID)
	var pe *ProblemError
	if !errors.As(err, &pe) || !strings.Contains(err.Error(), "leaves out 1 stored item(s): "+base.Notes[0].ID) {
		t.Fatalf("got %v", err)
	}
}

func TestDeletedMarker(t *testing.T) {
	base := fixture()
	cache := edit(t, base, func(m map[string]any) { at(m, "tasks", 1)["deleted"] = true })
	r := merge(t, cache, base, base)
	if len(r.Doc.Tasks) != 2 || r.Doc.Tasks[1].Kind != plan.KindTodo {
		t.Fatalf("tasks %+v", r.Doc.Tasks)
	}
	// Deleted in the draft but changed in SQLite: a conflict.
	stored := fixture()
	stored.Tasks[1].Title = "changed"
	if r := merge(t, cache, base, stored); len(r.Conflicts) != 1 || r.Conflicts[0].Field != "" {
		t.Fatalf("conflicts %v", r.Conflicts)
	}
}

func TestNewItemsBySlug(t *testing.T) {
	base := fixture()
	cache := edit(t, base, func(m map[string]any) {
		m["tasks"] = append(list(m, "tasks"),
			map[string]any{"phase_id": "1", "title": "New task"},
			map[string]any{"kind": "todo", "title": "New todo"})
		m["notes"] = append(list(m, "notes"), map[string]any{"kind": "log", "task_id": "1.2", "body": "- **1.2** begun"})
	})
	r := merge(t, cache, base, base)
	if len(r.Conflicts) > 0 {
		t.Fatal(r.Conflicts)
	}
	nt, todo, note := r.Doc.Tasks[3], r.Doc.Tasks[4], r.Doc.Notes[1]
	if nt.Slug != "1.3" || string(nt.PhaseID) != base.Phases[0].ID || !plan.ValidID(nt.ID) {
		t.Errorf("new task %+v", nt)
	}
	if todo.Slug != "todo-2" || todo.PhaseID != "" || todo.Priority != plan.PriorityMedium {
		t.Errorf("new todo %+v", todo)
	}
	if string(note.TaskID) != base.Tasks[1].ID || note.Slug != "" /* the store derives it */ {
		t.Errorf("new note %+v", note)
	}
}

func TestStoredAdditionsKept(t *testing.T) {
	base := fixture()
	stored := fixture()
	extra := plan.Note{ID: plan.NewID(), PlanID: base.Plan.ID, Slug: "log-2", Kind: plan.NoteLog, Body: "- added elsewhere"}
	stored.Notes = append(stored.Notes, extra)
	r := merge(t, encode(t, base), base, stored)
	if len(r.Doc.Notes) != 2 || r.Doc.Notes[1].ID != extra.ID {
		t.Fatalf("notes %+v", r.Doc.Notes)
	}
}

func TestUnknownFieldAndForeignID(t *testing.T) {
	base := fixture()
	cache := edit(t, base, func(m map[string]any) {
		at(m, "tasks", 0)["stauts"] = "completed"
		at(m, "phases", 0)["plan_id"] = plan.NewID()
	})
	_, err := Merge(cache, &base, &base, plan.NewID)
	if err == nil || !strings.Contains(err.Error(), `tasks[0] (`+base.Tasks[0].ID+`): unknown field "stauts"`) ||
		!strings.Contains(err.Error(), "is not the plan's id") {
		t.Fatalf("got %v", err)
	}
}

func TestCreateWithoutBase(t *testing.T) {
	cache := []byte(`{"plan": {"slug": "new", "title": "New"}, "phases": [{"slug": "1", "title": "One"}],
		"tasks": [{"phase_id": "1", "title": "First"}], "notes": [{"kind": "background", "body": "Why."}]}`)
	r, err := Merge(cache, nil, nil, plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Doc.Plan.Slug != "new" || len(r.Doc.Tasks) != 1 || r.Doc.Tasks[0].Slug != "1.1" || r.Doc.Notes[0].Slug != "" {
		t.Fatalf("got %s", encode(t, r.Doc))
	}
}

func sp(s string) *string { return &s }

// Task Breakdown fields merge one by one, like any task field, and a field left out of the JSON
// (as an empty one is) reads as null on every side.
func TestBreakdownFieldsMerge(t *testing.T) {
	base := fixture()
	base.Tasks[0].Design, base.Tasks[0].Verification = sp("Design 0"), sp("Verify 0")

	// Different fields: the agent's Design and SQLite's Verification both land; a field nobody
	// set stays left out.
	stored := fixture()
	stored.Tasks[0].Design, stored.Tasks[0].Verification = sp("Design 0"), sp("Verify in SQLite")
	cache := edit(t, base, func(m map[string]any) { at(m, "tasks", 0)["design"] = "Design by agent" })
	r := merge(t, cache, base, stored)
	got := r.Doc.Tasks[0]
	if len(r.Conflicts) > 0 || *got.Design != "Design by agent" || *got.Verification != "Verify in SQLite" || got.Unknowns != nil {
		t.Errorf("different fields: %+v, conflicts %v", got, r.Conflicts)
	}

	// The same field on both sides: a conflict naming it, with both values.
	cache = edit(t, base, func(m map[string]any) { at(m, "tasks", 0)["verification"] = "Verify by agent" })
	r = merge(t, cache, base, stored)
	if len(r.Conflicts) != 1 || r.Conflicts[0].Field != "verification" ||
		!strings.Contains(string(r.Conflicts[0].Yours), "by agent") || !strings.Contains(string(r.Conflicts[0].Stored), "in SQLite") {
		t.Errorf("same field: conflicts %+v", r.Conflicts)
	}

	// null clears; a key the agent deletes counts as unchanged; adding a field nobody had works.
	stored = base
	cache = edit(t, base, func(m map[string]any) {
		at(m, "tasks", 0)["design"] = nil
		delete(at(m, "tasks", 0), "verification")
		at(m, "tasks", 1)["unknowns"] = "New risk"
	})
	r = merge(t, cache, base, stored)
	if len(r.Conflicts) > 0 || r.Doc.Tasks[0].Design != nil || r.Doc.Tasks[0].Verification == nil ||
		*r.Doc.Tasks[1].Unknowns != "New risk" {
		t.Errorf("clear, leave out, add: %+v %+v, conflicts %v", r.Doc.Tasks[0], r.Doc.Tasks[1], r.Conflicts)
	}
}

// A new task with no slug gets its slug before references are resolved, so a note, a blocker
// and a link added in the same cache can name it by that slug. A new task numbers after the highest task number in
// its phase, here the hand-set 1.5, so the new ones are 1.6 and 1.7.
func TestNewTaskNamedBySlugInSameCache(t *testing.T) {
	base := fixture()
	cache := edit(t, base, func(m map[string]any) {
		m["tasks"] = append(list(m, "tasks"),
			map[string]any{"phase_id": "1", "title": "New task"},
			map[string]any{"phase_id": "1", "title": "Hand-numbered", "slug": "1.5"},
			map[string]any{"phase_id": "1", "title": "After it"})
		m["notes"] = append(list(m, "notes"), map[string]any{"kind": "log", "task_id": "1.6", "body": "- **1.6** begun"})
		m["blockers"] = []any{
			map[string]any{"task_id": "1.6", "kind": "external", "title": "approve"},
			map[string]any{"task_id": "1.7", "kind": "task", "blocking_task_id": "1.6"},
		}
		m["links"] = []any{map[string]any{"kind": "related", "from_task_id": "1.6", "to_ref": "PR #1"}}
	})
	r, err := Merge(cache, &base, &base, plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	slugs := map[string]string{}
	for _, tk := range r.Doc.Tasks {
		slugs[tk.Slug] = tk.ID
	}
	if len(slugs) != 6 || slugs["1.5"] == "" || slugs["1.6"] == "" || slugs["1.7"] == "" {
		t.Fatalf("slugs %v", slugs)
	}
	if got := string(r.Doc.Notes[1].TaskID); got != slugs["1.6"] {
		t.Errorf("note task_id %s, want 1.6's %s", got, slugs["1.6"])
	}
	b0, b1 := r.Doc.Blockers[0], r.Doc.Blockers[1]
	if string(b0.TaskID) != slugs["1.6"] || string(b1.TaskID) != slugs["1.7"] || string(b1.BlockingTaskID) != slugs["1.6"] {
		t.Errorf("blockers %+v %+v", b0, b1)
	}
	if string(r.Doc.Links[0].FromTaskID) != slugs["1.6"] {
		t.Errorf("link %+v", r.Doc.Links[0])
	}
}

// TestResolve: --resolve settles every conflict one way, field
// and whole-item alike, and the other changes on both sides merge as usual.
func TestResolve(t *testing.T) {
	base := fixture()
	stored := fixture()
	stored.Plan.Title = "Theirs"         // conflicts with the draft
	stored.Tasks[0].Title = "Theirs too" // conflicts with the draft
	stored.Tasks[1].Priority = plan.PriorityHigh
	stored.Notes[0].Body = "- **1.1** changed" // the draft deletes this note: a whole-item conflict
	cache := edit(t, base, func(m map[string]any) {
		m["plan"].(map[string]any)["title"] = "Mine"
		at(m, "tasks", 0)["title"] = "Mine too"
		at(m, "tasks", 2)["status"] = "completed"
		at(m, "notes", 0)["deleted"] = true
	})
	for _, side := range []Resolve{ResolveFile, ResolveDB} {
		r, err := MergeWith(cache, &base, &stored, plan.NewID, Options{Resolve: side})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Conflicts) != 3 {
			t.Fatalf("%s: conflicts: %v", side, r.Conflicts)
		}
		for _, c := range r.Conflicts {
			if c.List == "" || c.List != "plan" && !plan.ValidID(c.ID) {
				t.Errorf("conflict not located: %+v", c)
			}
		}
		d := r.Doc
		// Not conflicts: SQLite's priority and the file's status both land, either way.
		if d.Tasks[1].Priority != plan.PriorityHigh || d.Tasks[2].Status != plan.StatusCompleted {
			t.Errorf("%s: other changes: %+v", side, d.Tasks)
		}
		wantTitle, wantTask, wantNotes := "Mine", "Mine too", 0
		if side == ResolveDB {
			wantTitle, wantTask, wantNotes = "Theirs", "Theirs too", 1
		}
		if d.Plan.Title != wantTitle || d.Tasks[0].Title != wantTask || len(d.Notes) != wantNotes {
			t.Errorf("%s: got %q, %q, %d notes", side, d.Plan.Title, d.Tasks[0].Title, len(d.Notes))
		}
	}
}

// TestResolveDeletedInSQLite: the file edits task 1.1, which SQLite deleted (clearing its Work Log
// note's task_id). --resolve=file creates it again with its ID; --resolve=db leaves it deleted.
func TestResolveDeletedInSQLite(t *testing.T) {
	base := fixture()
	stored := fixture()
	stored.Tasks = slices.Delete(stored.Tasks, 0, 1)
	stored.Notes[0].TaskID = plan.NullID("")
	cache := edit(t, base, func(m map[string]any) { at(m, "tasks", 0)["title"] = "Mine" })
	if r := merge(t, cache, base, stored); len(r.Conflicts) != 1 || r.Conflicts[0].Field != "" {
		t.Fatalf("conflicts: %v", r.Conflicts)
	}
	r, err := MergeWith(cache, &base, &stored, plan.NewID, Options{Resolve: ResolveFile})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Doc.Tasks) != 3 || r.Doc.Tasks[0].ID != base.Tasks[0].ID || r.Doc.Tasks[0].Title != "Mine" {
		t.Errorf("file: tasks %+v", r.Doc.Tasks)
	}
	r, err = MergeWith(cache, &base, &stored, plan.NewID, Options{Resolve: ResolveDB})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Doc.Tasks) != 2 {
		t.Errorf("db: tasks %+v", r.Doc.Tasks)
	}
}

// TestNoBase: with no common base, every difference from SQLite is a conflict; a row the
// file added (a fresh ID) isn't; a stored row the file lacks, and a file row SQLite deleted, are.
func TestNoBase(t *testing.T) {
	stored := fixture()
	asFile := fixture() // the stored plan as its file reads: the comparison base
	cache := edit(t, asFile, func(m map[string]any) {
		at(m, "tasks", 0)["title"] = "Mine"
		at(m, "notes", 0)["deleted"] = true // the file lacks a stored note
		m["tasks"] = append(list(m, "tasks"), map[string]any{
			"id": "01a20000-0000-7000-8000-0000000000aa", "phase_id": at(m, "tasks", 0)["phase_id"],
			"slug": "1.9", "title": "Added in the file", "kind": "task", "status": "todo", "priority": "low", "comments": nil,
		})
		m["tasks"] = append(list(m, "tasks"), map[string]any{
			"id": "01a20000-0000-7000-8000-0000000000bb", "phase_id": at(m, "tasks", 0)["phase_id"],
			"slug": "1.8", "title": "Deleted in SQLite", "kind": "task", "status": "todo", "priority": "low", "comments": nil,
		})
	})
	opts := Options{NoBase: true, Fresh: map[string]bool{"01a20000-0000-7000-8000-0000000000aa": true}}
	r, err := MergeWith(cache, &asFile, &stored, plan.NewID, opts)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range r.Conflicts {
		got = append(got, c.Field+"|"+strings.SplitN(c.Note, ".", 2)[0])
	}
	if len(r.Conflicts) != 3 {
		t.Fatalf("conflicts %v", got)
	}
	for _, side := range []Resolve{ResolveFile, ResolveDB} {
		opts.Resolve = side
		r, err := MergeWith(cache, &asFile, &stored, plan.NewID, opts)
		if err != nil {
			t.Fatal(err)
		}
		titles := map[string]bool{}
		for _, tk := range r.Doc.Tasks {
			titles[tk.Title] = true
		}
		if !titles["Added in the file"] {
			t.Errorf("%s: the file's addition wasn't created", side)
		}
		if side == ResolveFile && (!titles["Mine"] || !titles["Deleted in SQLite"] || len(r.Doc.Notes) != len(stored.Notes)-1) {
			t.Errorf("file: titles %v, %d notes", titles, len(r.Doc.Notes))
		}
		if side == ResolveDB && (titles["Mine"] || titles["Deleted in SQLite"] || len(r.Doc.Notes) != len(stored.Notes)) {
			t.Errorf("db: titles %v, %d notes", titles, len(r.Doc.Notes))
		}
	}
}
