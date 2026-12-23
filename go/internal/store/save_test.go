package store

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"gad/internal/mdplan"
	"gad/internal/plan"
)

// fakeClock returns a clock that starts at a fixed time; tick moves it on a minute.
func fakeClock(s *Store) (tick func()) {
	t := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return t }
	return func() { t = t.Add(time.Minute) }
}

func basic(t *testing.T) plan.Document {
	t.Helper()
	f, err := os.Open("../../testdata/plans/basic.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // test cleanup after reads
	d, err := plan.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func save(t *testing.T, s *Store, d plan.Document) SaveResult {
	t.Helper()
	r, err := s.Save(context.Background(), d)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	return r
}

func count(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func task(d plan.Document, slug string) *plan.Task {
	for i := range d.Tasks {
		if d.Tasks[i].Slug == slug {
			return &d.Tasks[i]
		}
	}
	return nil
}

func phase(d plan.Document, slug string) *plan.Phase {
	for i := range d.Phases {
		if d.Phases[i].Slug == slug {
			return &d.Phases[i]
		}
	}
	return nil
}

func updatedAt(t *testing.T, s *Store, table, id string) string {
	t.Helper()
	var u string
	if err := s.DB().QueryRow("SELECT updated_at FROM "+table+" WHERE id = ?", id).Scan(&u); err != nil {
		t.Fatal(err)
	}
	return u
}

// reID gives every row a new ID, as re-converted markdown would.
func reID(d plan.Document) plan.Document {
	d.Plan.ID = plan.NewID()
	phases := map[string]string{}
	ph := append([]plan.Phase(nil), d.Phases...)
	for i := range ph {
		n := plan.NewID()
		phases[ph[i].ID] = n
		ph[i].ID, ph[i].PlanID = n, d.Plan.ID
	}
	tk := append([]plan.Task(nil), d.Tasks...)
	for i := range tk {
		tk[i].ID, tk[i].PlanID, tk[i].PhaseID = plan.NewID(), d.Plan.ID, plan.NullID(phases[string(tk[i].PhaseID)])
	}
	taskIDs := map[string]string{}
	for i := range tk {
		taskIDs[d.Tasks[i].ID] = tk[i].ID
	}
	nt := append([]plan.Note(nil), d.Notes...)
	for i := range nt {
		nt[i].ID, nt[i].PlanID = plan.NewID(), d.Plan.ID
		if nt[i].TaskID != "" {
			nt[i].TaskID = plan.NullID(taskIDs[string(nt[i].TaskID)])
		}
	}
	d.Phases, d.Tasks, d.Notes = ph, tk, nt
	return d
}

// asStored is d with its notes as a load gives them back (mdplan.Keep): each section as one note with its ID made from
// the plan's, the Work Log entries, and none of the text gad writes itself.
func asStored(d plan.Document) plan.Document { return mdplan.AsKept(d) }

func clone(d plan.Document) plan.Document {
	d.Phases = append([]plan.Phase(nil), d.Phases...)
	d.Tasks = append([]plan.Task(nil), d.Tasks...)
	d.Notes = append([]plan.Note(nil), d.Notes...)
	return d
}

func str(s string) *string { return &s }

func TestSaveThenLoadIdentical(t *testing.T) {
	s, _ := openTemp(t)
	fakeClock(s)
	in := basic(t)
	r := save(t, s, in)
	in.Plan.Status, in.Plan.Priority = plan.PlanActive, plan.PriorityMedium // a new plan's; the fixture leaves them out
	in = asStored(in)
	if !reflect.DeepEqual(r.Doc, in) {
		t.Fatalf("returned doc differs:\n got %+v\nwant %+v", r.Doc, in)
	}
	got, err := s.Load(context.Background(), "basic")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("Load differs:\n got %+v\nwant %+v", got, in)
	}
	if r.KeptIDs != 0 || !r.Changed {
		t.Errorf("result %+v", r)
	}
}

func TestLoadNotFound(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.Load(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

func TestResaveWithChanges(t *testing.T) {
	s, _ := openTemp(t)
	tick := fakeClock(s)
	first := save(t, s, basic(t)).Doc
	tick()

	d := clone(first)
	task(d, "1.1").Title = "Write the schema, again" // changed
	moved := task(d, "1.2")                          // moved to phase 2B
	moved.PhaseID = plan.NullID(phase(d, "2B").ID)
	removed := task(first, "2B.1B").ID // removed
	d.Tasks = slicesDelete(d.Tasks, "2B.1B")
	added := plan.Task{ID: plan.NewID(), PlanID: d.Plan.ID, PhaseID: plan.NullID(phase(d, "1").ID), // added
		Slug: "1.3", Title: "New", Status: plan.StatusTodo, Priority: plan.PriorityLow}
	d.Tasks = append(d.Tasks, added)

	r := save(t, s, d)
	if got := count(t, s, "tasks"); got != 4 {
		t.Errorf("tasks: %d rows, want 4", got)
	}
	if count(t, s, "phases") != 2 {
		t.Error("phases count changed")
	}
	if task(r.Doc, "1.1").ID != task(first, "1.1").ID || task(r.Doc, "2B.1").ID != task(first, "2B.1").ID {
		t.Error("an unchanged task's ID changed")
	}
	if got := task(r.Doc, "1.2"); string(got.PhaseID) != phase(first, "2B").ID {
		t.Errorf("moved task: phase_id %s, want 2B's", got.PhaseID)
	}
	if task(r.Doc, "2B.1B") != nil || task(r.Doc, "1.3") == nil {
		t.Error("removed task still there, or added task missing")
	}
	var n int
	if err := s.DB().QueryRow("SELECT count(*) FROM tasks WHERE id = ?", removed).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("removed task's row still exists")
	}
	// Load orders by phase then slug, so the moved task now sorts under 2B.
	var order []string
	for _, tk := range r.Doc.Tasks {
		order = append(order, tk.Slug)
	}
	if strings.Join(order, " ") != "1.1 1.3 1.2 2B.1" {
		t.Errorf("order %v", order)
	}
}

func TestResaveWithNewIDsKeepsStoredIDs(t *testing.T) {
	s, _ := openTemp(t)
	first := save(t, s, basic(t)).Doc
	r := save(t, s, reID(first))
	if !reflect.DeepEqual(r.Doc, first) {
		t.Fatalf("stored IDs changed:\n got %+v\nwant %+v", r.Doc, first)
	}
	logged := 0 // the Work Log entries: the sections are kept by name, not matched
	for _, n := range first.Notes {
		if n.Kind == plan.NoteLog {
			logged++
		}
	}
	if want := 1 + len(first.Phases) + len(first.Tasks) + logged; r.KeptIDs != want {
		t.Errorf("KeptIDs %d, want %d", r.KeptIDs, want)
	}
	if r.Changed {
		t.Error("re-saving identical content reported a change")
	}
}

func TestRenumberByID(t *testing.T) {
	s, _ := openTemp(t)
	first := save(t, s, basic(t)).Doc
	d := clone(first)
	id := task(d, "1.2").ID
	task(d, "1.2").Slug = "1.5"
	r := save(t, s, d)
	if got := task(r.Doc, "1.5"); got == nil || got.ID != id {
		t.Fatalf("renumbered task: %+v", got)
	}
	if count(t, s, "tasks") != 4 {
		t.Error("row count changed")
	}
}

func TestSwapSlugsByID(t *testing.T) {
	s, _ := openTemp(t)
	first := save(t, s, basic(t)).Doc
	d := clone(first)
	a, b := task(d, "1.1"), task(d, "1.2")
	a.Slug, b.Slug = "1.2", "1.1"
	p1, p2 := phase(d, "1"), phase(d, "2B")
	p1.Slug, p2.Slug = "2B", "1"
	r := save(t, s, d)
	if task(r.Doc, "1.1").ID != task(first, "1.2").ID || task(r.Doc, "1.2").ID != task(first, "1.1").ID {
		t.Error("task slugs didn't swap")
	}
	if phase(r.Doc, "1").ID != phase(first, "2B").ID {
		t.Error("phase slugs didn't swap")
	}
}

func TestIDFromAnotherPlanRejected(t *testing.T) {
	s, _ := openTemp(t)
	first := save(t, s, basic(t)).Doc

	other := reID(first)
	other.Plan.Slug = "other"
	for i := range other.Notes {
		if string(other.Notes[i].TaskID) == other.Tasks[0].ID {
			other.Notes[i].TaskID = plan.NullID(first.Tasks[0].ID)
		}
	}
	other.Tasks[0].ID = first.Tasks[0].ID // a task ID that belongs to plan "basic"
	if _, err := s.Save(context.Background(), other); err == nil || !strings.Contains(err.Error(), "another plan") {
		t.Fatalf("got %v", err)
	}
	if count(t, s, "plans") != 1 {
		t.Error("the failed save left a plan behind")
	}
}

func TestRemoveAllTasks(t *testing.T) {
	s, _ := openTemp(t)
	d := save(t, s, basic(t)).Doc
	d.Tasks = nil
	d = save(t, s, d).Doc // its notes come back unlinked from the deleted tasks
	if n := count(t, s, "tasks"); n != 0 {
		t.Fatalf("%d tasks left", n)
	}
	d.Phases = nil
	save(t, s, d)
	if n := count(t, s, "phases"); n != 0 {
		t.Fatalf("%d phases left", n)
	}
}

func TestRemovePhaseWhoseTaskMoved(t *testing.T) {
	s, _ := openTemp(t)
	first := save(t, s, basic(t)).Doc
	d := clone(first)
	keep := phase(d, "1").ID
	for i := range d.Tasks {
		d.Tasks[i].PhaseID = plan.NullID(keep)
	}
	d.Phases = d.Phases[:1]
	r := save(t, s, d)
	if len(r.Doc.Phases) != 1 || len(r.Doc.Tasks) != 4 {
		t.Fatalf("%d phases, %d tasks; want 1 and 4 (tasks moved, not cascaded)", len(r.Doc.Phases), len(r.Doc.Tasks))
	}
}

func TestUpdatedAtMovesOnlyOnChange(t *testing.T) {
	s, _ := openTemp(t)
	tick := fakeClock(s)
	first := save(t, s, basic(t)).Doc
	t0 := updatedAt(t, s, "plans", first.Plan.ID)
	tick()

	if r := save(t, s, reID(first)); r.Changed {
		t.Error("unchanged re-save reported a change")
	}
	for _, tk := range first.Tasks {
		if updatedAt(t, s, "tasks", tk.ID) != t0 {
			t.Errorf("task %s updated_at moved on an unchanged save", tk.Slug)
		}
	}
	if updatedAt(t, s, "plans", first.Plan.ID) != t0 {
		t.Error("plan updated_at moved on an unchanged save")
	}

	tick()
	d := clone(first)
	task(d, "1.1").Comments = str("changed")
	save(t, s, d)
	t2 := "2026-11-28T12:02:00.000000Z"
	if got := updatedAt(t, s, "tasks", task(first, "1.1").ID); got != t2 {
		t.Errorf("changed task updated_at %s, want %s", got, t2)
	}
	if got := updatedAt(t, s, "tasks", task(first, "1.2").ID); got != t0 {
		t.Errorf("unchanged task updated_at %s, want %s", got, t0)
	}
	if got := updatedAt(t, s, "plans", first.Plan.ID); got != t2 {
		t.Errorf("plan updated_at %s, want %s", got, t2)
	}
	var created string
	if err := s.DB().QueryRow("SELECT created_at FROM tasks WHERE id = ?", task(first, "1.1").ID).Scan(&created); err != nil {
		t.Fatal(err)
	}
	if created != t0 {
		t.Errorf("created_at moved to %s", created)
	}
}

func TestSaveRejectsInvalid(t *testing.T) {
	s, _ := openTemp(t)
	d := basic(t)
	d.Tasks[0].Status = "done"
	if _, err := s.Save(context.Background(), d); err == nil {
		t.Fatal("saved an invalid document")
	}
}

func slicesDelete(ts []plan.Task, slug string) []plan.Task {
	var out []plan.Task
	for _, t := range ts {
		if t.Slug != slug {
			out = append(out, t)
		}
	}
	return out
}

func TestDeleteCascades(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	d := basic(t)
	save(t, s, d)
	other := reID(clone(d))
	other.Plan.Slug = "other"
	save(t, s, other)

	got, err := s.Delete(ctx, d.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Plan.ID != d.Plan.ID || len(got.Phases) != len(d.Phases) || len(got.Tasks) != len(d.Tasks) {
		t.Errorf("returned %+v", got.Plan)
	}
	// Only the other plan's rows are left.
	for table, want := range map[string]int{"plans": 1, "phases": len(other.Phases), "tasks": len(other.Tasks)} {
		if n := count(t, s, table); n != want {
			t.Errorf("%s: %d rows, want %d", table, n, want)
		}
	}
	if _, err := s.Delete(ctx, d.Plan.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete again: %v, want ErrNotFound", err)
	}
}

// A new phase may reuse the stored ID of a task that the document sends with a fresh ID: slug
// matching gives the task its stored ID back, so the saved plan would use one ID twice.
func TestSaveRejectsIDCollisionAfterSlugMatch(t *testing.T) {
	s, _ := openTemp(t)
	stored := save(t, s, basic(t)).Doc

	d := reID(stored)
	d.Plan.ID = stored.Plan.ID
	for i := range d.Phases {
		d.Phases[i].PlanID = stored.Plan.ID
	}
	for i := range d.Tasks {
		d.Tasks[i].PlanID = stored.Plan.ID
	}
	for i := range d.Notes {
		d.Notes[i].PlanID = stored.Plan.ID
	}
	d.Phases = append(d.Phases, plan.Phase{
		ID: stored.Tasks[0].ID, PlanID: stored.Plan.ID, Slug: "99", Title: "New phase",
	})
	_, err := s.Save(context.Background(), d)
	if err == nil || !strings.Contains(err.Error(), "already used") {
		t.Fatalf("got %v, want an ID collision error", err)
	}
	got, err := s.Load(context.Background(), stored.Plan.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, stored) {
		t.Error("the failed save changed the stored plan")
	}
}

// The Task Breakdown fields save and load; a change to one moves updated_at and is one history
// item; an unchanged re-save writes nothing; history rebuilds them; clearing them keeps the
// heading note the store added.
func TestBreakdownFieldsSaveAndLoad(t *testing.T) {
	s, _ := openTemp(t)
	tick := fakeClock(s)
	d := basic(t)
	t12 := task(d, "1.2")
	t12.Design, t12.RelevantFiles = str("Do it.\n\n- one\n- two"), str("`a.go`")
	t12.Unknowns, t12.Verification = str("None."), str("go test ./...")
	task(d, "2B.1B").Verification = str("Run it.")
	first := save(t, s, d).Doc
	got := task(first, "1.2")
	if *got.Design != "Do it.\n\n- one\n- two" || *got.RelevantFiles != "`a.go`" || *got.Unknowns != "None." ||
		*got.Verification != "go test ./..." || task(first, "2B.1B").Design != nil {
		t.Fatalf("loaded fields: %+v", got)
	}
	// The store keeps no Breakdown heading: Render writes one for each task with fields, in task order.
	for _, n := range first.Notes {
		if n.Kind == plan.NoteBreakdown {
			t.Errorf("stored a Breakdown note: %+v", n)
		}
	}
	var headings []string
	for _, l := range strings.Split(string(mdplan.Render(first)), "\n") {
		if strings.HasPrefix(l, "### Task ") {
			headings = append(headings, l)
		}
	}
	want := []string{"### Task 1.1 — Write the schema", "### Task 1.2 — " + got.Title, "### Task 2B.1B — " + task(first, "2B.1B").Title}
	if !reflect.DeepEqual(headings, want) {
		t.Errorf("Breakdown headings %q, want %q", headings, want)
	}
	t0 := updatedAt(t, s, "tasks", got.ID)

	tick()
	if r := save(t, s, reID(first)); r.Changed {
		t.Error("unchanged re-save reported a change")
	}
	if updatedAt(t, s, "tasks", got.ID) != t0 {
		t.Error("updated_at moved on an unchanged save")
	}

	tick()
	d2 := clone(first)
	task(d2, "1.2").Verification = str("go test ./internal/...")
	save(t, s, d2)
	if updatedAt(t, s, "tasks", got.ID) == t0 {
		t.Error("updated_at didn't move when verification changed")
	}
	cs, is := changeList(t, s, first.Plan.ID)
	last := cs[len(cs)-1].ID
	// Only the task: the plan's updated_at moved, but history skips an updated_at-only change.
	if ops := opsOf(is, last); !reflect.DeepEqual(ops, map[string]int{"tasks update": 1}) {
		t.Errorf("last change items %v; want one task update", ops)
	}
	// As of the first save, history shows the first Verification.
	if v := task(asOf(t, s, first.Plan.ID, cs[0].ID), "1.2").Verification; v == nil || *v != "go test ./..." {
		t.Errorf("as-of verification %v", v)
	}

	tick()
	d3 := clone(first)
	tk := task(d3, "1.2")
	tk.Design, tk.RelevantFiles, tk.Unknowns, tk.Verification = nil, nil, nil, nil
	after := save(t, s, d3).Doc
	if task(after, "1.2").HasFields() {
		t.Error("fields not cleared")
	}
	if strings.Contains(string(mdplan.Render(after)), "### Task 1.2 ") {
		t.Error("an entry for 1.2 after clearing its fields")
	}
}

// A heading for a task with fields goes after the Breakdown note of the nearest earlier task, or
// first among the Breakdown notes.
func TestAddBreakdownHeadingsPlace(t *testing.T) {
	d := basic(t)
	var ids []string
	gen := func() string { id := plan.NewID(); ids = append(ids, id); return id }
	// Move 1.1's note to 2B.1, then give 1.2 fields: nothing earlier has a note, so 1.2's goes first
	// among the entries.
	for i := range d.Notes {
		if d.Notes[i].Kind == plan.NoteBreakdown && d.Notes[i].Title != "" {
			d.Notes[i].TaskID = plan.NullID(task(d, "2B.1").ID)
		}
	}
	task(d, "1.1").Design = nil // the fixture's, which would give 1.1 an entry of its own
	task(d, "1.2").Verification = str("V")
	d.AddBreakdownHeadings(gen)
	var order []string
	for _, n := range d.Notes {
		if n.Kind == plan.NoteBreakdown {
			order = append(order, n.Title)
		}
	}
	if len(ids) != 1 || len(order) != 2 || !strings.HasPrefix(order[0], "Task 1.2 — ") {
		t.Errorf("Breakdown notes in order %q", order)
	}
	// Run again: nothing to add.
	d.AddBreakdownHeadings(gen)
	if len(ids) != 1 {
		t.Error("added a second heading")
	}
}
