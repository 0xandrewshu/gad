package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

// TestCombine: a combine makes a new plan with the plans' open tasks, each once, with their
// blockers; archives the plans; and undoes as one.
func TestCombine(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.addPlan("three")
	both := "Both"
	var r store.Request
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		var ids []string
		for _, s := range []string{"two", "three"} {
			id, err := tx.PlanIDBySlug(context.Background(), s)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		var err error
		r, err = tx.CreateRequest(context.Background(), store.NewRequest{Kind: store.RequestCombine, Plans: ids, NewTitle: &both})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	before := map[string]int{}
	for _, s := range []string{"two", "three"} {
		for _, b := range f.load(s).Blockers {
			if b.ResolvedAt == nil {
				before[string(b.Kind)]++
			}
		}
		before["waits"] += len(f.load(s).Waits)
	}
	changes := []any{change("new_plan", "title", "Ignored", "slug", "both", "body", "Do both.")}
	for _, s := range []string{"two", "three"} {
		for _, n := range []string{"1.1", "1.3", "1.4", "1.5"} { // 1.2 is left: gad moves it
			to := "both"
			if n == "1.5" {
				to = "" // one plan made: no need to name it
			}
			changes = append(changes, change("move_task", "task", s+":"+n, "to_plan", to))
		}
		changes = append(changes, change("plan_status", "plan", s, "status", "archived"))
	}
	changes = append(changes, change("note", "plan", "both", "title", "Combined", "body", "From two and three."))
	f.checkQueued()
	f.runFor(r.Slug).reply(proposing(changes...))
	f.status(r.Slug, store.RequestDone)

	d := f.load("both")
	if d.Plan.Title != "Both" || d.Plan.Objective == nil || *d.Plan.Objective != "Do both." || len(d.Phases) != 1 || len(d.Tasks) != 4 {
		t.Fatalf("the new plan: %+v, %d phases, %d tasks", d.Plan, len(d.Phases), len(d.Tasks))
	}
	if d.Tasks[3].Slug != "1.4" || d.Tasks[0].Title != "Build it" {
		t.Errorf("tasks: %s %q", d.Tasks[3].Slug, d.Tasks[0].Title)
	}
	after := map[string]int{"waits": len(d.Waits)}
	for _, b := range d.Blockers {
		if b.ResolvedAt == nil {
			after[string(b.Kind)]++
		}
	}
	origins := 0
	for _, l := range d.Links {
		if l.Kind == plan.LinkOrigin {
			origins++
		}
	}
	if fmt.Sprint(after) != fmt.Sprint(before) || origins != 2 {
		t.Errorf("new plan: %v, want %v as in the two; %d origin links", after, before, origins)
	}
	for _, s := range []string{"two", "three"} {
		old := f.load(s)
		if old.Plan.Status != plan.PlanArchived {
			t.Errorf("%s is %s", s, old.Plan.Status)
		}
		for _, x := range old.Tasks {
			if x.Status != plan.StatusSkipped {
				t.Errorf("%s:%s is %s", s, x.Slug, x.Status)
			}
		}
		for _, b := range old.Blockers {
			if b.ResolvedAt == nil {
				t.Errorf("%s: an open blocker stayed: %+v", s, b)
			}
		}
		if len(old.Waits) != 0 {
			t.Errorf("%s: waits stayed: %+v", s, old.Waits)
		}
		if err := old.Validate(); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	if err := d.Validate(); err != nil {
		t.Errorf("both: %v", err)
	}
	// What waits in the new plan waits on something in it.
	ids := map[string]bool{}
	for _, x := range d.Tasks {
		ids[x.ID] = true
	}
	for _, b := range d.Blockers {
		ids[b.ID] = true
	}
	for _, b := range d.Blockers {
		if b.BlockingTaskID != "" && !ids[string(b.BlockingTaskID)] {
			t.Errorf("a blocker waits outside the new plan: %+v", b)
		}
	}
	for _, w := range d.Waits {
		if !ids[w.On()] {
			t.Errorf("a wait is on something outside the new plan: %+v", w)
		}
	}

	// It undoes as one.
	err = f.st.Update(context.Background(), func(tx *store.Tx) error {
		ids, err := tx.RequestChanges(context.Background(), r.Slug)
		if err != nil {
			return err
		}
		_, _, err = tx.UndoRequest(context.Background(), ids, store.UndoStop, "")
		return err
	})
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if err := f.st.View(context.Background(), func(tx *store.Tx) error {
		_, err := tx.PlanIDBySlug(context.Background(), "both")
		if err == nil {
			t.Error("the new plan is still there")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if two := f.load("two"); two.Plan.Status != plan.PlanActive || taskStatus(two, "1.3") != plan.StatusBlocked {
		t.Errorf("after the undo: %s, 1.3 %s", two.Plan.Status, taskStatus(two, "1.3"))
	}

	// Other kinds don't make plans, and a task moves only to the plan the request makes.
	closing := f.newRequest(store.NewRequest{Kind: store.RequestClose}, "two")
	f.checkQueued()
	f.runFor(closing.Slug).reply(proposing(change("new_plan", "title", "X")))
	if q := f.status(closing.Slug, store.RequestFailed); !strings.Contains(*q.Error, "doesn't make plans") {
		t.Errorf("close: %s", *q.Error)
	}
}
