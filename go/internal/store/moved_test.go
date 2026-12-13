package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gad/internal/plan"
)

// movedPlan is a plan with two tasks, a question and two sections.
func movedPlan() plan.Document {
	s := func(v string) *string { return &v }
	return plan.Document{
		Plan:   plan.Plan{ID: "p", Slug: "demo", Title: "Demo", Objective: s("Do it."), Status: plan.PlanActive},
		Phases: []plan.Phase{{ID: "ph", PlanID: "p", Slug: "1", Title: "First"}},
		Tasks: []plan.Task{
			{ID: "t1", PlanID: "p", PhaseID: "ph", Slug: "1.1", Title: "Build it", Kind: plan.KindTask, Status: plan.StatusTodo, Priority: plan.PriorityMedium, Design: s("With care.")},
			{ID: "t2", PlanID: "p", PhaseID: "ph", Slug: "1.2", Title: "Ship it", Kind: plan.KindTask, Status: plan.StatusTodo, Priority: plan.PriorityMedium},
		},
		Blockers: []plan.Blocker{{ID: "b1", PlanID: "p", Slug: "B1", Title: "Which?", Kind: plan.BlockerQuestion, Body: s("A or B."), Priority: plan.PriorityMedium}},
		Notes: []plan.Note{
			{ID: "n1", PlanID: "p", Title: "Goals", Kind: plan.NoteSection, Body: "Be fast.\n"},
			{ID: "n2", PlanID: "p", Kind: plan.NoteLog, Body: "Began.\n"},
		},
	}
}

func TestMoved(t *testing.T) {
	edit := Proposed{Op: "edit", Task: "demo:1.1"}
	goals := Proposed{Op: "edit", Plan: "demo", Old: "Be fast."}
	status := Proposed{Op: "plan_status", Plan: "demo", Status: "completed"}
	for _, c := range []struct {
		name string
		move func(*plan.Document)
		ch   Proposed
		want string
	}{
		{"nothing", func(*plan.Document) {}, status, ""},
		{"the task", func(d *plan.Document) { v := "Fast."; d.Tasks[0].Design = &v }, edit, "Task 1.1 (Build it)"},
		{"its status", func(d *plan.Document) { d.Tasks[0].Status = plan.StatusInProgress }, edit, "Task 1.1 (Build it)"},
		{"its priority", func(d *plan.Document) { d.Tasks[0].Priority = plan.PriorityHigh }, edit, ""},
		{"a wait of its own", func(d *plan.Document) { d.Waits = []plan.Wait{{ID: "w", TaskID: "t1", BlockingBlockerID: "b1"}} }, edit, "Task 1.1 (Build it)"},
		{"it was deleted", func(d *plan.Document) { d.Tasks = d.Tasks[1:] }, edit, "Task 1.1 (Build it)"},
		{"another has its number", func(d *plan.Document) { d.Tasks[0].ID = "t9" }, edit, "Task 1.1 (Build it)"},
		{"another task", func(d *plan.Document) { d.Tasks[1].Title = "Wait" }, edit, ""},
		{"the log", func(d *plan.Document) { d.Notes[1].Body += "More.\n" }, edit, ""},
		{"the question", func(d *plan.Document) { v := "A"; d.Blockers[0].Outcome = &v }, Proposed{Op: "drop_question", Question: "demo:B1"}, "Question B1 (Which?)"},
		{"the answer it follows", func(d *plan.Document) { v := "A"; d.Blockers[0].Outcome = &v }, Proposed{Op: "edit", Task: "demo:1.1", Answer: "demo:B1"}, "Question B1 (Which?)"},
		{"what a blocker waits on", func(d *plan.Document) { d.Tasks[1].Title = "Wait" }, Proposed{Op: "blocker", Task: "demo:1.1", WaitsOn: "demo:1.2"}, "Task 1.2 (Ship it)"},
		{"the section", func(d *plan.Document) { d.Notes[0].Body += "Be kind.\n" }, goals, "The section Goals"},
		{"another section", func(d *plan.Document) { d.Notes[1].Body += "More.\n" }, goals, ""},
		{"its text came since", func(d *plan.Document) { d.Notes[1].Body += "Be slow.\n" }, Proposed{Op: "edit", Plan: "demo", Old: "Be slow."}, "A section"},
		{"relied on, in full", func(d *plan.Document) { d.Tasks[1].Title = "Wait" }, Proposed{Op: "todo", Plan: "demo", ReliesOn: []string{"demo:1.2"}}, "Task 1.2 (Ship it)"},
		{"relied on, a number alone", func(d *plan.Document) { d.Tasks[1].Title = "Wait" }, Proposed{Op: "todo", Plan: "demo", ReliesOn: []string{"1.2"}}, "Task 1.2 (Ship it)"},
		{"relied on, gad's section", func(d *plan.Document) { d.Notes[1].Body += "More.\n" }, Proposed{Op: "todo", Plan: "demo", ReliesOn: []string{"demo:work log"}}, "The section Work Log"},
		{"relied on, the plan", func(d *plan.Document) { d.Plan.Title = "Other" }, Proposed{Op: "todo", Plan: "demo", ReliesOn: []string{"demo"}}, "The plan's title or objective"},
		{"relied on, nothing there", func(d *plan.Document) { d.Tasks[1].Title = "Wait" }, Proposed{Op: "todo", Plan: "demo", ReliesOn: []string{"demo:9.9", ""}}, ""},
		{"an addition", func(d *plan.Document) { d.Tasks[1].Title = "Wait" }, Proposed{Op: "todo", Plan: "demo"}, ""},
		{"a number taken", func(d *plan.Document) { d.Tasks[1].Slug = "1.3" }, Proposed{Op: "task", Plan: "demo", Slug: "1.3"}, "Task 1.3 (Ship it)"},
		{"the plan was closed", func(d *plan.Document) { d.Plan.Status = plan.PlanCompleted }, Proposed{Op: "todo", Plan: "demo"}, "The plan's status"},
		{"closing it, a task moved", func(d *plan.Document) { d.Tasks[1].Title = "Wait" }, status, "The plan's tasks or questions"},
		{"closing it, the log moved", func(d *plan.Document) { d.Notes[1].Body += "More.\n" }, status, ""},
		{"a plan it didn't read", func(d *plan.Document) { d.Tasks[1].Title = "Wait" }, Proposed{Op: "todo", Plan: "other"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := movedPlan()
			c.move(&now)
			got := Moved(map[string]plan.Document{"demo": movedPlan()}, map[string]plan.Document{"demo": now}, c.ch)
			if s := strings.Join(got, ", "); s != c.want {
				t.Errorf("got %q, want %q", s, c.want)
			}
		})
	}
	if got := Moved(map[string]plan.Document{"demo": movedPlan(), "two": {}}, map[string]plan.Document{"two": {}}, edit); len(got) != 1 || got[0] != "The plan of demo" {
		t.Errorf("a deleted plan, of two: %v", got)
	}
}

