package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

// setStatus sets the demo plan's status, as plans update does.
func (f agentFixture) setStatus(s plan.PlanStatus) { f.t.Helper(); f.setStatusOf("demo", s) }

// setStatusOf sets a plan's status, as plans update does.
func (f agentFixture) setStatusOf(slug string, s plan.PlanStatus) {
	f.t.Helper()
	ctx := context.Background()
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, slug)
		if err != nil {
			return err
		}
		_, err = tx.SetPlanStatus(ctx, doc.Plan.ID, s)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

// TestPausedAnswers: pausing only hides a plan. An answer
// taken while it's paused goes to an agent at once, as on an active plan, and a run that was working when it paused
// keeps its reply.
func TestPausedAnswers(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.6")
	f.send("1.6")
	f.run(0) // still working when the plan pauses
	f.setStatus(plan.PlanPaused)

	f.clarify("1.1")
	if got := f.task("1.1"); got.Question.Submit != "clarify" {
		t.Fatalf("an answer on a paused plan: submit %q; want it sent as on an active plan", got.Question.Submit)
	}
	w := f.send("1.1")
	var out struct{ Refused []refused }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK || len(out.Refused) != 0 {
		t.Fatalf("Send on a paused plan: %d %s; want 1.1 sent", w.Code, w.Body)
	}
	f.wait("1.1 running, 1.6 running")
	f.run(0).reply(map[string]any{"reply": "So."})
	f.wait("1.1 running")
	if _, short := f.comments(); !strings.Contains(short, "> comment: So.") {
		t.Errorf("the reply of the run working when the plan paused wasn't kept:\n%s", short)
	}
}

