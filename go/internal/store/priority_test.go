package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"gad/internal/plan"
)

// A plan's priority: medium in a new plan, set by SetPlanPriority, which changes
// nothing when it's the same, and read back in Load and List. A save of a document without one, as a push from markdown
// is, keeps it; the plan as it was before has the old one, and an undo puts that back.
func TestPlanPriority(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	in := basic(t)
	in.Plan.Priority = ""
	d := save(t, s, in).Doc
	lastChange := func() (id string) {
		t.Helper()
		if err := s.DB().QueryRow(`SELECT max(id) FROM changes`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	set := func(p plan.Priority) (changed bool) {
		t.Helper()
		tick()
		if err := s.Update(ctx, func(tx *Tx) (err error) { changed, err = tx.SetPlanPriority(ctx, d.Plan.ID, p); return err }); err != nil {
			t.Fatal(err)
		}
		return changed
	}
	check := func(when string, want plan.Priority) {
		t.Helper()
		got, err := s.Load(ctx, d.Plan.Slug)
		if err != nil {
			t.Fatal(err)
		}
		listed, err := s.List(ctx)
		if err != nil || len(listed) != 1 {
			t.Fatalf("List: %+v, %v", listed, err)
		}
		if got.Plan.Priority != want || listed[0].Priority != want {
			t.Errorf("%s: Load %q, List %q, want %q", when, got.Plan.Priority, listed[0].Priority, want)
		}
	}

	check("a new plan", plan.PriorityMedium)
	first := lastChange()
	if !set(plan.PriorityHighest) {
		t.Error("raising it changed nothing")
	}
	if set(plan.PriorityHighest) {
		t.Error("setting the same priority reported a change")
	}
	check("raised", plan.PriorityHighest)

	tick()
	d.Plan.Priority, d.Plan.Title = "", "Renamed"
	save(t, s, d)
	check("after a save without one", plan.PriorityHighest)

	set(plan.PriorityLow)
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Undo(ctx, []string{lastChange()}, UndoStop); return err }); err != nil {
		t.Fatal(err)
	}
	check("after undo", plan.PriorityHighest)

	if err := s.Update(ctx, func(tx *Tx) error {
		old, err := tx.PlanAsOf(ctx, d.Plan.ID, first)
		if err == nil && old.Plan.Priority != plan.PriorityMedium {
			t.Errorf("as of its first change: %q, want medium", old.Plan.Priority)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Every blocker has a priority of its own: medium when it's new, set by
// SetBlockerPriority at any time, kept by a save of a document without one, as a push from markdown is, and put back by
// an undo. Waits on the same task share that task's blocker, and so its priority.
func TestBlockerPriority(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	save(t, s, planB())
	in := refsFixture(t)
	for i := range in.Blockers {
		in.Blockers[i].Priority = ""
	}
	d := save(t, s, in).Doc
	set := func(id string, p plan.Priority) (changed bool) {
		t.Helper()
		tick()
		if err := s.Update(ctx, func(tx *Tx) (err error) { changed, err = tx.SetBlockerPriority(ctx, id, p); return err }); err != nil {
			t.Fatal(err)
		}
		return changed
	}
	want := map[string]plan.Priority{}
	check := func(when string) {
		t.Helper()
		for _, b := range load(t, s, d.Plan.Slug).Blockers {
			if w := cmp.Or(want[b.ID], plan.PriorityMedium); b.Priority != w {
				t.Errorf("%s: %s %s is %q, want %q", when, b.Kind, b.Slug, b.Priority, w)
			}
		}
	}
	check("new")
	for i, b := range d.Blockers { // each kind, each by the ID its document has for it
		p := plan.Priorities[i%2]
		if !set(b.ID, p) || set(b.ID, p) {
			t.Errorf("%s: it didn't change once", b.Slug)
		}
		want[b.ID] = p
	}
	check("set")

	// An asked question keeps its text and its updated_at, which guards answers to it.
	q := d.Blockers[slices.IndexFunc(d.Blockers, func(b plan.Blocker) bool { return b.Kind.OnUser() })]
	var before, after string
	stamp := func(to *string) {
		if err := s.DB().QueryRow(`SELECT title || updated_at FROM blockers WHERE id = ?`, q.ID).Scan(to); err != nil {
			t.Fatal(err)
		}
	}
	stamp(&before)
	set(q.ID, plan.PriorityLow)
	want[q.ID] = plan.PriorityLow
	if stamp(&after); before != after {
		t.Errorf("setting a priority changed %q to %q", before, after)
	}

	tick()
	d.Plan.Title = "Renamed"
	for i := range d.Blockers {
		d.Blockers[i].Priority = ""
	}
	if d = save(t, s, d).Doc; d.Plan.Title != "Renamed" {
		t.Fatal("not saved")
	}
	check("after a save without any")

	d.Blockers[0].Priority = plan.PriorityLowest
	tick()
	d = save(t, s, d).Doc
	was := want[d.Blockers[0].ID]
	want[d.Blockers[0].ID] = plan.PriorityLowest
	check("after a save with one")
	var last string
	if err := s.DB().QueryRow(`SELECT max(id) FROM changes`).Scan(&last); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Undo(ctx, []string{last}, UndoStop); return err }); err != nil {
		t.Fatal(err)
	}
	want[d.Blockers[0].ID] = was
	check("after undo")

	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.SetBlockerPriority(ctx, d.Plan.ID, plan.PriorityLow); return err }); !errors.Is(err, ErrNotFound) {
		t.Errorf("an ID that's no blocker's: %v", err)
	}
}

