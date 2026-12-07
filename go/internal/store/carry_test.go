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
		if r, err = tx.SetRequestStatus(ctx, r.Slug, RequestChecking, ""); err != nil {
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
				if r, err = tx.SetRequestStatus(ctx, r.Slug, RequestChecking, ""); err != nil {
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
