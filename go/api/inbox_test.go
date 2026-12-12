package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// TestInbox: the Inbox gets every active plan's tags, tasks, questions and actions, and nothing of a completed or a
// paused plan, though both have open questions.
func TestInbox(t *testing.T) {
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
	ctx := context.Background()
	err := f.st.Update(ctx, func(tx *store.Tx) error { // for the page's Tags menu
		doc, err := tx.Load(ctx, "demo")
		if err == nil {
			_, err = tx.SetPlanTags(ctx, doc.Plan.ID, []string{"ui"})
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	w := request(f.h, "GET", "/api/inbox", "localhost")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox: %d %s", w.Code, w.Body)
	}
	var got struct{ Plans []InboxPlan }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Plans) != 1 || got.Plans[0].Slug != "demo" || got.Plans[0].Title != "Demo" || !slices.Equal(got.Plans[0].Tags, []string{"ui"}) {
		t.Fatalf("plans = %+v; want only the active demo plan, not done (completed) or held (paused)", got.Plans)
	}
	p, want := got.Plans[0], f.page()
	if p.Summaries[want.Questions[0].Slug] != "Why." {
		t.Errorf("summaries = %v; want the first question's background, \"Why.\"", p.Summaries)
	}
	tasks, wantTasks := 0, 0
	for _, ph := range p.Phases {
		tasks += len(ph.Tasks)
	}
	for _, ph := range want.Phases {
		wantTasks += len(ph.Tasks)
	}
	if tasks != wantTasks || tasks == 0 || len(p.Questions) != len(want.Questions) || len(p.Actions) != len(want.Actions) || len(p.Questions)+len(p.Actions) == 0 {
		t.Errorf("got %d tasks, %d questions, %d actions; want %d, %d, %d", tasks, len(p.Questions), len(p.Actions), wantTasks, len(want.Questions), len(want.Actions))
	}
}

// TestInboxRequests: the Inbox gets the blockers of open requests that wait on the user, with the repos and tags of the
// request's plans, and the list of requests counts the ones that aren't settled. A finished request has none in either.
func TestInboxRequests(t *testing.T) {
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
	get := func() (inbox struct{ Requests []InboxRequest }, counts map[string]int) {
		t.Helper()
		var list struct{ Requests []ListedRequest }
		for path, out := range map[string]any{"/api/inbox": &inbox, "/api/requests": &list} {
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
		return inbox, counts
	}
	inbox, counts := get()
	if len(inbox.Requests) != 1 || counts["1"] != 2 || counts["2"] != 0 {
		t.Fatalf("requests = %+v, counts = %v; want only request 1, with 2 blockers", inbox.Requests, counts)
	}
	q := inbox.Requests[0]
	if q.Slug != "1" || !slices.Equal(q.Tags, []string{"ui"}) || len(q.Blockers) != 2 {
		t.Fatalf("request = %+v", q)
	}
	if b := q.Blockers[0]; b.Slug != "B1" || b.Title != "Which way?" || b.Kind != string(plan.BlockerQuestion) || b.Status != store.StatusOpen || b.Priority != plan.PriorityHigh || b.Summary != "Two ways." || b.CreatedAt == "" {
		t.Errorf("blocker = %+v", b)
	}
	if w := f.post("/api/requests/1/cancel", `{}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if inbox, counts := get(); len(inbox.Requests) != 0 || counts["1"] != 0 {
		t.Errorf("cancelled: requests = %+v, counts = %v", inbox.Requests, counts)
	}
}
