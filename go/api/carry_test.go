package api

import (
	"context"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

// load reads a plan.
func (f agentFixture) load(slug string) plan.Document {
	f.t.Helper()
	var d plan.Document
	if err := f.st.View(context.Background(), func(tx *store.Tx) (err error) { d, err = tx.Load(context.Background(), slug); return err }); err != nil {
		f.t.Fatal(err)
	}
	return d
}

func taskStatus(d plan.Document, slug string) plan.Status {
	return d.Tasks[slices.IndexFunc(d.Tasks, func(t plan.Task) bool { return t.Slug == slug })].Status
}

func change(op string, kv ...string) map[string]any {
	m := map[string]any{"op": op}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

func proposing(changes ...any) map[string]any {
	return map[string]any{"summary": "", "checks": []any{fine}, "changes": changes}
}

// TestCarryOut: with no issue, gad makes the proposed changes in one transaction, with steps and the request in the history,
// and undo takes them back; a change to a plan the request isn't about, or one that fails halfway, changes nothing; and a
// plan that changed since the check is checked again.
func TestCarryOut(t *testing.T) {
	f := newAgentFixture(t)
	for _, p := range []string{"two", "three", "four"} {
		f.addPlan(p)
	}
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.newRequest(store.NewRequest{Kind: store.RequestArchive}, "two")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "three")
	f.checkQueued()

	f.runFor("1").reply(proposing(
		change("task_status", "task", "demo:1.3", "status", "completed", "why", "abc123 built it"),
		change("todo", "plan", "demo", "title", "Update the README", "body", "README.md:12 names it."),
		change("note", "plan", "demo", "title", "Closing", "body", "Done on 4 Dec."),
		change("link", "plan", "demo", "to_plan", "two", "kind", "related"),
		change("plan_status", "plan", "demo", "status", "completed"),
	))
	f.status("1", store.RequestDone)
	d := f.load("demo")
	if d.Plan.Status != plan.PlanCompleted || taskStatus(d, "1.3") != plan.StatusCompleted || taskStatus(d, "todo-1") != plan.StatusTodo ||
		!slices.ContainsFunc(d.Notes, func(n plan.Note) bool { return n.Title == "Closing" }) || len(d.Links) != 1 {
		t.Errorf("after carrying out: %s %+v", d.Plan.Status, d.Links)
	}
	if _, said := f.requestNow("1"); len(said) != 6 || said[1] != "step: demo:1.3 Build it: status blocked → completed. Why: abc123 built it" {
		t.Errorf("steps: %q", said)
	}
	if e := f.entries()[0]; e.Request != "1" || e.Changes[0].Command != store.CommandCarryOut || e.Actor != "gad" {
		t.Errorf("activity: %+v", e)
	}

	// Not about the plan, and an error after a change that worked: nothing changes either time.
	f.runFor("2").reply(proposing(change("task_status", "task", "demo:1.1", "status", "completed")))
	if r := f.status("2", store.RequestFailed); !strings.Contains(*r.Error, "isn't about plan demo") {
		t.Errorf("another plan: %s", *r.Error)
	}
	f.runFor("3").reply(proposing(
		change("task_status", "task", "three:1.3", "status", "completed"),
		change("task_status", "task", "three:9.9", "status", "completed"),
	))
	if r := f.status("3", store.RequestFailed); !strings.Contains(*r.Error, "change 2 (task_status): no task three:9.9") {
		t.Errorf("halfway: %s", *r.Error)
	}
	if got := taskStatus(f.load("three"), "1.3"); got != plan.StatusBlocked {
		t.Errorf("a failed request changed 1.3: %s", got)
	}
	for _, bad := range []map[string]any{
		change("plan_status", "plan", "four", "status", "archived"), // a close completes
		change("new_plan", "slug", "x", "title", "X"),
		change("rename", "plan", "four"),
		change("link", "plan", "demo", "to_plan", "four", "kind", "related"), // a plan the request isn't about
		change("blocker", "task", "demo:1.3", "waits_on", "four:1.1"),        // as above
	} {
		n := f.newRequest(store.NewRequest{Kind: store.RequestClose}, "four").Slug
		f.checkQueued()
		f.runFor(n).reply(proposing(bad))
		if r := f.status(n, store.RequestFailed); f.load("four").Plan.Status != plan.PlanActive {
			t.Errorf("%v changed four: %v", bad, r.Error)
		}
	}

	// The plan changes while the agent checks: it's checked again.
	n := f.newRequest(store.NewRequest{Kind: store.RequestClose}, "four").Slug
	f.checkQueued()
	first := f.runFor(n)
	_ = f.st.Update(context.Background(), func(tx *store.Tx) error {
		d, err := tx.Load(context.Background(), "four")
		if err != nil {
			return err
		}
		d.Plan.Title = "Four, renamed"
		_, err = tx.Save(context.Background(), d)
		return err
	})
	first.reply(proposing(change("plan_status", "plan", "four", "status", "completed")))
	f.status(n, store.RequestQueued)
	f.checkQueued()
	second := f.runFor(n)
	for second == first {
		second = f.runFor(n)
	}
	second.reply(proposing(change("plan_status", "plan", "four", "status", "completed")))
	f.status(n, store.RequestDone)

	// Undo takes back all that request 1 changed.
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		ids, err := tx.RequestChanges(context.Background(), "1")
		if err != nil {
			return err
		}
		_, _, err = tx.UndoRequest(context.Background(), ids, store.UndoStop, "")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if d := f.load("demo"); d.Plan.Status != plan.PlanActive || taskStatus(d, "1.3") != plan.StatusBlocked || len(d.Links) != 0 {
		t.Errorf("after the undo: %s %s", d.Plan.Status, taskStatus(d, "1.3"))
	}
	if r, _ := f.requestNow("1"); r.Status != store.RequestDone {
		t.Errorf("the undone request is %s", r.Status)
	}
}

// TestCarryOutParent: closing a plan may write a section in its parent, and in no other plan.
func TestCarryOutParent(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("kid")
	f.addPlan("other")
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		d, err := tx.Load(context.Background(), "kid")
		if err != nil {
			return err
		}
		parent, err := tx.PlanIDBySlug(context.Background(), "demo")
		if err != nil {
			return err
		}
		d.Links = append(d.Links, plan.Link{ID: plan.NewID(), PlanID: d.Plan.ID, ToPlanID: plan.NullID(parent), Kind: plan.LinkOrigin})
		_, err = tx.Save(context.Background(), d)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "kid")
	f.checkQueued()
	f.runFor("1").reply(proposing(
		change("note", "plan", "demo", "title", "Child Plan: Kid", "body", "It's done."),
		change("plan_status", "plan", "kid", "status", "completed"),
	))
	f.status("1", store.RequestDone)
	if d := f.load("demo"); !slices.ContainsFunc(d.Notes, func(n plan.Note) bool { return n.Title == "Child Plan: Kid" }) {
		t.Error("no section in the parent")
	}
	f.addPlan("kid2")
	f.newRequest(store.NewRequest{Kind: store.RequestArchive}, "kid2")
	f.checkQueued()
	f.runFor("2").reply(proposing(change("note", "plan", "other", "title", "Child Plan: Kid", "body", "x")))
	if r := f.status("2", store.RequestFailed); !strings.Contains(*r.Error, "nor about a plan that it's the parent of") {
		t.Errorf("another plan: %s", *r.Error)
	}

	// an origin link lets only a close or archive write in the parent, and only a parent in the
	// same repo.
	for i, c := range []struct {
		kind, repo string
		plans      []string
	}{
		{store.RequestSpinOff, "", []string{"kid3"}},
		{store.RequestClose, "github.com/acme/elsewhere", []string{"kid4"}},
	} {
		f.addPlan(c.plans[0])
		f.childOf(c.plans[0], "demo", c.repo)
		in := store.NewRequest{Kind: c.kind}
		if c.kind == store.RequestSpinOff {
			in.Tasks = []string{f.load(c.plans[0]).Tasks[0].ID}
		}
		n := f.newRequest(in, c.plans[0]).Slug
		f.checkQueued()
		f.runFor(n).reply(proposing(change("note", "plan", "demo", "title", "Child Plan: "+c.plans[0], "body", "x")))
		if r := f.status(n, store.RequestFailed); !strings.Contains(*r.Error, "nor about a plan that it's the parent of") {
			t.Errorf("case %d: %s", i, *r.Error)
		}
	}
}

// childOf gives a plan an origin link to parent, and the parent the repo it's from when repo isn't "".
func (f agentFixture) childOf(slug, parent, repo string) {
	f.t.Helper()
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		d, err := tx.Load(context.Background(), slug)
		if err != nil {
			return err
		}
		to, err := tx.PlanIDBySlug(context.Background(), parent)
		if err != nil {
			return err
		}
		d.Links = append(d.Links, plan.Link{ID: plan.NewID(), PlanID: d.Plan.ID, ToPlanID: plan.NullID(to), Kind: plan.LinkOrigin})
		if _, err := tx.Save(context.Background(), d); err != nil {
			return err
		}
		if repo == "" {
			return nil
		}
		return tx.SetPlanOrigin(context.Background(), to, repo, "", "")
	})
	if err != nil {
		f.t.Fatal(err)
	}
}
