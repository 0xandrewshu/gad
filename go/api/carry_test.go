package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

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
	f.status("1", store.StatusDone)
	d := f.load("demo")
	if d.Plan.Status != plan.PlanCompleted || taskStatus(d, "1.3") != plan.StatusCompleted || taskStatus(d, "todo-1") != plan.StatusTodo ||
		!slices.ContainsFunc(d.Artifacts, func(a plan.Artifact) bool { return a.Title == "Closing" && a.Kind == plan.ArtifactNote }) || len(d.Links) != 1 {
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
	if r := f.status("2", "open/failed"); !strings.Contains(*r.Error, "isn't about plan demo") {
		t.Errorf("another plan: %s", *r.Error)
	}
	f.runFor("3").reply(proposing(
		change("task_status", "task", "three:1.3", "status", "completed"),
		change("task_status", "task", "three:9.9", "status", "completed"),
	))
	if r := f.status("3", "open/failed"); !strings.Contains(*r.Error, "change 2 (task_status): no task three:9.9") {
		t.Errorf("halfway: %s", *r.Error)
	}
	if got := taskStatus(f.load("three"), "1.3"); got != plan.StatusBlocked {
		t.Errorf("a failed request changed 1.3: %s", got)
	}
	for _, bad := range []map[string]any{
		change("plan_status", "plan", "four", "status", "active"), // a close completes or archives
		change("rename", "plan", "four"),
		change("link", "plan", "demo", "to_plan", "four", "kind", "related"), // a plan the request isn't about
		change("blocker", "task", "demo:1.3", "waits_on", "four:1.1"),        // as above
	} {
		n := f.newRequest(store.NewRequest{Kind: store.RequestClose}, "four").Slug
		f.checkQueued()
		f.runFor(n).reply(proposing(bad))
		if r := f.status(n, "open/failed"); f.load("four").Plan.Status != plan.PlanActive {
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
	f.status(n, "review/queued")
	f.checkQueued()
	second := f.runFor(n)
	for second == first {
		second = f.runFor(n)
	}
	second.reply(proposing(change("plan_status", "plan", "four", "status", "completed")))
	f.status(n, store.StatusDone)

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
	if r, _ := f.requestNow("1"); r.Status != store.StatusDone {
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
	f.status("1", store.StatusDone)
	if d := f.load("demo"); !slices.ContainsFunc(d.Artifacts, func(a plan.Artifact) bool {
		return a.Title == "Child Plan: Kid" && a.Kind == plan.ArtifactNote && a.Target == "notes/demo-child-plan-kid.md"
	}) {
		t.Errorf("no note in the parent: %+v", d.Artifacts)
	} else {
		a := d.Artifacts[slices.IndexFunc(d.Artifacts, func(a plan.Artifact) bool { return a.Title == "Child Plan: Kid" })]
		var text *string
		if err := f.st.View(context.Background(), func(tx *store.Tx) (err error) { text, err = tx.ArtifactText(context.Background(), a.ID); return err }); err != nil || text == nil || *text != "It's done.\n" {
			t.Errorf("the note's text: %v %v", text, err)
		}
	}
	f.addPlan("kid2")
	f.newRequest(store.NewRequest{Kind: store.RequestArchive}, "kid2")
	f.checkQueued()
	f.runFor("2").reply(proposing(change("note", "plan", "other", "title", "Child Plan: Kid", "body", "x")))
	if r := f.status("2", "open/failed"); !strings.Contains(*r.Error, "nor about a plan that it's the parent of") {
		t.Errorf("another plan: %s", *r.Error)
	}

	// An origin link lets a request write only in a parent in the same repo.
	for i, c := range []struct {
		kind, repo string
		plans      []string
	}{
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
		if r := f.status(n, "open/failed"); !strings.Contains(*r.Error, "nor about a plan that it's the parent of") {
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

// TestCloseArchives: a close whose check finds the work was never done can archive the plan instead, as the user chose
// in answer to its question; an archive can complete one whose work is all done.
func TestCloseArchives(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.newRequest(store.NewRequest{Kind: store.RequestArchive}, "two")
	f.checkQueued()
	f.runFor("1").reply(proposing(change("plan_status", "plan", "demo", "status", "archived")))
	f.runFor("2").reply(proposing(change("plan_status", "plan", "two", "status", "completed")))
	f.status("1", store.StatusDone)
	f.status("2", store.StatusDone)
	if a, c := f.load("demo").Plan.Status, f.load("two").Plan.Status; a != plan.PlanArchived || c != plan.PlanCompleted {
		t.Errorf("demo %s, two %s", a, c)
	}
}

// TestReopen: a reopen is about closed plans only; its check sets the plan active again, and can take a
// skipped task up again, as 🚫 when it still waits on an open blocker. A request in words can name a closed plan too;
// a close can't.
func TestReopen(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.newRequest(store.NewRequest{Kind: store.RequestArchive}, "two")
	f.checkQueued()
	f.runFor("1").reply(proposing(
		change("task_status", "task", "two:1.3", "status", "skipped"),
		change("plan_status", "plan", "two", "status", "archived"),
	))
	f.status("1", store.StatusDone)

	if w := f.post("/api/requests", `{"kind": "reopen", "plans": ["demo"]}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "only a completed or archived plan is reopened") {
		t.Errorf("an active plan: %d %s", w.Code, w.Body)
	}
	if w := f.post("/api/requests", `{"kind": "close", "plans": ["two"]}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "is archived already") {
		t.Errorf("a close of a closed plan: %d %s", w.Code, w.Body)
	}
	w := f.post("/api/requests", `{"action": "Reopen", "plans": ["two"]}`)
	var made struct{ Request store.Request }
	if err := json.Unmarshal(w.Body.Bytes(), &made); err != nil || w.Code != http.StatusCreated || made.Request.Kind != store.RequestReopen || made.Request.Title != "Reopen: Demo" {
		t.Fatalf("reopen: %d %s", w.Code, w.Body)
	}
	f.checkQueued()
	run := f.runFor(made.Request.Slug)
	if !strings.Contains(run.req.Prompt, "To reopen a closed plan, check:") {
		t.Errorf("prompt:\n%s", run.req.Prompt)
	}
	run.reply(proposing(
		change("plan_status", "plan", "two", "status", "active"),
		change("task_status", "task", "two:1.3", "status", "todo"),
		change("note", "plan", "two", "title", "Reopened", "body", "The user wants it back."),
	))
	f.status(made.Request.Slug, store.StatusDone)
	if d := f.load("two"); d.Plan.Status != plan.PlanActive || taskStatus(d, "1.3") != plan.StatusBlocked { // 1.3 still waits on 1.1's question
		t.Errorf("after: %s, 1.3 %s", d.Plan.Status, taskStatus(d, "1.3"))
	}
}

// TestCheckLinksPlans: the agent of a request in words names a plan the words are about; gad links it, checks again with
// it in full, and the request may then change it. It links once, and never a plan that the user took off.
func TestCheckLinksPlans(t *testing.T) {
	f := newAgentFixture(t)
	for _, p := range []string{"two", "three"} {
		f.addPlan(p)
	}
	naming := func(reply map[string]any, plans ...string) map[string]any {
		reply["plans"] = plans
		return reply
	}
	plansOf := func(n string) []string {
		var out []string
		for _, p := range f.requestPage(n).Request.Plans {
			out = append(out, p.PlanSlug)
		}
		return out
	}
	ask := "Mark 1.3 of two done."
	f.newRequest(store.NewRequest{Kind: store.RequestGeneral, Body: &ask}, "demo")
	f.checkQueued()
	if p := f.runFor("1").req.Prompt; !strings.Contains(p, "name its slug in plans") || !strings.Contains(p, "- two: ") {
		t.Errorf("the first prompt: %s", p)
	}
	first := f.runFor("1")
	first.reply(naming(proposing(), "two", "nope", "demo"))
	f.status("1", "review/queued")
	if got := plansOf("1"); !slices.Equal(got, []string{"demo", "two"}) {
		t.Fatalf("plans: %q", got)
	}
	// The first run may still be ending, so look until the second has started.
	for i := 0; f.runFor("1") == first; i++ {
		if i == 300 {
			t.Fatal("no second check")
		}
		f.checkQueued()
		time.Sleep(10 * time.Millisecond)
	}
	if p := f.runFor("1").req.Prompt; !strings.Contains(p, "# Plan two") || !strings.Contains(p, "Name no more in plans") {
		t.Errorf("the second prompt: %s", p)
	}
	// A second pass links nothing more, and its changes are made.
	f.runFor("1").reply(naming(proposing(change("task_status", "task", "two:1.3", "status", "completed")), "three"))
	f.status("1", store.StatusDone)
	if got := taskStatus(f.load("two"), "1.3"); got != plan.StatusCompleted {
		t.Errorf("two:1.3 is %s", got)
	}
	if got := plansOf("1"); !slices.Equal(got, []string{"demo", "two"}) {
		t.Errorf("plans after the second pass: %q", got)
	}

	// One the user took off isn't linked again: the check is saved as it is.
	if w := f.post("/api/requests", `{"kind": "update", "plans": ["demo", "three"], "body": "Tidy up."}`); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := f.post("/api/requests/2/plans/three/remove", `{}`); w.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
	f.checkQueued()
	if p := f.runFor("2").req.Prompt; !strings.Contains(p, "took the plan three off") {
		t.Errorf("the prompt after a removal: %s", p)
	}
	f.runFor("2").reply(naming(proposing(), "three"))
	f.status("2", store.StatusDone)
	if got := plansOf("2"); !slices.Equal(got, []string{"demo"}) {
		t.Errorf("plans: %q", got)
	}

	// A plan that a close has to itself can't be linked: the request fails, and says why.
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "three")
	f.newRequest(store.NewRequest{Kind: store.RequestGeneral, Body: &ask}, "demo")
	f.checkQueued()
	f.runFor("4").reply(naming(proposing(), "three"))
	if r := f.status("4", "open/failed"); !strings.Contains(*r.Error, "plan three, which request 3 has to itself") {
		t.Errorf("held: %s", *r.Error)
	}
}
