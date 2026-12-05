package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"gad/internal/agent"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// request makes a request about a plan, as gad requests create does.
func (f agentFixture) newRequest(in store.NewRequest, slug string) store.Request {
	f.t.Helper()
	var r store.Request
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		id, err := tx.PlanIDBySlug(context.Background(), slug)
		if err != nil {
			return err
		}
		in.Plans = []string{id}
		r, err = tx.CreateRequest(context.Background(), in)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// requestNow reads a request, with its comments as "kind verdict: first line".
func (f agentFixture) requestNow(slug string) (store.Request, []string) {
	f.t.Helper()
	var r store.Request
	var said []string
	err := f.st.View(context.Background(), func(tx *store.Tx) (err error) {
		if r, err = tx.Request(context.Background(), slug); err != nil {
			return err
		}
		cs, err := tx.RequestComments(context.Background(), r.ID)
		for _, c := range cs {
			v := ""
			if c.Verdict != nil {
				v = " " + *c.Verdict
			}
			line, _, _ := strings.Cut(c.Body, "\n")
			said = append(said, string(c.Kind)+v+": "+line)
		}
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return r, said
}

// status waits for a request to have a status.
func (f agentFixture) status(slug, want string) store.Request {
	f.t.Helper()
	var r store.Request
	for range 300 {
		if r, _ = f.requestNow(slug); r.Status == want {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	why := ""
	if r.Error != nil {
		why = *r.Error
	}
	f.t.Fatalf("request %s is %s (%s), want %s", slug, r.Status, why, want)
	return r
}

func (f agentFixture) addPlan(slug string) {
	f.t.Helper()
	doc, _, err := mdplan.Parse([]byte(demo), slug, plan.NewID)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.st.Save(context.Background(), doc); err != nil {
		f.t.Fatal(err)
	}
}

// runFor waits for the check of a request to start, and returns its latest. Two start at once, in either order.
func (f agentFixture) runFor(slug string) *fakeRun {
	f.t.Helper()
	for range 300 {
		f.runner.mu.Lock()
		for i := len(f.runner.runs) - 1; i >= 0; i-- {
			if r := f.runner.runs[i]; strings.Contains(r.req.Prompt, "request "+slug+":") {
				f.runner.mu.Unlock()
				return r
			}
		}
		f.runner.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("no check of request %s", slug)
	return nil
}

func (f agentFixture) checkQueued() {
	f.t.Helper()
	if err := f.agents.checkQueued(context.Background(), f.st); err != nil {
		f.t.Fatal(err)
	}
}

var fine = map[string]any{"title": "Tasks", "verdict": "fine", "evidence": "All done."}

// TestRequestChecks: two checks at a time; each result is saved as comments, with the proposal; a reply that asks without
// options fails the check; a check that only checks ends checked; and the agent gets the plan and what gad knows.
func TestRequestChecks(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.addPlan("three")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.newRequest(store.NewRequest{Kind: store.RequestArchive, CheckOnly: true}, "two")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "three")
	f.checkQueued()
	first, second := f.runFor("1"), f.runFor("2")
	f.status("1", store.RequestChecking)
	if r, _ := f.requestNow("3"); r.Status != store.RequestQueued {
		t.Errorf("a third check started: %s", r.Status)
	}
	f.checkQueued() // nothing new: the queued one waits for room
	if !strings.Contains(first.req.Prompt, "request 1: Close: Demo (kind close)") || !strings.Contains(first.req.Prompt, "### 1.1 — Keep it?") ||
		!strings.Contains(first.req.Prompt, "- Other plans that point at it: none") || first.req.Schema != checkSchema {
		t.Errorf("prompt:\n%s", first.req.Prompt)
	}

	first.reply(map[string]any{"summary": "Nearly done.", "checks": []any{
		fine,
		map[string]any{"title": "1.2 is done", "verdict": "fix", "evidence": "abc123 has it."},
		map[string]any{"title": "Dependabot", "verdict": "ask", "evidence": "3 alerts.", "question": map[string]any{
			"why": "They're open.", "options": []any{map[string]any{"key": "A", "text": "Close anyway"}, map[string]any{"key": "B", "text": "Wait"}}, "recommendation": "B",
		}},
	}, "changes": []any{map[string]any{"op": "task_status", "task": "demo:1.2", "status": "completed"}}})
	r := f.status("1", store.RequestWaiting)
	_, said := f.requestNow("1")
	if strings.Join(said, "\n") != "check fine: **Summary**\ncheck fine: **Tasks**\ncheck fix: **1.2 is done**\nissue: **Dependabot**" ||
		!strings.Contains(string(r.Proposal), `"op":"task_status"`) || r.CheckSession == nil || *r.CheckSession != "run-session" || r.Plans[0].PlanVersion == nil {
		t.Errorf("after the check: %+v\n%s", r, said)
	}

	third := f.runFor("3") // room again
	second.reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{}})
	if r := f.status("2", store.RequestChecked); r.FinishedAt == nil {
		t.Errorf("check only: %+v", r)
	}
	third.reply(map[string]any{"summary": "", "checks": []any{
		map[string]any{"title": "Which?", "verdict": "ask", "evidence": "x"},
		map[string]any{"title": "Keep?", "verdict": "ask", "evidence": "y", "question": map[string]any{
			"why": "W.", "options": []any{map[string]any{"key": "A", "text": "Keep"}, map[string]any{"key": "B", "text": "Drop"}}, "recommendation": "b: Drop",
		}},
	}, "changes": []any{}})
	f.status("3", store.RequestWaiting) // an ask without options is answered in words
	if _, said := f.requestNow("3"); len(said) != 2 || said[0] != "issue: **Which?**" {
		t.Errorf("asks: %q", said)
	}
	if p := f.requestPage("3"); !strings.HasSuffix(p.Issues[0].Body, "Evidence: x\n") || !strings.HasSuffix(p.Issues[1].Body, "- B: Drop\n\nRecommendation: B.") {
		t.Errorf("issues: %q", []string{p.Issues[0].Body, p.Issues[1].Body})
	}
}

// TestRequestCheckEnds: an agent that fails fails the request, a cancelled request stops its check, and a check that a gad
// which stopped had started starts again.
func TestRequestCheckEnds(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "two")
	f.checkQueued()
	f.runFor("1").fail(agent.UsageLimit)
	two := f.runFor("2")
	if r := f.status("1", store.RequestFailed); !strings.Contains(*r.Error, "usage_limit") {
		t.Errorf("failed: %v", *r.Error)
	}

	// The user cancels 2 while it's checked.
	f.status("2", store.RequestChecking)
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		_, err := tx.SetRequestStatus(context.Background(), "2", store.RequestCancelled, "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.checkQueued()
	select {
	case <-two.ended:
	case <-time.After(3 * time.Second):
		t.Fatal("the check of a cancelled request goes on")
	}
	if r, said := f.requestNow("2"); r.Status != store.RequestCancelled || len(said) != 0 {
		t.Errorf("after the stop: %s %v", r.Status, said)
	}

	// gad stops while 3 is checked, and starts again.
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "two")
	f.checkQueued()
	cut := f.runFor("3")
	f.status("3", store.RequestChecking)
	f.agents.Close()
	again := NewAgents(f.agents.AgentConfig)
	t.Cleanup(again.Close)
	if err := again.checkQueued(context.Background(), f.st); err != nil {
		t.Fatal(err)
	}
	for f.runFor("3") == cut {
		time.Sleep(10 * time.Millisecond)
	}
	f.runFor("3").reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{}})
	f.status("3", store.RequestDone) // checked, and with nothing in the way carried out
	if _, said := f.requestNow("3"); len(said) != 2 {
		t.Errorf("after a restart: %v", said)
	}
}
