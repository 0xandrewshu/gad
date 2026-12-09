package api

import (
	"context"
	"net/http"
	"testing"

	"gad/internal/plan"
)

// TestBlockerComment: the user comments on a question or an action at any time. It answers nothing, and a closed
// plan takes it too.
func TestBlockerComment(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	say := func(id, body string, want int) {
		t.Helper()
		if w := f.post("/api/plans/demo/blockers/"+id+"/comments", `{"body": "`+body+`"}`); w.Code != want {
			t.Fatalf("%s %q: %d %s", id, body, w.Code, w.Body)
		}
	}
	action := f.task("1.5").WaitsOn[0].ID

	say("1.1", "first", http.StatusOK)
	if q := f.task("1.1"); q.Status != plan.StatusTodo || len(q.Question.Replies) != 1 {
		t.Errorf("open question: %s %+v", q.Status, q.Question.Replies)
	}
	if w := f.answer("1.1", "A", ""); w.Code != http.StatusOK {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	say("1.1", "second", http.StatusOK)
	if q := f.task("1.1"); q.Status != plan.StatusCompleted || len(q.Question.Replies) != 3 {
		t.Errorf("answered question: %s %+v", q.Status, q.Question.Replies)
	}
	say(action, "on the action", http.StatusOK)
	if a := f.page().Actions[0]; a.State != "open" || len(a.Replies) != 1 {
		t.Errorf("action: %+v", a)
	}

	doc, err := f.st.Load(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	// Two tasks wait for the same thing, which the page shows once: a comment outlives the row it was written on.
	var outside []string
	for _, task := range doc.Tasks[len(doc.Tasks)-2:] {
		outside = append(outside, plan.NewID())
		doc.Blockers = append(doc.Blockers, plan.Blocker{ID: outside[len(outside)-1], PlanID: doc.Plan.ID, TaskID: plan.NullID(task.ID), Kind: plan.BlockerExternal, Title: "the release"})
	}
	if _, err := f.st.Save(ctx, doc); err != nil {
		t.Fatal(err)
	}
	say(outside[0], "due soon", http.StatusOK)
	if doc, err = f.st.Load(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	for i := range doc.Blockers {
		if doc.Blockers[i].ID == outside[0] {
			now := "2026-12-08T00:00:00Z"
			doc.Blockers[i].ResolvedAt = &now
		}
	}
	if _, err := f.st.Save(ctx, doc); err != nil {
		t.Fatal(err)
	}
	var shown int
	for _, ph := range f.page().Phases {
		for _, task := range ph.Tasks {
			for _, w := range task.WaitsOn {
				if w.ID == outside[1] {
					shown = len(w.Replies)
				}
			}
		}
	}
	if shown != 1 {
		t.Errorf("the other row shows %d comments, not 1", shown)
	}

	if doc, err = f.st.Load(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	doc.Plan.Status = plan.PlanCompleted
	if _, err := f.st.Save(ctx, doc); err != nil {
		t.Fatal(err)
	}
	say(action, "after the end", http.StatusOK)
	say(action, "  ", http.StatusBadRequest)
	say("nothing", "x", http.StatusNotFound)
}
