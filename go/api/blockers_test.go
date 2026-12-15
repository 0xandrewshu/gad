package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// TestBlockers: the Blockers page gets every active plan's tags, and its questions and actions that aren't settled, and
// nothing of a completed or a paused plan, though both have open questions. An active plan with none is there for the filters.
func TestBlockers(t *testing.T) {
	f := newFixture(t)
	for slug, status := range map[string]plan.PlanStatus{"done": plan.PlanCompleted, "held": plan.PlanPaused} {
		doc, _, err := mdplan.Parse([]byte(demo), slug, plan.NewID)
		if err != nil {
			t.Fatal(err)
		}
		doc.Plan.Status = status
		if _, err := f.st.Save(context.Background(), doc); err != nil {
			t.Fatal(err)
		}
	}
	quiet, _, err := mdplan.Parse([]byte("# Quiet\n\n## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|---|---|---|---|\n|| **Phase 1: First** ||||\n| 1.1 | Build it | ⬜ TODO | Medium | |\n\n## Blockers\n\n| Task | Waits on | Kind | Note | State |\n|---|---|---|---|---|\n\n## Links\n\n| From | Kind | To | Note |\n|---|---|---|---|\n"), "quiet", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Save(context.Background(), quiet); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// Close the action, which is then settled.
	err = f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		at := "2026-12-05T09:00:00.000000Z"
		i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Kind == plan.BlockerAction })
		doc.Blockers[i].ResolvedAt = &at
		_, err = tx.Save(ctx, doc)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	err = f.st.Update(ctx, func(tx *store.Tx) error { // for the page's Tags menu
		doc, err := tx.Load(ctx, "demo")
		if err == nil {
			_, err = tx.SetPlanTags(ctx, doc.Plan.ID, []string{"ui"})
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	w := request(f.h, "GET", "/api/blockers", "localhost")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/blockers: %d %s", w.Code, w.Body)
	}
	var got struct{ Plans []BlockersPlan }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(got.Plans, func(a, b BlockersPlan) int { return strings.Compare(a.Slug, b.Slug) })
	if len(got.Plans) != 2 || got.Plans[0].Slug != "demo" || got.Plans[0].Title != "Demo" || !slices.Equal(got.Plans[0].Tags, []string{"ui"}) || got.Plans[1].Slug != "quiet" {
		t.Fatalf("plans = %+v; want the active demo and quiet plans, not done (completed) or held (paused)", got.Plans)
	}
	p, want := got.Plans[0], f.page()
	if p.Summaries[want.Questions[0].Slug] != "Why." {
		t.Errorf("summaries = %v; want the first question's background, \"Why.\"", p.Summaries)
	}
	if len(p.Questions) != len(want.Questions) || len(p.Questions) == 0 || len(p.Actions) != 0 {
		t.Errorf("got %d questions, %d actions; want %d, and not the closed action", len(p.Questions), len(p.Actions), len(want.Questions))
	}
	if q := got.Plans[1]; q.Questions == nil || q.Actions == nil || q.Work == nil || len(q.Questions)+len(q.Actions) != 0 {
		t.Errorf("quiet = %+v; want empty lists, not null", q)
	}
	yours := 0
	for _, q := range p.Questions {
		if q.Status == plan.StatusTodo {
			yours++
		}
	}
	if n := blockersCount(t, f.h); yours == 0 || n != yours {
		t.Errorf("count = %d, want %d: the questions that wait on nothing", n, yours)
	}
}

// blockersCount is what GET /api/blockers/count answers.
func blockersCount(t *testing.T, h http.Handler) int {
	t.Helper()
	w := request(h, "GET", "/api/blockers/count", "localhost")
	var got struct{ Count int }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("GET /api/blockers/count: %d %s (%v)", w.Code, w.Body, err)
	}
	return got.Count
}

