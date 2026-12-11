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
