package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

// TestMachinesOnThePage: two machines start tasks of one plan, and a question on one of them; the page's API names the
// machine of each: GET /api/machines, the workspaces of the plans list and a
// plan's page, a task's worked_in, a question started elsewhere, and activity, with its machine filter.
func TestMachinesOnThePage(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	d := plan.Document{Plan: plan.Plan{ID: plan.NewID(), Slug: "shop", Title: "Shop"}}
	ph := plan.Phase{ID: plan.NewID(), PlanID: d.Plan.ID, Slug: "1", Title: "One"}
	d.Phases = []plan.Phase{ph}
	for _, s := range []string{"1.1", "1.2"} {
		d.Tasks = append(d.Tasks, plan.Task{
			ID: plan.NewID(), PlanID: d.Plan.ID, PhaseID: plan.NullID(ph.ID), Slug: s, Title: "Task " + s,
			Status: plan.StatusTodo, Priority: plan.PriorityMedium,
		})
	}
	d.Blockers = []plan.Blocker{{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.BlockerQuestion, Title: "Which index?"}}
	st.SetChange(store.Change{Command: "plans create", Session: "human"})
	if _, err := st.Save(ctx, d); err != nil {
		t.Fatal(err)
	}
	studio, travel := plan.NewID(), plan.NewID()
	noSave := func(string, string) error { return nil }
	// start puts a task in progress, or starts on the question, as a session on a machine, in a checkout there.
	start := func(machine, host, session, dir, branch string, row func(plan.Document) (string, string)) {
		t.Helper()
		place := store.Place{Host: host, Repo: "github.com/acme/shop", Directory: dir, Branch: branch}
		st.SetChange(store.Change{
			Command: "tasks start", Session: session, Host: host, Machine: &store.Machine{ID: machine, Host: host, Save: noSave},
			Place: func() store.Place { return place },
		})
		err := st.Update(ctx, func(tx *store.Tx) error {
			doc, err := tx.LoadByID(ctx, d.Plan.ID)
			if err != nil {
				return err
			}
			entity, id := row(doc)
			if err := tx.StartRun(ctx, entity, id, doc.Plan, false); err != nil {
				return err
			}
			for i := range doc.Tasks {
				if doc.Tasks[i].ID == id {
					doc.Tasks[i].Status = plan.StatusInProgress
				}
			}
			_, err = tx.Save(ctx, doc)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	start(studio, "studio-mini.local", "agent-1", "~/code/shop", "main", func(doc plan.Document) (string, string) { return store.RunTask, doc.Tasks[0].ID })
	start(travel, "air.local", "agent-2", "~/code/shop-search", "feat/search", func(doc plan.Document) (string, string) { return store.RunTask, doc.Tasks[1].ID })
	start(travel, "air.local", "agent-3", "~/code/shop-search", "feat/search", func(doc plan.Document) (string, string) {
		return store.RunQuestion, doc.Blockers[0].ID
	})

	h := New(Config{Store: st, UI: builtUI, Machine: func() string { return studio }})
	get := func(target string, v any) {
		t.Helper()
		w := request(h, "GET", target, "localhost")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", target, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
			t.Fatalf("%s: %v", target, err)
		}
	}

	var ms Machines
	get("/api/machines", &ms)
	byName := map[string]PageMachine{}
	for _, m := range ms.Machines {
		byName[m.Host] = m
	}
	s, a := byName["studio-mini.local"], byName["air.local"]
	if s.ID != studio || !s.ThisServer || a.ID != travel || a.ThisServer || a.LastSeenAt == nil {
		t.Errorf("machines: %+v", ms.Machines)
	}
	if len(s.Workspaces) != 1 || s.Workspaces[0].Directory != "~/code/shop" || len(a.Workspaces) != 1 || *a.Workspaces[0].Branch != "feat/search" {
		t.Errorf("workspaces: studio %+v, air %+v", s.Workspaces, a.Workspaces)
	}
	if len(s.InProgress) != 1 || s.InProgress[0].Task != "1.1" || s.InProgress[0].Plan != "shop" || s.InProgress[0].StartedAt == "" ||
		len(a.InProgress) != 1 || a.InProgress[0].Task != "1.2" || *a.InProgress[0].Branch != "feat/search" {
		t.Errorf("in progress: studio %+v, air %+v", s.InProgress, a.InProgress)
	}

	var list struct{ Plans []ListedPlan }
	get("/api/plans", &list)
	if len(list.Plans) != 1 || len(list.Plans[0].Workspaces) != 2 {
		t.Fatalf("plans: %+v", list.Plans)
	}
	for _, w := range list.Plans[0].Workspaces {
		if w.Machine == nil || (w.Directory == "~/code/shop") != (w.Machine.ID == studio) {
			t.Errorf("plans list workspace %+v: wrong machine", w)
		}
	}

	var page struct {
		Workspaces []ListedWorkspace `json:"workspaces"`
		Started    []PageStarted     `json:"started"`
		Phases     []struct {
			Tasks []struct {
				Slug     string         `json:"slug"`
				WorkedIn *plan.WorkedIn `json:"worked_in"`
			} `json:"tasks"`
		} `json:"phases"`
	}
	get("/api/plans/shop", &page)
	if len(page.Workspaces) != 2 || page.Workspaces[0].Machine == nil || page.Workspaces[0].Machine.ID != travel {
		t.Errorf("plan's workspaces (latest first): %+v", page.Workspaces)
	}
	for _, task := range page.Phases[0].Tasks {
		want := map[string]string{"1.1": studio, "1.2": travel}[task.Slug]
		if task.WorkedIn == nil || task.WorkedIn.Machine == nil || task.WorkedIn.Machine.ID != want {
			t.Errorf("task %s worked_in %+v; want machine %s", task.Slug, task.WorkedIn, want)
		}
	}
	if len(page.Started) != 1 || page.Started[0].Machine == nil || page.Started[0].Machine.ID != travel {
		t.Errorf("started: %+v", page.Started)
	}

	var act Activity
	get("/api/activity", &act)
	machines := map[string]int{}
	for _, e := range act.Entries {
		if e.Machine != nil {
			machines[e.Machine.ID]++
		}
	}
	if machines[studio] != 1 || machines[travel] != 1 { // a question started records a run, not a change
		t.Errorf("activity's machines: %v in %+v", machines, act.Entries)
	}
	get("/api/activity?machine="+studio, &act)
	if len(act.Entries) != 1 || act.Entries[0].Machine.ID != studio || act.Entries[0].Machine.Name == "" {
		t.Errorf("activity of studio: %+v", act.Entries)
	}
}
