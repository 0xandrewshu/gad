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

// TestUndoByAgent: when later work is in the way, the dialog can ask an agent, which gets what's
// in the way, and gad undoes as it says, all at once. When nothing is in the way anymore, gad undoes it with no agent.
func TestUndoByAgent(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.checkQueued()
	f.runFor("1").reply(proposing(
		change("todo", "plan", "demo", "title", "Update the README"),
		change("plan_status", "plan", "demo", "status", "completed"),
	))
	f.status("1", store.StatusDone)
	ids := f.requestPage("1").Changes
	f.edit("todo-1", func(t *plan.Task) { t.Title = "Update the README and the docs" }) // later work, in the way of the undo

	body, _ := json.Marshal(map[string]any{"changes": ids, "title": "Undo: request 1", "dry_run": true})
	var preview Undone
	if w := f.post("/api/undo", string(body)); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &preview) != nil || len(preview.Conflicts) == 0 || !preview.CanAsk {
		t.Fatalf("dry run: %d %s", w.Code, w.Body)
	}
	body, _ = json.Marshal(map[string]any{"changes": ids, "title": "Undo: request 1"})
	if w := f.post("/api/undo/ask", `{"changes": []}`); w.Code != http.StatusBadRequest {
		t.Errorf("no changes: %d", w.Code)
	}
	if w := f.post("/api/undo/ask", string(body)); w.Code != http.StatusCreated {
		t.Fatalf("ask: %d %s", w.Code, w.Body)
	}
	if w := f.post("/api/undo/ask", string(body)); w.Code != http.StatusConflict {
		t.Errorf("asked twice: %d %s", w.Code, w.Body)
	}
	if r := f.requestPage("2").Request; r.Priority != plan.PriorityMedium {
		t.Errorf("the request has priority %q, want medium", r.Priority)
	}
	asked := 0
	for _, e := range f.entries() {
		if e.UndoAsk == "2" {
			asked++
		}
	}
	if asked == 0 || f.requestPage("1").UndoAsk != "2" {
		t.Errorf("not marked as asked: %d entries", asked)
	}

	f.checkQueued()
	run := f.runFor("2")
	if p := run.req.Prompt; !strings.Contains(p, "# What's in the way") || !strings.Contains(p, "demo:todo-1") || !strings.Contains(p, "Never undo part of it") {
		t.Errorf("prompt:\n%s", p)
	}
	run.reply(proposing(change("undo", "status", "later", "why", "1.3 was skipped since: keep that")))
	f.status("2", store.StatusDone)
	d := f.load("demo")
	if d.Plan.Status == plan.PlanCompleted || taskStatus(d, "todo-1") != plan.StatusTodo {
		t.Errorf("after the undo: %s, todo-1 %q", d.Plan.Status, taskStatus(d, "todo-1"))
	}
	if p := f.requestPage("1"); p.UndoneBy != "2" || p.UndoAsk != "" {
		t.Errorf("request 1: undone by %q, asked %q", p.UndoneBy, p.UndoAsk)
	}

	// An undo op in any other kind of request fails it.
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "two")
	f.checkQueued()
	f.runFor("3").reply(proposing(change("undo", "status", "later")))
	if r := f.status("3", "open/failed"); !strings.Contains(*r.Error, "only a request to undo undoes") {
		t.Errorf("undo in a close: %s", *r.Error)
	}

	// Nothing in the way: no agent.
	var ask store.Request
	err := f.st.Update(context.Background(), func(tx *store.Tx) (err error) {
		ask, err = tx.AskUndo(context.Background(), []string{f.entries()[0].Changes[0].ID}, "")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f.runner.mu.Lock()
	runs := len(f.runner.runs)
	f.runner.mu.Unlock()
	f.checkQueued()
	r := f.status(ask.Slug, store.StatusDone)
	f.runner.mu.Lock()
	defer f.runner.mu.Unlock()
	if len(f.runner.runs) != runs || r.Title != "Undo: 1 change" {
		t.Errorf("undone alone: %d runs, %q", len(f.runner.runs)-runs, r.Title)
	}
}
