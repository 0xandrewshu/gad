package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

// carryOut files a request to close plan d, has its check propose changes, and carries them out.
func carryOut(t *testing.T, s *Store, d plan.Document, changes ...Proposed) (Request, error) {
	t.Helper()
	ctx := context.Background()
	proposal, err := json.Marshal(map[string]any{"changes": changes})
	if err != nil {
		t.Fatal(err)
	}
	var r Request
	err = s.Update(ctx, func(tx *Tx) error {
		r, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestClose, Plans: []string{d.Plan.ID}})
		if err != nil {
			return err
		}
		if r, err = tx.StartCheck(ctx, r.Slug); err != nil {
			return err
		}
		v, err := tx.PlanVersion(ctx, d.Plan.ID)
		if err != nil {
			return err
		}
		r, err = tx.SaveCheck(ctx, r.Slug, r.UpdatedAt, Check{Proposal: proposal, Versions: map[string]string{d.Plan.ID: v}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Update(ctx, func(tx *Tx) error { r, err = tx.CarryOut(ctx, r.Slug); return err })
	return r, err
}

// TestCarryOutReopensByProposedState: a task taken up again is 🚫 by the state the whole proposal leaves
// its blockers in, whatever the order of the changes.
func TestCarryOutReopensByProposedState(t *testing.T) {
	status := func(slug, to string) Proposed {
		return Proposed{Op: "task_status", Task: "plan-b:" + slug, Status: to}
	}
	for _, tc := range []struct {
		name    string
		done12  bool // 1.2 is completed before the request
		changes []Proposed
		want11  plan.Status
	}{
		{"finish then reopen", false, []Proposed{status("1.2", "completed"), status("1.1", "todo")}, plan.StatusTodo},
		{"reopen then finish", false, []Proposed{status("1.1", "todo"), status("1.2", "completed")}, plan.StatusTodo},
		{"blocker stays open", false, []Proposed{status("1.1", "todo")}, plan.StatusBlocked},
		{"blocker reopened too", true, []Proposed{status("1.1", "todo"), status("1.2", "todo")}, plan.StatusBlocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, d, _ := blockedFixture(t)
			d = waits(d, "1.1", "1.2")
			task(d, "1.1").Status = plan.StatusCompleted
			if tc.done12 {
				task(d, "1.2").Status = plan.StatusCompleted
			}
			d = save(t, s, d).Doc
			r, err := carryOut(t, s, d, tc.changes...)
			if err != nil {
				t.Fatalf("carry out: %v", err)
			}
			if got := statusOf(t, s, "plan-b", "1.1"); got != tc.want11 {
				t.Errorf("1.1 is %s, want %s", got, tc.want11)
			}
			var said []plan.Comment
			if err := s.View(context.Background(), func(tx *Tx) error { said, err = tx.RequestComments(context.Background(), r.ID); return err }); err != nil {
				t.Fatal(err)
			}
			want := "plan-b:1.1 Upstream: status completed → " + string(tc.want11)
			if !slices.ContainsFunc(said, func(c plan.Comment) bool { return c.Kind == "step" && c.Body == want }) {
				t.Errorf("no step %q in %+v", want, said)
			}
		})
	}
}

// TestCarryOutTaskNumberPastQuestions: a new task's number is past the questions that keep numbers of the
// Task List, and a number given that a question has is refused.
func TestCarryOutTaskNumberPastQuestions(t *testing.T) {
	s, d, _ := blockedFixture(t)
	d = clone(d)
	d.Blockers = append(d.Blockers, plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.BlockerQuestion, Slug: "1.3", Title: "Which?"})
	d = save(t, s, d).Doc
	if _, err := carryOut(t, s, d, Proposed{Op: "task", Plan: "plan-b", Title: "Next"}); err != nil {
		t.Fatalf("carry out: %v", err)
	}
	if got := task(load(t, s, "plan-b"), "1.4"); got == nil || got.Title != "Next" {
		t.Errorf("1.4 is %+v, want the new task", got)
	}
	d = load(t, s, "plan-b")
	if _, err := carryOut(t, s, d, Proposed{Op: "task", Plan: "plan-b", Slug: "1.3", Title: "Again"}); err == nil || !strings.Contains(err.Error(), "question 1.3") {
		t.Errorf("number of a question: %v", err)
	}
}

