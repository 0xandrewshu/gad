package api

import (
	"context"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

// spinOff asks to spin tasks of a plan off.
func (f agentFixture) spinOff(slug string, tasks ...string) store.Request {
	f.t.Helper()
	var r store.Request
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		id, err := tx.PlanIDBySlug(context.Background(), slug)
		if err != nil {
			return err
		}
		doc, err := tx.LoadByID(context.Background(), id)
		if err != nil {
			return err
		}
		var ids []string
		for _, n := range tasks {
			for _, x := range doc.Tasks {
				if x.Slug == n {
					ids = append(ids, x.ID)
				}
			}
		}
		r, err = tx.CreateRequest(context.Background(), store.NewRequest{Kind: store.RequestSpinOff, Plans: []string{id}, Tasks: ids})
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// TestSpinOff: the picked tasks move to a new plan, the two plans are linked, what waited
// on a task waits on its copy, and the old plan stays open. A task the user didn't pick moves too when the check
// proposes it: any request may move tasks.
func TestSpinOff(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.addPlan("three")

	picked := f.spinOff("two", "1.3")
	f.checkQueued()
	f.runFor(picked.Slug).reply(proposing(
		change("new_plan", "title", "Later", "slug", "later-two"),
		change("move_task", "task", "two:1.3", "to_plan", "later-two"),
		change("move_task", "task", "two:1.5", "to_plan", "later-two"),
	))
	f.status(picked.Slug, store.RequestDone)
	if n := len(f.load("later-two").Tasks); n != 2 {
		t.Errorf("a task not picked: later-two has %d tasks, want 2", n)
	}

	r := f.spinOff("three", "1.3", "1.5")
	f.checkQueued()
	f.runFor(r.Slug).reply(proposing(
		change("new_plan", "title", "Later", "slug", "later"),
		change("move_task", "task", "three:1.3", "to_plan", "later"),
		change("move_task", "task", "three:1.5", "to_plan", "later"),
	))
	f.status(r.Slug, store.RequestDone)

	old, d := f.load("three"), f.load("later")
	if old.Plan.Status != plan.PlanActive || taskStatus(old, "1.3") != plan.StatusSkipped || taskStatus(old, "1.5") != plan.StatusSkipped || len(d.Tasks) != 2 {
		t.Fatalf("after: three %s, 1.3 %s, later has %d tasks", old.Plan.Status, taskStatus(old, "1.3"), len(d.Tasks))
	}
	related := countIf(old.Links, func(l plan.Link) bool { return l.Kind == plan.LinkRelated && string(l.ToPlanID) == d.Plan.ID })
	origin := countIf(d.Links, func(l plan.Link) bool { return l.Kind == plan.LinkOrigin && string(l.ToPlanID) == old.Plan.ID })
	if related != 1 || origin != 1 {
		t.Errorf("links: %d related from three, %d origin from later", related, origin)
	}
	// 1.4, a question left behind, waited on 1.3: now on its copy.
	var was, cp string
	for _, x := range old.Tasks {
		if x.Slug == "1.3" {
			was = x.ID
		}
	}
	for _, x := range d.Tasks {
		if x.Title == "Build it" {
			cp = x.ID
		}
	}
	onCopy := 0
	for _, w := range old.Waits {
		if string(w.BlockingTaskID) == was {
			t.Errorf("a wait still on the moved task: %+v", w)
		}
		if string(w.BlockingTaskID) == cp {
			onCopy++
		}
	}
	if onCopy != 1 {
		t.Errorf("%d waits of three on the copy of 1.3, want 1: %+v", onCopy, old.Waits)
	}
	for _, x := range []plan.Document{old, d} {
		if err := x.Validate(); err != nil {
			t.Errorf("%s: %v", x.Plan.Slug, err)
		}
	}
}

// countIf counts what matches.
func countIf[T any](xs []T, ok func(T) bool) int {
	n := 0
	for _, x := range xs {
		if ok(x) {
			n++
		}
	}
	return n
}

// TestSpinOffPromptNumbersNow: a spin-off's check is told the picked tasks by their numbers now, from
// their IDs: the body's are from when it was asked, and the plan may be renumbered since.
func TestSpinOffPromptNumbersNow(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	r := f.spinOff("two", "1.3", "1.5")
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		d, err := tx.Load(context.Background(), "two")
		if err != nil {
			return err
		}
		for i := range d.Tasks {
			if d.Tasks[i].Slug == "1.3" {
				d.Tasks[i].Slug = "1.9"
			}
		}
		_, err = tx.Save(context.Background(), d)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f.checkQueued()
	const want = "The tasks they picked, by their numbers now: 1.9 (asked as 1.3, renumbered since), 1.5\n"
	if p := f.runFor(r.Slug).req.Prompt; !strings.Contains(p, want) {
		t.Errorf("prompt lacks %q:\n%s", want, p)
	}
}
