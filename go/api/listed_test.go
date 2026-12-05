package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"gad/internal/plan"
	"gad/internal/store"
)

// TestListedPlans: GET /api/plans says, for plans of two repos in one database, where agents worked on each, what waits on
// the user now, whether an agent saved to it lately, and what a copy is a copy of.
func TestListedPlans(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	newPlan := func(slug, repo string) plan.Document {
		d := plan.Document{Plan: plan.Plan{ID: plan.NewID(), Slug: slug, Title: slug}}
		ph := plan.Phase{ID: plan.NewID(), PlanID: d.Plan.ID, Slug: "1", Title: "One"}
		d.Phases = []plan.Phase{ph}
		for _, s := range []string{"1.1", "1.2"} {
			d.Tasks = append(d.Tasks, plan.Task{
				ID: plan.NewID(), PlanID: d.Plan.ID, PhaseID: plan.NullID(ph.ID), Slug: s, Title: "Task " + s,
				Status: plan.StatusTodo, Priority: plan.PriorityMedium,
			})
		}
		st.SetChange(store.Change{Command: "plans create", Session: "human"})
		err := st.Update(ctx, func(tx *store.Tx) error {
			res, err := tx.Save(ctx, d)
			d = res.Doc
			if err != nil {
				return err
			}
			return tx.SetPlanOrigin(ctx, d.Plan.ID, repo, "main", "~/code/"+slug)
		})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	shop := newPlan("shop", "github.com/acme/shop")
	other := newPlan("other", "github.com/acme/other")
	// Two questions: one the user can answer now, one that waits on task 1.1 first; and an action in the other plan.
	b1 := plan.Blocker{ID: plan.NewID(), PlanID: shop.Plan.ID, Kind: plan.BlockerQuestion, Title: "Which index?"}
	b2 := plan.Blocker{ID: plan.NewID(), PlanID: shop.Plan.ID, Kind: plan.BlockerQuestion, Title: "Ship it?"}
	shop.Blockers = []plan.Blocker{b1, b2}
	shop.Waits = []plan.Wait{
		{ID: plan.NewID(), PlanID: shop.Plan.ID, TaskID: plan.NullID(shop.Tasks[1].ID), BlockingBlockerID: plan.NullID(b1.ID)},
		{ID: plan.NewID(), PlanID: shop.Plan.ID, BlockerID: plan.NullID(b2.ID), BlockingTaskID: plan.NullID(shop.Tasks[0].ID)},
	}
	other.Blockers = []plan.Blocker{{ID: plan.NewID(), PlanID: other.Plan.ID, Kind: plan.BlockerAction, Title: "Release it"}}
	st.SetChange(store.Change{Command: "blockers create", Session: "human"})
	for _, d := range []plan.Document{shop, other} {
		if _, err := st.Save(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	// An agent starts task 1.1 of shop in a worktree: that's where it works, and it saved just now.
	place := store.Place{Host: "mac", Repo: "github.com/acme/shop", Directory: "~/code/shop-search", Branch: "feat/search"}
	st.SetChange(store.Change{Command: "tasks start", Session: "agent-1", Place: func() store.Place { return place }})
	err := st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.LoadByID(ctx, shop.Plan.ID)
		if err != nil {
			return err
		}
		if err := tx.StartRun(ctx, store.RunTask, doc.Tasks[0].ID, doc.Plan, false); err != nil {
			return err
		}
		doc.Tasks[0].Status = plan.StatusInProgress
		_, err = tx.Save(ctx, doc)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// A copy of other, made by the user.
	st.SetChange(store.Change{Command: "plans copy", Session: "human"})
	cp := newPlan("other-try", "github.com/acme/other")
	cp.Links = []plan.Link{{ID: plan.NewID(), PlanID: cp.Plan.ID, Kind: plan.LinkOrigin, ToPlanID: plan.NullID(other.Plan.ID), Title: "copy"}}
	if _, err := st.Save(ctx, cp); err != nil {
		t.Fatal(err)
	}

	list := func(now time.Time) map[string]ListedPlan {
		t.Helper()
		h := New(Config{Store: st, UI: builtUI, Now: func() time.Time { return now }})
		w := request(h, "GET", "/api/plans", "localhost")
		var got struct{ Plans []ListedPlan }
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		out := map[string]ListedPlan{}
		for _, p := range got.Plans {
			out[p.Slug] = p
		}
		return out
	}
	got := list(time.Now())
	s, o, c := got["shop"], got["other"], got["other-try"]
	if len(s.Workspaces) != 1 || s.Workspaces[0].Directory != "~/code/shop-search" || s.Workspaces[0].Branch == nil || *s.Workspaces[0].Branch != "feat/search" {
		t.Errorf("shop's workspaces: %+v", s.Workspaces)
	}
	if len(s.Yours) != 1 || s.Yours[0].Title != "Which index?" || s.Yours[0].Number != "B1" || s.Yours[0].Kind != plan.BlockerQuestion {
		t.Errorf("shop's questions for the user: %+v", s.Yours)
	}
	if !s.AgentWorking || s.AgentAt == nil || s.Repo == nil || *s.Repo != "github.com/acme/shop" {
		t.Errorf("shop: %+v", s)
	}
	if len(o.Workspaces) != 0 || len(o.Yours) != 1 || o.Yours[0].Kind != plan.BlockerAction || o.AgentWorking || *o.Repo != "github.com/acme/other" {
		t.Errorf("other: %+v", o)
	}
	if c.CopyOf == nil || *c.CopyOf != "other" || o.CopyOf != nil {
		t.Errorf("the copy: %v, other: %v", c.CopyOf, o.CopyOf)
	}
	// Twenty minutes on, no agent is working.
	if later := list(time.Now().Add(20 * time.Minute))["shop"]; later.AgentWorking || later.AgentAt != nil || len(later.Workspaces) != 1 {
		t.Errorf("later: %+v", later)
	}
}
