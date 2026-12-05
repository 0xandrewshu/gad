package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// add stores the demo plan under another name, after changing its markdown with old and new pairs, and links it.
func (f fixture) add(slug string, links string, change ...string) plan.Document {
	f.t.Helper()
	md := strings.NewReplacer(append([]string{"# Demo", "# " + slug}, change...)...).Replace(demo) + links
	doc, _, err := mdplan.Parse([]byte(md), slug, plan.NewID)
	if err != nil {
		f.t.Fatal(err)
	}
	res, err := f.st.Save(context.Background(), doc)
	if err != nil {
		f.t.Fatal(err)
	}
	return res.Doc
}

func (f fixture) setStatus(slug string, status plan.PlanStatus) {
	f.t.Helper()
	ctx := context.Background()
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		id, err := tx.PlanIDBySlug(ctx, slug)
		if err == nil {
			_, err = tx.SetPlanStatus(ctx, id, status)
		}
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) next(slug string) *PageNext {
	f.t.Helper()
	var p Page
	if err := json.Unmarshal(request(f.h, "GET", "/api/plans/"+slug, "localhost").Body.Bytes(), &p); err != nil {
		f.t.Fatal(err)
	}
	return p.Next
}

// TestClosedPlan: a page that was open when its plan was closed can't save anything, and is sent the plan as it is now.
func TestClosedPlan(t *testing.T) {
	for _, status := range []plan.PlanStatus{plan.PlanCompleted, plan.PlanArchived} {
		t.Run(string(status), func(t *testing.T) {
			f := newFixture(t)
			p := f.page()
			action := p.Actions[0]
			f.add("demo-2", "| plan | origin | demo | |\n")
			f.setStatus("demo", status)
			before, err := f.st.Load(context.Background(), "demo")
			if err != nil {
				t.Fatal(err)
			}
			at := findTask(p, "1.1").Question.UpdatedAt
			for path, body := range map[string]string{
				"questions/1.1/answer":               `{"option": "A", "updated_at": "` + at + `"}`,
				"blockers/" + action.ID + "/outcome": `{"outcome": "Yes", "updated_at": "` + action.UpdatedAt + `"}`,
				"blockers/" + action.ID + "/request": `{"option": "check"}`,
				"agent":                              `{"questions": [{"task": "1.1", "updated_at": "` + at + `"}]}`,
				"questions/1.2/answer":               `{"option": "clarify", "updated_at": "` + at + `"}`,
			} {
				w := f.post("/api/plans/demo/"+path, body)
				var got struct {
					Error string
					Page  Page
				}
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if w.Code != http.StatusConflict || !strings.Contains(got.Error, "this plan is "+string(status)) {
					t.Errorf("%s: %d %s", path, w.Code, got.Error)
				}
				if got.Page.Status != status || got.Page.Next == nil || got.Page.Next.Href != "/plans/demo-2" {
					t.Errorf("%s: sent a page that is %s, next %+v", path, got.Page.Status, got.Page.Next)
				}
			}
			after, err := f.st.Load(context.Background(), "demo")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) {
				t.Errorf("the plan changed:\n%+v\n%+v", before, after)
			}
			f.setStatus("demo", plan.PlanActive)
			if w := f.answer("1.1", "A", ""); w.Code != http.StatusOK {
				t.Errorf("active again: %d %s", w.Code, w.Body)
			}
		})
	}
}

// TestNextPlan: where a closed plan goes on.
func TestNextPlan(t *testing.T) {
	origin := func(slug string) string { return "| plan | origin | " + slug + " | |\n" }
	t.Run("an active plan has none", func(t *testing.T) {
		f := newFixture(t)
		f.add("demo-2", origin("demo"))
		if got := f.next("demo"); got != nil {
			t.Errorf("%+v", got)
		}
	})
	t.Run("the same questions", func(t *testing.T) {
		f := newFixture(t)
		f.add("demo-2", origin("demo"), "| Keep it? |", "| Keep them? |", "Task 1.1 — Keep it?", "Task 1.1 — Keep them?")
		f.setStatus("demo", plan.PlanArchived)
		got := f.next("demo")
		if got == nil || got.Title != "demo-2" || got.Same["1.2"] != (PageSame{"/plans/demo-2#blockers-1.2", true}) {
			t.Errorf("%+v", got)
		}
	})
	t.Run("spun off, or only related", func(t *testing.T) {
		f := newFixture(t)
		f.add("related", "| plan | related | demo | |\n")
		f.add("spinoff", origin("demo"), "Keep it?", "New?", "Which version?", "Newer?", "Build it", "Test it", "Approve it?", "Good?", "Ship it", "Sell it", "say `yes`", "say no")
		f.setStatus("demo", plan.PlanArchived)
		if got := f.next("demo"); got != nil {
			t.Errorf("%+v", got)
		}
	})
	t.Run("replaced twice", func(t *testing.T) {
		f := newFixture(t)
		f.add("demo-2", origin("demo"))
		f.add("demo-3", origin("demo-2"))
		f.setStatus("demo", plan.PlanArchived)
		f.setStatus("demo-2", plan.PlanArchived)
		if got := f.next("demo"); got == nil || got.Href != "/plans/demo-3" {
			t.Errorf("%+v", got)
		}
	})
	t.Run("a replaced_by link wins", func(t *testing.T) {
		f := newFixture(t)
		f.add("other", "")
		f.add("old", "| plan | replaced_by | other | |\n")
		f.add("copy", origin("old"))
		f.setStatus("old", plan.PlanArchived)
		if got := f.next("old"); got == nil || got.Href != "/plans/other" {
			t.Errorf("%+v", got)
		}
	})
	t.Run("a loop ends", func(t *testing.T) {
		f := newFixture(t)
		f.add("a", "| plan | replaced_by | b | |\n") // resolved when b is stored
		f.add("b", "| plan | replaced_by | a | |\n")
		f.setStatus("a", plan.PlanArchived)
		f.setStatus("b", plan.PlanArchived)
		if got := f.next("a"); got == nil || got.Href != "/plans/b" {
			t.Errorf("%+v", got)
		}
	})
}