// TestPlanAtTime: a plan from its history is as it was loaded then, for what Moved compares.
func TestPlanAtTime(t *testing.T) {
	ctx := context.Background()
	s, d := changeSetFixture(t)
	var was, now plan.Document
	var at string
	if err := s.View(ctx, func(tx *Tx) (err error) {
		if at, err = tx.PlanVersion(ctx, d.Plan.ID); err == nil {
			was, err = tx.LoadByID(ctx, d.Plan.ID)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	next := clone(was)
	next.Tasks[0].Title += " again"
	fakeClock(s)() // a minute on: the fixture's stands still
	save(t, s, next)
	if err := s.View(ctx, func(tx *Tx) (err error) {
		if now, err = tx.PlanAtTime(ctx, d.Plan.ID, at); err != nil {
			return err
		}
		if _, err := tx.PlanAtTime(ctx, d.Plan.ID, "2001-01-01T00:00:00Z"); !errors.Is(err, ErrNotFound) {
			t.Errorf("before its history: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	key := was.Plan.Slug
	a, b := map[string]plan.Document{key: was}, map[string]plan.Document{key: now}
	if got := Moved(a, b, Proposed{Op: "plan_status", Plan: key}); len(got) != 0 {
		t.Errorf("the plan as it was counts as moved: %v", got)
	}
	if got := Moved(b, map[string]plan.Document{key: next}, Proposed{Op: "edit", Task: key + ":" + was.Tasks[0].Slug}); len(got) != 1 {
		t.Errorf("the task that changed since: %v", got)
	}
}