// TestRequestsPaused: a request may pause an open plan and resume it; a paused
// plan takes the requests an active one does, but not a reopen; and a closed plan isn't paused, nor a paused one again.
func TestRequestsPaused(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	prompt := "" // the last check's
	carry := func(kind, slug, want string, changes ...any) store.Request {
		t.Helper()
		body := "Set it aside for now."
		n := f.newRequest(store.NewRequest{Kind: kind, Body: &body}, slug).Slug
		f.checkQueued()
		run := f.runFor(n)
		prompt = run.req.Prompt
		run.reply(proposing(changes...))
		return f.status(n, want)
	}
	if r := carry(store.RequestGeneral, "demo", store.StatusDone, change("plan_status", "plan", "demo", "status", "paused")); r.Status != store.StatusDone || f.load("demo").Plan.Status != plan.PlanPaused {
		t.Fatalf("pause: %s %v; plan %s", r.Status, r.Error, f.load("demo").Plan.Status)
	}
	if w := f.post("/api/requests", `{"kind": "reopen", "plans": ["demo"]}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "plan demo is paused: only a completed or archived plan is reopened") {
		t.Errorf("a reopen of a paused plan: %d %s", w.Code, w.Body)
	}
	if r := carry(store.RequestGeneral, "demo", "open/failed", change("plan_status", "plan", "demo", "status", "paused")); r.Error == nil || !strings.Contains(*r.Error, "the plan demo is paused already") {
		t.Errorf("paused again: %s %v", r.Status, r.Error)
	}
	if !strings.Contains(prompt, "- demo: Demo (paused)") {
		t.Errorf("the request agent's open plans don't list demo as paused:\n%s", prompt)
	}
	if r := carry(store.RequestUpdate, "demo", store.StatusDone, change("plan_status", "plan", "demo", "status", "active")); r.Status != store.StatusDone || f.load("demo").Plan.Status != plan.PlanActive {
		t.Errorf("resume: %s %v; plan %s", r.Status, r.Error, f.load("demo").Plan.Status)
	}
	f.setStatusOf("two", plan.PlanArchived)
	if r := carry(store.RequestGeneral, "two", "open/failed", change("plan_status", "plan", "two", "status", "paused")); r.Error == nil || !strings.Contains(*r.Error, "the plan two is archived: only an open plan is paused") {
		t.Errorf("a closed plan paused: %s %v", r.Status, r.Error)
	}
	if got := f.load("two").Plan.Status; got != plan.PlanArchived {
		t.Errorf("two is %s; want it still archived", got)
	}
}

// TestPauseResume: POST /api/plans/{slug}/status pauses and resumes a plan, and
// the page says since when it's paused; another status, the same one again, and a
// closed plan are refused; and the Activity page has the pause, with its change to undo.
func TestPauseResume(t *testing.T) {
	f := newAgentFixture(t)
	status := func(s string) (int, Page) {
		t.Helper()
		w := f.post("/api/plans/demo/status", `{"status": "`+s+`"}`)
		var p Page
		_ = json.Unmarshal(w.Body.Bytes(), &p)
		return w.Code, p
	}
	f.st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "pausing"}) // not grouped with adding the plan
	code, p := status("paused")
	if code != http.StatusOK || p.Status != plan.PlanPaused || p.PausedAt == nil || *p.PausedAt == "" {
		t.Fatalf("pause: %d, status %s, paused_at %v", code, p.Status, p.PausedAt)
	}
	at := *p.PausedAt
	if e := f.entries()[0]; len(e.Sentence) < 2 || e.Sentence[0].Text != "Paused the plan " || len(e.Changes) != 1 {
		t.Errorf("activity: %+v; want the pause, with its change to undo", e)
	}
	if got := f.page(); got.Status != plan.PlanPaused {
		t.Errorf("GET after pausing: %s", got.Status)
	}
	var page Page
	_ = json.Unmarshal(request(f.h, "GET", "/api/plans/demo", "localhost").Body.Bytes(), &page)
	if page.PausedAt == nil || *page.PausedAt != at {
		t.Errorf("paused_at from the history: %v, want %s", page.PausedAt, at)
	}
	w := f.post("/api/plans/demo/status", `{"status": "paused"}`)
	var again struct{ Page Page }
	if err := json.Unmarshal(w.Body.Bytes(), &again); err != nil || w.Code != http.StatusConflict || again.Page.PausedAt == nil || *again.Page.PausedAt != at {
		t.Errorf("paused again: %d, paused_at %v; want 409, with the page paused since %s", w.Code, again.Page.PausedAt, at)
	}
	if code, p := status("active"); code != http.StatusOK || p.Status != plan.PlanActive || p.PausedAt != nil {
		t.Fatalf("resume: %d, status %s, paused_at %v", code, p.Status, p.PausedAt)
	}
	for _, bad := range []string{"completed", "archived", "nonsense"} {
		if code, _ := status(bad); code != http.StatusBadRequest {
			t.Errorf("status %s: %d, want 400", bad, code)
		}
	}
	f.setStatus(plan.PlanCompleted)
	if code, _ := status("paused"); code != http.StatusConflict {
		t.Errorf("a completed plan paused: %d, want 409", code)
	}
}

// TestSubstate: an active plan's sub-state, worked out on the server; a
// paused or closed one has none.
func TestSubstate(t *testing.T) {
	listed := func(status plan.PlanStatus, yours, done, total int) ListedPlan {
		l := ListedPlan{StoredPlan: plan.StoredPlan{Plan: plan.Plan{Status: status}, Counts: plan.TaskCounts{Done: done, Total: total}}}
		for range yours {
			l.Yours = append(l.Yours, ListedYours{})
		}
		return l
	}
	for _, c := range []struct {
		l    ListedPlan
		want string
	}{
		{listed(plan.PlanActive, 1, 3, 3), SubstateWaitingOnYou}, // what waits on the user comes first
		{listed(plan.PlanActive, 0, 3, 3), SubstateFinished},
		{listed(plan.PlanActive, 0, 1, 3), SubstateInProgress},
		{listed(plan.PlanActive, 0, 0, 0), SubstateInProgress}, // no tasks yet
		{listed(plan.PlanPaused, 1, 3, 3), ""},
		{listed(plan.PlanCompleted, 0, 3, 3), ""},
		{listed(plan.PlanArchived, 0, 1, 3), ""},
	} {
		if got := substate(c.l); got != c.want {
			t.Errorf("%s, %d yours, %d of %d done: %q, want %q", c.l.Status, len(c.l.Yours), c.l.Counts.Done, c.l.Counts.Total, got, c.want)
		}
	}
}
