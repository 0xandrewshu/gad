package store

import (
	"context"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

// The IDs of plan-b, which testdata/plans/blockers-links.json points into.
const (
	planBID  = "00000000-0000-7000-8000-0000000000f1"
	planB11  = "00000000-0000-7000-8000-0000000000f2"
	planB12  = "00000000-0000-7000-8000-0000000000f3"
	planBPh1 = "00000000-0000-7000-8000-0000000000f4"
)

func refsFixture(t *testing.T) plan.Document {
	t.Helper()
	f, err := os.Open("../../testdata/plans/blockers-links.json")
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

// planB is the other plan the fixture's blockers and links point into.
func planB() plan.Document {
	return plan.Document{
		Plan:   plan.Plan{ID: planBID, Slug: "plan-b", Title: "Plan B"},
		Phases: []plan.Phase{{ID: planBPh1, PlanID: planBID, Slug: "1", Title: "One"}},
		Tasks: []plan.Task{
			{ID: planB11, PlanID: planBID, PhaseID: planBPh1, Slug: "1.1", Title: "Upstream", Kind: plan.KindTask, Status: plan.StatusInProgress, Priority: plan.PriorityHigh},
			{ID: planB12, PlanID: planBID, PhaseID: planBPh1, Slug: "1.2", Title: "Other", Kind: plan.KindTask, Status: plan.StatusTodo, Priority: plan.PriorityLow},
		},
		Notes: []plan.Note{}, Blockers: []plan.Blocker{}, Links: []plan.Link{},
	}
}

func load(t *testing.T, s *Store, slug string) plan.Document {
	t.Helper()
	d, err := s.Load(context.Background(), slug)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func blockerBySlug(d plan.Document, slug string) *plan.Blocker {
	for i := range d.Blockers {
		if d.Blockers[i].Slug == slug {
			return &d.Blockers[i]
		}
	}
	return nil
}

func linkBySlug(d plan.Document, slug string) *plan.Link {
	for i := range d.Links {
		if d.Links[i].Slug == slug {
			return &d.Links[i]
		}
	}
	return nil
}

// TestSaveLoadBlockersAndLinks saves every kind of blocker and link, some pointing into another
// plan, and gets the same document back, display refs included.
func TestSaveLoadBlockersAndLinks(t *testing.T) {
	s, _ := openTemp(t)
	fakeClock(s)
	save(t, s, planB())
	in := refsFixture(t)
	r := save(t, s, in)
	if !reflect.DeepEqual(r.Doc, in) {
		t.Fatalf("returned doc differs:\n got %+v\nwant %+v", r.Doc, in)
	}
	if got := load(t, s, "blockers-links"); !reflect.DeepEqual(got, in) {
		t.Fatalf("loaded doc differs:\n got %+v\nwant %+v", got, in)
	}
	if n := count(t, s, "blockers"); n != 5 {
		t.Errorf("%d blockers stored, want 5", n)
	}
	// A stored target's to_ref is display only: the row has none.
	var ref *string
	if err := s.DB().QueryRowContext(context.Background(), "SELECT to_ref FROM links WHERE slug = 'related_plan_plan-b'").Scan(&ref); err != nil || ref != nil {
		t.Errorf("related_plan_plan-b to_ref stored as %v (%v), want NULL", ref, err)
	}
	if r := save(t, s, in); r.Changed {
		t.Error("re-saving the same document changed something")
	}
}

func TestSaveRefusesMissingTargets(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if _, err := s.Save(ctx, refsFixture(t)); err == nil || !strings.Contains(err.Error(), "blocking_task_id "+planB11+" is not a stored task") {
		t.Fatalf("plan-b not stored: got %v", err)
	}
	save(t, s, planB())
	d := refsFixture(t)
	d.Links[1].ToPlanID = "00000000-0000-7000-8000-0000000000f9"
	if _, err := s.Save(ctx, d); err == nil || !strings.Contains(err.Error(), "is not a stored plan") {
		t.Fatalf("unknown plan: got %v", err)
	}
	d = refsFixture(t)
	d.Links[1].ToTaskID = planB12
	d.Links[1].ToPlanID = "00000000-0000-7000-8000-0000000000f9"
	if _, err := s.Save(ctx, d); err == nil || !strings.Contains(err.Error(), "is not the plan of to_task_id") {
		t.Fatalf("task in another plan than to_plan_id: got %v", err)
	}
}

// TestDeletingTargetsInOtherPlans: deleting a task another plan's blocker waits on leaves an open
// external blocker; deleting a plan another plan links to makes the link an orphan.
func TestDeletingTargetsInOtherPlans(t *testing.T) {
	s, _ := openTemp(t)
	fakeClock(s)
	b := save(t, s, planB()).Doc
	save(t, s, refsFixture(t))

	b.Tasks = b.Tasks[1:] // drop plan-b:1.1
	save(t, s, b)
	// blockers-links isn't saved, so the blocker keeps its slug until it is (the design note's
	// staleness across plans).
	got := blockerBySlug(load(t, s, "blockers-links"), "task_1.3_plan-b:1.1")
	if got.Kind != plan.BlockerExternal || got.Title != "plan-b:1.1 (deleted)" || got.BlockingTaskID != "" || got.BlockingTaskRef != nil || got.ResolvedAt != nil {
		t.Errorf("task_1.3_plan-b:1.1 after its task was deleted: %+v", *got)
	}

	if _, err := s.Delete(context.Background(), planBID); err != nil {
		t.Fatal(err)
	}
	l := linkBySlug(load(t, s, "blockers-links"), "related_plan_plan-b")
	if !l.Orphan || l.ToRef == nil || *l.ToRef != "plan-b" || l.ToPlanID != "" {
		t.Errorf("related_plan_plan-b after its plan was deleted: %+v", *l)
	}
}

// TestDroppingOwnTasks: a document that drops one of the plan's tasks gets what the database would
// do on delete: the task's own blockers and links go, a blocker waiting on it turns external, and a
// link to it becomes an orphan.
func TestDroppingOwnTasks(t *testing.T) {
	s, _ := openTemp(t)
	fakeClock(s)
	save(t, s, planB())
	d := save(t, s, refsFixture(t)).Doc

	d = clone(d)
	d.Tasks = slicesDelete(slicesDelete(d.Tasks, "1.1"), "1.4")
	got := save(t, s, d).Doc
	b1 := blockerBySlug(got, "external_1.2_1") // was task_1.2_1.1
	if b1 == nil || b1.Kind != plan.BlockerExternal || b1.Title != "blockers-links:1.1 (deleted)" {
		t.Errorf("external_1.2_1 (1.2 waited on 1.1): %+v", b1)
	}
	if linkBySlug(got, "replaced_by_1.4_1.3") != nil || linkBySlug(got, "related_1.4_pr-12") != nil {
		t.Errorf("links from the dropped 1.4 are still there: %+v", got.Links)
	}

	// Dropping 1.3, which replaced_by_1.4_1.3 pointed to before, and which holds three blockers.
	d = refsFixture(t)
	save(t, s, d)
	d.Tasks = slicesDelete(d.Tasks, "1.3")
	got = save(t, s, d).Doc
	if len(got.Blockers) != 2 {
		t.Errorf("1.3's blockers weren't removed: %+v", got.Blockers)
	}
	l := linkBySlug(got, "replaced_by_1.4_blockers-links:1.3") // an orphan now
	if l == nil || !l.Orphan || l.ToRef == nil || *l.ToRef != "blockers-links:1.3" {
		t.Errorf("replaced_by_1.4_blockers-links:1.3 to the dropped 1.3: %+v", l)
	}
}

func TestLoopThroughAnotherPlanRefused(t *testing.T) {
	s, _ := openTemp(t)
	save(t, s, planB())
	save(t, s, refsFixture(t)) // blockers-links:1.3 waits on plan-b:1.1
	b := planB()
	b.Blockers = []plan.Blocker{{
		ID: plan.NewID(), PlanID: planBID, TaskID: planB11, Kind: plan.BlockerTask,
		BlockingTaskID: "00000000-0000-7000-8000-000000000005", // blockers-links:1.3
	}}
	_, err := s.Save(context.Background(), b)
	want := "a blocker would close a loop: plan-b:1.1 → blockers-links:1.3 → plan-b:1.1"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got %v, want %q", err, want)
	}
	// Resolved, it no longer waits, so it's no loop.
	b.Blockers[0].ResolvedAt = str("2026-11-30T12:00:00Z")
	save(t, s, b)
}

// TestRefSlugsIgnored: the slugs a document gives its blockers and links are ignored. A stored
// row keeps its derived slug, and a new row gets its own, with a counter on a clash.
func TestRefSlugsIgnored(t *testing.T) {
	s, _ := openTemp(t)
	save(t, s, planB())
	d := save(t, s, refsFixture(t)).Doc
	d.Blockers[3].Slug = "blocker-7" // stored as date_1.3_2026-12-04
	nb := d.Blockers[4]
	nb.ID, nb.Slug, nb.Title = plan.NewID(), "external_1.3_1", "Pick a name"
	d.Links[0].Slug = "origin-7"
	nl := d.Links[0]
	nl.ID, nl.Slug, nl.ToRef = plan.NewID(), "related_plan_plan-b", str("PR #900")
	d.Blockers = append(d.Blockers, nb)
	d.Links = append(d.Links, nl)
	var got plan.Document
	err := s.Update(context.Background(), func(tx *Tx) error {
		r, err := tx.SaveByID(context.Background(), d)
		got = r.Doc
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if b := got.Blockers[3]; b.Slug != "date_1.3_2026-12-04" {
		t.Errorf("stored blocker's slug changed: %+v", b)
	}
	if b := got.Blockers[len(got.Blockers)-1]; b.Slug != "external_1.3_2" || b.Title != "Pick a name" {
		t.Errorf("new external blocker on 1.3: got %+v", b)
	}
	if l := got.Links[len(got.Links)-1]; l.Slug != "origin_plan_pr-900" {
		t.Errorf("new orphan origin link: got %+v", l)
	}
}

func TestBlockersAndLinksHistory(t *testing.T) {
	s, _ := openTemp(t)
	tick := fakeClock(s)
	save(t, s, planB())
	in := refsFixture(t)
	save(t, s, in)
	cs, is := changeList(t, s, in.Plan.ID)
	create := cs[len(cs)-1].ID
	ops := opsOf(is, create)
	if ops["blockers create"] != 5 || ops["links create"] != 4 {
		t.Fatalf("create change items: %v", ops)
	}

	tick()
	d := clone(in)
	d.Blockers = append([]plan.Blocker(nil), in.Blockers...)
	d.Blockers[1].Outcome, d.Blockers[1].ResolvedAt = str("approved"), str("2026-11-30T12:00:00Z")
	d.Links = in.Links[1:]
	save(t, s, d)
	cs, is = changeList(t, s, in.Plan.ID)
	if ops := opsOf(is, cs[len(cs)-1].ID); ops["blockers update"] != 1 || ops["links delete"] != 1 || len(ops) != 2 {
		t.Errorf("edit change items: %v", ops)
	}

	if got := asOf(t, s, in.Plan.ID, create); !reflect.DeepEqual(got, in) {
		t.Errorf("as of the create:\n got %+v\nwant %+v", got, in)
	}
}

// TestSplitRefTargetWhitespace: legacy text forms split on any whitespace, as the
// strings.Fields parser before the colon form did.
func TestSplitRefTargetWhitespace(t *testing.T) {
	for _, in := range []string{"plan-b:1.1", "plan-b 1.1", "plan-b\tTask\t1.1", "plan-b  Task  1.1"} {
		if got := splitRefTarget(in); len(got) != 3 || got[1] != "plan-b" || got[2] != "1.1" {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

// TestSlugsRename: slugs follow what a row points at. Swapping two task
// blockers' targets swaps their slugs without tripping UNIQUE (plan_id, slug); renumbering a task
// renames its notes, blockers and links; a slug-only change leaves updated_at alone and history
// never records the temporary slug.
func TestSlugsRename(t *testing.T) {
	s, _ := openTemp(t)
	save(t, s, planB())
	d := save(t, s, refsFixture(t)).Doc
	byID := func(d plan.Document, id string) string {
		for _, b := range d.Blockers {
			if b.ID == id {
				return b.Slug
			}
		}
		for _, n := range d.Notes {
			if n.ID == id {
				return n.Slug
			}
		}
		for _, l := range d.Links {
			if l.ID == id {
				return l.Slug
			}
		}
		return ""
	}

	// Two blockers of 1.3 on 1.1 and 1.2: then swap what each waits on.
	task := func(d plan.Document, slug string) string {
		for _, x := range d.Tasks {
			if x.Slug == slug {
				return x.ID
			}
		}
		t.Fatalf("no task %s", slug)
		return ""
	}
	d = clone(d)
	a, b := d.Blockers[0], d.Blockers[0] // task_1.2_1.1
	a.ID, a.TaskID, a.BlockingTaskID = plan.NewID(), plan.NullID(task(d, "1.3")), plan.NullID(task(d, "1.1"))
	b.ID, b.TaskID, b.BlockingTaskID = plan.NewID(), plan.NullID(task(d, "1.3")), plan.NullID(task(d, "1.2"))
	d.Blockers = append(d.Blockers, a, b)
	d = save(t, s, d).Doc
	if byID(d, a.ID) != "task_1.3_1.1" || byID(d, b.ID) != "task_1.3_1.2" {
		t.Fatalf("new blockers: %s, %s", byID(d, a.ID), byID(d, b.ID))
	}
	stamp := updatedAt(t, s, "blockers", d.Blockers[0].ID)
	d = clone(d)
	for i := range d.Blockers {
		switch d.Blockers[i].ID {
		case a.ID:
			d.Blockers[i].BlockingTaskID = plan.NullID(task(d, "1.2"))
		case b.ID:
			d.Blockers[i].BlockingTaskID = plan.NullID(task(d, "1.1"))
		}
	}
	d = save(t, s, d).Doc
	if byID(d, a.ID) != "task_1.3_1.2" || byID(d, b.ID) != "task_1.3_1.1" {
		t.Errorf("swapped blockers: %s, %s", byID(d, a.ID), byID(d, b.ID))
	}

	// Renumber 1.2 to 1.9: its blockers rename; a note about it would too.
	d = clone(d)
	d.Notes = append(d.Notes, plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(task(d, "1.2")), Kind: plan.NoteLog, Body: "- did 1.2"})
	logID := d.Notes[len(d.Notes)-1].ID
	d = save(t, s, d).Doc
	if byID(d, logID) != "log_task_1.2" {
		t.Fatalf("log note: %s", byID(d, logID))
	}
	d = clone(d)
	for i := range d.Tasks {
		if d.Tasks[i].Slug == "1.2" {
			d.Tasks[i].Slug = "1.9"
		}
	}
	d = save(t, s, d).Doc
	if byID(d, logID) != "log_task_1.9" || byID(d, d.Blockers[0].ID) != "task_1.9_1.1" || byID(d, a.ID) != "task_1.3_1.9" {
		t.Errorf("after renumbering 1.2 to 1.9: log %s, blocker %s, blocker %s", byID(d, logID), byID(d, d.Blockers[0].ID), byID(d, a.ID))
	}
	if got := updatedAt(t, s, "blockers", d.Blockers[0].ID); got != stamp {
		t.Errorf("a slug-only rename moved updated_at: %s -> %s", stamp, got)
	}
	var temp int
	if err := s.DB().QueryRowContext(context.Background(), "SELECT count(*) FROM change_items WHERE row LIKE '%\\u0000%'").Scan(&temp); err != nil || temp != 0 {
		t.Errorf("history holds %d temporary slugs (%v)", temp, err)
	}
}

// TestReimportKeepsRefIDsBySlug: a document whose blockers and links have new IDs (markdown
// without ID comments, re-imported with Save) keeps the stored rows, matched by derived slug.
func TestReimportKeepsRefIDsBySlug(t *testing.T) {
	s, _ := openTemp(t)
	save(t, s, planB())
	stored := save(t, s, refsFixture(t)).Doc
	want := map[string]string{} // slug -> stored ID
	for _, b := range stored.Blockers {
		want[b.Slug] = b.ID
	}
	for _, l := range stored.Links {
		want[l.Slug] = l.ID
	}
	in := clone(stored)
	in.Blockers, in.Waits, in.Links = slices.Clone(in.Blockers), slices.Clone(in.Waits), slices.Clone(in.Links)
	dropped := 0
	for i := range in.Blockers {
		was := in.Blockers[i].ID
		if in.Blockers[i].ID = plan.NewID(); !in.Blockers[i].Kind.OnUser() { // those are matched by their number
			in.Blockers[i].Slug = ""
		}
		for k := range in.Waits {
			if string(in.Waits[k].BlockerID) == was {
				in.Waits[k].BlockerID = plan.NullID(in.Blockers[i].ID)
			}
			if string(in.Waits[k].BlockingBlockerID) == was {
				in.Waits[k].BlockingBlockerID = plan.NullID(in.Blockers[i].ID)
			}
		}
		// A target in another plan named by its ID alone, with no display ref.
		if in.Blockers[i].BlockingTaskID != "" && in.Blockers[i].BlockingTaskRef != nil {
			in.Blockers[i].BlockingTaskRef, in.Blockers[i].BlockingTaskStatus = nil, nil
			dropped++
		}
	}
	for i := range in.Links {
		in.Links[i].ID, in.Links[i].Slug = plan.NewID(), ""
		if !in.Links[i].Orphan && in.Links[i].ToRef != nil {
			in.Links[i].ToRef = nil
			dropped++
		}
	}
	if dropped < 2 {
		t.Fatalf("the fixture has %d cross-plan targets with a display ref; want a blocker and a link", dropped)
	}
	got := save(t, s, in).Doc
	for _, b := range got.Blockers {
		if want[b.Slug] != b.ID {
			t.Errorf("blocker %s: ID %s, want %s", b.Slug, b.ID, want[b.Slug])
		}
	}
	for _, l := range got.Links {
		if want[l.Slug] != l.ID {
			t.Errorf("link %s: ID %s, want %s", l.Slug, l.ID, want[l.Slug])
		}
	}
}