// TestCarryOutPriority: a proposed task or to-do takes a priority (medium without one), task_priority sets an existing
// task's, and a priority gad doesn't know is refused with the ones it does.
func TestCarryOutPriority(t *testing.T) {
	s, d, _ := blockedFixture(t)
	if _, err := carryOut(t, s, d, Proposed{Op: "task", Plan: "plan-b", Title: "Low one", Priority: "low"}, Proposed{Op: "task", Plan: "plan-b", Title: "Plain one"},
		Proposed{Op: "todo", Plan: "plan-b", Title: "Later", Priority: "lowest"}); err != nil {
		t.Fatalf("carry out: %v", err)
	}
	d = load(t, s, "plan-b")
	got := map[string]plan.Priority{}
	for _, x := range d.Tasks {
		got[x.Title] = x.Priority
	}
	if got["Low one"] != plan.PriorityLow || got["Plain one"] != plan.PriorityMedium || got["Later"] != plan.PriorityLowest {
		t.Errorf("priorities: %v", got)
	}
	if _, err := carryOut(t, s, d, Proposed{Op: "task_priority", Task: "plan-b:1.1", Priority: "lowest"}); err != nil {
		t.Fatalf("task_priority: %v", err)
	}
	if p := task(load(t, s, "plan-b"), "1.1").Priority; p != plan.PriorityLowest {
		t.Errorf("1.1 is %s, want lowest", p)
	}
	for _, bad := range []Proposed{
		{Op: "task", Plan: "plan-b", Title: "Urgent", Priority: "urgent"},
		{Op: "task_priority", Task: "plan-b:1.1"},
		{Op: "task_priority", Task: "plan-b:1.1", Priority: string(task(d, "1.1").Priority)},
	} {
		s, d, _ := blockedFixture(t) // a refused change leaves its request open
		if _, err := carryOut(t, s, d, bad); err == nil || !strings.Contains(err.Error(), "want highest, high, medium, low, lowest") && !strings.Contains(err.Error(), "already") {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

// TestSpinOffMovesTasksByID: a spin-off keeps its tasks by ID. Once the plan is renumbered, its check is
// told their numbers now, and carry-out needs the proposal to move those tasks; one deleted since fails the request.
func TestSpinOffMovesTasksByID(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		change func(d plan.Document) plan.Document // between asking and the check
		move   string                              // the task the proposal moves
		want   string                              // in the error; "" for none
	}{
		{"as asked", func(d plan.Document) plan.Document { return d }, "plan-b:1.2", ""},
		{"renumbered", renumberB, "plan-b:1.1", ""},
		{"renumbered, moving the old number", renumberB, "plan-b:1.2", "doesn't move plan-b:1.1 (1.2 when it was asked)"},
		{"deleted", func(d plan.Document) plan.Document {
			d = clone(d)
			d.Tasks = slices.DeleteFunc(d.Tasks, func(tk plan.Task) bool { return tk.ID == planB12 })
			return d
		}, "plan-b:1.1", "task 1.2, which the spin-off asked to move, is no longer in plan plan-b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, d, _ := blockedFixture(t)
			var r Request
			err := s.Update(ctx, func(tx *Tx) (err error) {
				r, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestSpinOff, Plans: []string{d.Plan.ID}, Tasks: []string{planB12}})
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			d = save(t, s, tc.change(d)).Doc
			proposal, err := json.Marshal(map[string]any{"changes": []Proposed{
				{Op: "new_plan", Title: "Later", Slug: "later"},
				{Op: "move_task", Task: tc.move, ToPlan: "later"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			var tasks []SpinOffTask
			err = s.Update(ctx, func(tx *Tx) error {
				if tasks, err = tx.SpinOffTasks(ctx, r); err != nil {
					return err
				}
				if r, err = tx.StartCheck(ctx, r.Slug); err != nil {
					return err
				}
				v, err := tx.PlanVersion(ctx, d.Plan.ID)
				if err != nil {
					return err
				}
				r, err = tx.SaveCheck(ctx, r.Slug, r.UpdatedAt, Check{Proposal: proposal, Versions: map[string]string{d.Plan.ID: v}})
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if now := task(d, "1.2"); len(tasks) != 1 || tasks[0].ID != planB12 || tasks[0].AskedSlug != "1.2" ||
				(now != nil && now.ID == planB12) != (tasks[0].Slug == "1.2") {
				t.Errorf("spin-off tasks: %+v", tasks)
			}
			err = s.Update(ctx, func(tx *Tx) error { _, err := tx.CarryOut(ctx, r.Slug); return err })
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("carry out: %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatalf("carry out: %v", err)
			}
			later := load(t, s, "later")
			if len(later.Tasks) != 1 || later.Tasks[0].Title != "Other" {
				t.Errorf("later has %+v, want only Other", later.Tasks)
			}
		})
	}
}

// renumberB swaps the numbers of plan-b's two tasks: 1.2, Other, becomes 1.1.
func renumberB(d plan.Document) plan.Document {
	d = clone(d)
	task(d, "1.1").Slug, task(d, "1.2").Slug = "1.2", "1.1"
	return d
}

// TestCarryOutEdit: an edit rewords one place in a task's or a plan's text, and refuses text that isn't there once.
func TestCarryOutEdit(t *testing.T) {
	s, d, _ := blockedFixture(t)
	d = clone(d)
	design, objective := "Load the rows, then save the rows.", "Ship it soon."
	task(d, "1.1").Design, d.Plan.Objective = &design, &objective
	d = save(t, s, d).Doc

	_, err := carryOut(t, s, d,
		Proposed{Op: "edit", Task: "plan-b:1.1", Old: "then save the rows", New: "then check them"},
		Proposed{Op: "edit", Task: "plan-b:1.1", Old: "Upstream", New: "Source"},
		Proposed{Op: "edit", Plan: "plan-b", Old: "soon", New: "today"},
	)
	if err != nil {
		t.Fatalf("carry out: %v", err)
	}
	d = load(t, s, "plan-b")
	if got := task(d, "1.1"); got.Title != "Source" || deref(got.Design) != "Load the rows, then check them." {
		t.Errorf("1.1 is %q, %q", got.Title, deref(got.Design))
	}
	if got := deref(d.Plan.Objective); got != "Ship it today." {
		t.Errorf("objective is %q", got)
	}

	for _, tc := range []struct {
		change Proposed
		want   string
	}{
		{Proposed{Op: "edit", Task: "plan-b:1.1", Old: "save the rows", New: "x"}, "doesn't have the text"},
		{Proposed{Op: "edit", Task: "plan-b:1.1", Old: "the", New: "a"}, "3 times"},
		{Proposed{Op: "edit", Task: "plan-b:1.1", Old: "Source", New: ""}, "can't be empty"},
		{Proposed{Op: "edit", Task: "plan-b:1.1", Old: "Source", New: "A\nB"}, "one line"},
		{Proposed{Op: "edit", Plan: "plan-b", Old: "", New: "x"}, "needs old"},
		{Proposed{Op: "edit", Task: "plan-b:1.1", Old: "them.", New: "them.\n**Verification**: Run it."}, "bold label"},
	} {
		// The change before it is undone with it: nothing of a refused request is made.
		r, err := carryOut(t, s, d, Proposed{Op: "edit", Plan: "plan-b", Old: "today", New: "later"}, tc.change)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want %q", tc.change, err, tc.want)
		}
		if got := deref(load(t, s, "plan-b").Plan.Objective); got != "Ship it today." {
			t.Fatalf("a refused request changed the objective to %q", got)
		}
		// It's still open, and holds the plan until it's cancelled.
		if err := s.Update(context.Background(), func(tx *Tx) error { _, err := tx.CancelRequest(context.Background(), r.ID); return err }); err != nil {
			t.Fatal(err)
		}
	}

	// Taking out all that a field says clears it, though a line break is left.
	d = clone(load(t, s, "plan-b"))
	last := "Run it.\n"
	task(d, "1.1").Verification = &last
	d = save(t, s, d).Doc
	if _, err := carryOut(t, s, d, Proposed{Op: "edit", Task: "plan-b:1.1", Old: "Run it.", New: ""}); err != nil {
		t.Fatalf("emptying a field: %v", err)
	}
	if got := task(load(t, s, "plan-b"), "1.1").Verification; got != nil {
		t.Errorf("verification is %q", *got)
	}
}

// TestHoldsDrafts: the requests whose drafted changes are lost when they're dropped.
func TestHoldsDrafts(t *testing.T) {
	some := json.RawMessage(`{"changes": [{}]}`)
	for _, c := range []struct {
		status, step string
		checkOnly    bool
		proposal     json.RawMessage
		want         bool
	}{
		{StatusOpen, StepDraft, true, some, true},
		{StatusOpen, StepQuestions, true, some, true}, // drafted, but it asks something first
		{StatusReady, StepAnswers, true, some, true},
		{StatusOpen, StepQuestions, true, nil, false},
		{StatusOpen, StepQuestions, false, some, false}, // its changes were to be made at once
		{StatusReview, StepChecking, true, some, false},
		{StatusDropped, "", true, some, false},
	} {
		r := Request{Status: c.status, Step: &c.step, CheckOnly: c.checkOnly, Proposal: c.proposal}
		if got := r.HoldsDrafts(); got != c.want {
			t.Errorf("%s/%s, check only %t, proposal %s: %t, want %t", c.status, c.step, c.checkOnly, c.proposal, got, c.want)
		}
	}
}