// Two tasks that wait on the same task share its priority, whichever row sets it, and the priority goes along when both
// wait on another task instead.
func TestSharedWaitPriority(t *testing.T) {
	s, _ := openTemp(t)
	tick := fakeClock(s)
	save(t, s, planB())
	d := save(t, s, basic(t)).Doc
	first := d.Tasks[0]
	var waiting []plan.Task
	for _, x := range d.Tasks[1:] {
		if x.Kind.Or() == plan.KindTask && len(waiting) < 2 {
			waiting = append(waiting, x)
			d.Blockers = append(d.Blockers, plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(x.ID), BlockingTaskID: plan.NullID(first.ID), Kind: plan.BlockerTask})
		}
	}
	tick()
	d = save(t, s, d).Doc
	check := func(when string, want plan.Priority) {
		t.Helper()
		n := 0
		for _, b := range load(t, s, d.Plan.Slug).Blockers {
			if b.Kind == plan.BlockerTask {
				if n++; b.Priority != want {
					t.Errorf("%s: %s is %q, want %q", when, b.Slug, b.Priority, want)
				}
			}
		}
		if n != 2 {
			t.Fatalf("%s: %d waits, want 2", when, n)
		}
	}
	check("new", plan.PriorityMedium)
	d.Blockers[0].Priority = plan.PriorityHigh // and the other row still says medium
	tick()
	d = save(t, s, d).Doc
	check("one row set", plan.PriorityHigh)
	for i := range d.Blockers {
		d.Blockers[i].BlockingTaskID = planB11
	}
	tick()
	save(t, s, d)
	check("on another task", plan.PriorityHigh)
}