// TestBlockersRequests: the Blockers page gets the blockers of open requests that wait on the user, with the repos and tags of the
// request's plans, and the list of requests counts the ones that aren't settled. A finished request has none in either.
func TestBlockersRequests(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	if w := f.post("/api/requests", `{"body": "Nothing to ask."}`); w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	err := f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		if _, err := tx.SetPlanTags(ctx, doc.Plan.ID, []string{"ui"}); err != nil {
			return err
		}
		body := "Two ways.\n\n- A: one."
		for _, b := range []store.NewRequestBlocker{{Kind: plan.BlockerQuestion, Title: "Which way?", Body: &body, Priority: plan.PriorityHigh}, {Kind: plan.BlockerAction, Title: "Merge it"}} {
			if _, err := tx.AddRequestBlocker(ctx, "1", b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	get := func() (waiting struct{ Requests []BlockersRequest }, counts map[string]int) {
		t.Helper()
		var list struct{ Requests []ListedRequest }
		for path, out := range map[string]any{"/api/blockers": &waiting, "/api/requests": &list} {
			w := request(f.h, "GET", path, "localhost")
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
			}
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		counts = map[string]int{}
		for _, r := range list.Requests {
			counts[r.Slug] = r.OpenBlockers
		}
		return waiting, counts
	}
	waiting, counts := get()
	if len(waiting.Requests) != 1 || counts["1"] != 2 || counts["2"] != 0 {
		t.Fatalf("requests = %+v, counts = %v; want only request 1, with 2 blockers", waiting.Requests, counts)
	}
	q := waiting.Requests[0]
	if q.Slug != "1" || !slices.Equal(q.Tags, []string{"ui"}) || len(q.Blockers) != 2 {
		t.Fatalf("request = %+v", q)
	}
	if b := q.Blockers[0]; b.Slug != "B1" || b.Title != "Which way?" || b.Kind != string(plan.BlockerQuestion) || b.Status != store.StatusOpen || b.Priority != plan.PriorityHigh || b.Summary != "Two ways." || b.CreatedAt == "" {
		t.Errorf("blocker = %+v", b)
	}
	plansOwn := blockersCount(t, f.h) - len(q.Blockers)
	if w := f.post("/api/requests/1/cancel", `{}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if waiting, counts := get(); len(waiting.Requests) != 0 || counts["1"] != 0 {
		t.Errorf("cancelled: requests = %+v, counts = %v", waiting.Requests, counts)
	}
	if n := blockersCount(t, f.h); n != plansOwn {
		t.Errorf("count = %d after the cancel, want %d: the request's blockers no longer count", n, plansOwn)
	}
}

// TestBlockersCount: the count is the Blockers page's rows (ui/src/blockersData.ts): the questions that are the user's, the
// open actions, and whatever has a saved reply that isn't sent, also when it has come to wait on something since.
func TestBlockersCount(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	check := func(what string) {
		t.Helper()
		w := request(f.h, "GET", "/api/blockers", "localhost")
		var got struct{ Plans []BlockersPlan }
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got.Plans) != 1 {
			t.Fatalf("GET /api/blockers: %d %s (%v)", w.Code, w.Body, err)
		}
		rows, actions := 0, 0
		for _, q := range got.Plans[0].Questions {
			if q.Status == plan.StatusTodo || q.Question.Status == store.StatusReady {
				rows++
			}
		}
		for _, a := range got.Plans[0].Actions {
			if a.Status == store.StatusOpen || a.Status == store.StatusReady {
				rows++
				actions++
			}
		}
		if n := blockersCount(t, f.h); actions != 1 || n != rows {
			t.Errorf("%s: count = %d with %d actions listed; want the page's %d rows, the action among them", what, n, actions, rows)
		}
	}
	check("as filed")
	action := f.page().Actions[0]
	if w := f.post("/api/plans/demo/blockers/"+action.ID+"/outcome", `{"outcome": "yes", "updated_at": "`+action.UpdatedAt+`"}`); w.Code != http.StatusOK {
		t.Fatalf("save a reply: %d %s", w.Code, w.Body)
	}
	check("replied, not sent")
	err := f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		i := slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.Slug == "1.3" })
		doc.Waits = append(doc.Waits, plan.Wait{ID: plan.NewID(), PlanID: doc.Plan.ID, BlockerID: plan.NullID(action.ID), BlockingTaskID: plan.NullID(doc.Tasks[i].ID)})
		_, err = tx.Save(ctx, doc)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	check("the reply's blocker now waits on a task")
}