// A request's priority changes while an agent checks it, and the check is still saved: it leaves updated_at alone. Open
// pages see it all the same, as they do a blocker's on it.
func TestRequestPriority(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	fakeClock(s)
	do := func(fn func(tx *Tx) error) {
		t.Helper()
		if err := s.Update(ctx, fn); err != nil {
			t.Fatal(err)
		}
	}
	version := func() string {
		t.Helper()
		v, err := s.Version(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	var r Request
	body := "Look into it."
	do(func(tx *Tx) (err error) {
		if _, err := tx.CreateRequest(ctx, NewRequest{Body: &body}); err != nil {
			return err
		}
		r, err = tx.StartCheck(ctx, "1")
		return err
	})
	if r.Priority != plan.PriorityMedium {
		t.Errorf("a new request: %q", r.Priority)
	}
	seen := []string{version()}
	for _, p := range []plan.Priority{plan.PriorityHigh, plan.PriorityLow, plan.PriorityMedium} {
		do(func(tx *Tx) error {
			now, err := tx.Request(ctx, "1")
			if err != nil {
				return err
			}
			changed, err := tx.SetRequestPriority(ctx, now, p)
			if !changed {
				t.Errorf("%s: no change", p)
			}
			return err
		})
		if v := version(); v == seen[len(seen)-1] {
			t.Errorf("%s: an open page doesn't see it: %s", p, v)
		} else {
			seen = append(seen, v)
		}
	}
	do(func(tx *Tx) error {
		_, err := tx.SaveCheck(ctx, "1", r.UpdatedAt, Check{Proposal: []byte(`{"changes": []}`), Issues: []string{"**Which?**\n\n- A: x\n- B: y"}})
		return err
	})
	var asked Request
	if err := s.View(ctx, func(tx *Tx) (err error) { asked, err = tx.Request(ctx, "1"); return err }); err != nil {
		t.Fatal(err)
	}
	if len(asked.Blockers) != 1 {
		t.Fatalf("%+v", asked.Blockers)
	}
	before := version()
	do(func(tx *Tx) error {
		_, err := tx.SetBlockerPriority(ctx, asked.Blockers[0].ID, plan.PriorityHighest)
		return err
	})
	if version() == before {
		t.Error("an open page doesn't see a request's blocker ranked")
	}
}

// Two rows that wait on one task move to another that nothing waited on, and the first is raised too: the second, which
// only brings the old priority along, doesn't put it back.
func TestRetargetedWaitPriority(t *testing.T) {
	for _, raised := range []int{0, 1} {
		s, _ := openTemp(t)
		tick := fakeClock(s)
		save(t, s, planB())
		d := save(t, s, basic(t)).Doc
		first, n := d.Tasks[0], 0
		for _, x := range d.Tasks[1:] {
			if x.Kind.Or() == plan.KindTask && n < 2 {
				n++
				d.Blockers = append(d.Blockers, plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(x.ID), BlockingTaskID: plan.NullID(first.ID), Kind: plan.BlockerTask, Priority: plan.PriorityHigh})
			}
		}
		tick()
		d = save(t, s, d).Doc
		for i := range d.Blockers {
			d.Blockers[i].BlockingTaskID = planB11
		}
		d.Blockers[raised].Priority = plan.PriorityHighest
		tick()
		save(t, s, d)
		for _, b := range load(t, s, d.Plan.Slug).Blockers {
			if b.Kind == plan.BlockerTask && b.Priority != plan.PriorityHighest {
				t.Errorf("row %d raised: %s is %q, want highest", raised, b.Slug, b.Priority)
			}
		}
	}
}

// A wait's ID names the wait, also when the blocker of a task deleted since has the same one, as migration 00014 gave
// them.
func TestWaitPriorityAfterDelete(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	d := save(t, s, basic(t)).Doc
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB().ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for i, id := range []string{"old", "new", "waits1", "waits2"} {
		exec(`INSERT INTO tasks (id, plan_id, slug, title, kind, status, priority, created_at, updated_at) VALUES (?, ?, ?, 'x', 'todo', 'todo', 'medium', 't', 't')`, id, d.Plan.ID, fmt.Sprintf("todo-9%d", i))
	}
	exec(`INSERT INTO blockers (id, plan_id, watched_task_id, slug, title, kind, created_at, updated_at) VALUES ('w', ?1, 'old', 'task_1', '', 'task', 't', 't'), ('b', ?1, 'new', 'task_2', '', 'task', 't', 't')`, d.Plan.ID)
	exec(`INSERT INTO blocker_waits (id, plan_id, task_id, blocker_id, created_at, updated_at) VALUES ('w', ?1, 'waits1', 'b', 't', 't'), ('z', ?1, 'waits2', 'w', 't', 't')`, d.Plan.ID)
	exec(`DELETE FROM tasks WHERE id = 'old'`)
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.SetBlockerPriority(ctx, "w", plan.PriorityHighest); return err }); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"b": "highest", "w": "medium"} {
		var kind, got string
		if err := s.DB().QueryRowContext(ctx, `SELECT kind, priority FROM blockers WHERE id = ?`, id).Scan(&kind, &got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s blocker %s is %s, want %s", kind, id, got, want)
		}
	}
}

// The first change to a priority after the upgrade can be undone, though the history before it has none.
func TestUndoFirstPriority(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	d := save(t, s, withAction(t)).Doc
	if _, err := s.DB().Exec(`UPDATE change_items SET row = json_remove(row, '$.priority') WHERE entity IN ('plans', 'blockers')`); err != nil {
		t.Fatal(err)
	}
	tick()
	err := s.Update(ctx, func(tx *Tx) error {
		if _, err := tx.SetPlanPriority(ctx, d.Plan.ID, plan.PriorityHighest); err != nil {
			return err
		}
		_, err := tx.SetBlockerPriority(ctx, d.Blockers[0].ID, plan.PriorityLow)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var last string
	if err := s.DB().QueryRow(`SELECT max(id) FROM changes`).Scan(&last); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Undo(ctx, []string{last}, UndoStop); return err }); err != nil {
		t.Fatal(err)
	}
	got := load(t, s, d.Plan.Slug)
	if got.Plan.Priority != plan.PriorityMedium || got.Blockers[0].Priority != plan.PriorityMedium {
		t.Errorf("after undo: the plan is %q and the blocker %q, want medium", got.Plan.Priority, got.Blockers[0].Priority)
	}
}
