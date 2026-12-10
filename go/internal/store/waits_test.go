package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

// action adds an action for the user that the given tasks wait on.
func action(d plan.Document, title string, holds ...string) plan.Document {
	d = clone(d)
	b := plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.BlockerAction, Title: title}
	d.Blockers = append(slices.Clone(d.Blockers), b)
	d.Waits = slices.Clone(d.Waits)
	for _, h := range holds {
		d.Waits = append(d.Waits, plan.Wait{ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(task(d, h).ID), BlockingBlockerID: plan.NullID(b.ID)})
	}
	return d
}

func last(d plan.Document) *plan.Blocker { return &d.Blockers[len(d.Blockers)-1] }

func tryToSave(s *Store, d plan.Document) error {
	_, err := s.Save(context.Background(), d)
	return err
}

// TestActionHoldsTasks: one action blocks every task that waits on it, until it's resolved, and each of them gets a
// Work Log entry.
func TestActionHoldsTasks(t *testing.T) {
	s, d, _ := blockedFixture(t)
	d = save(t, s, action(d, "merge it", "1.1", "1.2")).Doc
	if last(d).Slug != "B1" {
		t.Errorf("number %q, want B1", last(d).Slug)
	}
	for _, slug := range []string{"1.1", "1.2"} {
		if got := statusOf(t, s, "plan-b", slug); got != plan.StatusBlocked {
			t.Errorf("%s: %s, want blocked", slug, got)
		}
	}
	outcome, at := "merged", "2026-12-01T00:00:00Z"
	last(d).Outcome, last(d).ResolvedAt = &outcome, &at
	id := last(d).ID
	err := s.Update(context.Background(), func(tx *Tx) (err error) {
		d, err = tx.SaveResolved(context.Background(), d, []string{id}, plan.NewID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"1.1", "1.2"} {
		if got := statusOf(t, s, "plan-b", slug); got == plan.StatusBlocked {
			t.Errorf("%s is still blocked", slug)
		}
		if !slices.ContainsFunc(d.Notes, func(n plan.Note) bool {
			return n.Kind == plan.NoteLog && string(n.TaskID) == task(d, slug).ID && strings.Contains(n.Body, "merged")
		}) {
			t.Errorf("%s has no Work Log entry", slug)
		}
	}
}

// TestNumbersStay: a number is never given out twice, also after its action is deleted.
func TestNumbersStay(t *testing.T) {
	s, d, _ := blockedFixture(t)
	s.SetChange(Change{Session: "human"}) // as the user, who may delete or drop what was asked
	d = save(t, s, action(d, "one")).Doc
	d = save(t, s, action(d, "two")).Doc
	if last(d).Slug != "B2" {
		t.Fatalf("number %q, want B2", last(d).Slug)
	}
	d.Blockers = d.Blockers[:len(d.Blockers)-1]
	d = save(t, s, d).Doc
	if d = save(t, s, action(d, "three")).Doc; last(d).Slug != "B3" {
		t.Errorf("number %q, want B3", last(d).Slug)
	}
}

// TestHeldCantBeDeleted: an open action goes only with nothing waiting on it, in any plan.
func TestHeldCantBeDeleted(t *testing.T) {
	s, d, _ := blockedFixture(t)
	s.SetChange(Change{Session: "human"}) // as the user, who may delete or drop what was asked
	d = save(t, s, action(d, "merge it", "1.1")).Doc
	gone := clone(d)
	gone.Blockers, gone.Waits = nil, nil
	if err := tryToSave(s, gone); err == nil || !strings.Contains(err.Error(), "blocker B1 can't be deleted: plan-b:1.1 waits on it") {
		t.Errorf("deleted, or the wrong error: %v", err)
	}
	other := save(t, s, basic(t)).Doc
	other.Waits = append(other.Waits, plan.Wait{ID: plan.NewID(), PlanID: other.Plan.ID, TaskID: plan.NullID(other.Tasks[1].ID), BlockingBlockerID: plan.NullID(last(d).ID)})
	other = save(t, s, other).Doc
	w := other.Waits[len(other.Waits)-1]
	if w.BlockingRef == nil || *w.BlockingRef != "plan-b:"+last(d).Slug || w.BlockingOpen == nil || !*w.BlockingOpen {
		t.Errorf("a wait on another plan's action reads %+v", w)
	}
	if got := statusOf(t, s, other.Plan.Slug, other.Tasks[1].Slug); got != plan.StatusBlocked {
		t.Errorf("a task that waits on another plan's action is %s", got)
	}
	d.Waits = nil
	d = save(t, s, d).Doc
	d.Blockers = nil
	if err := tryToSave(s, d); err == nil || !strings.Contains(err.Error(), other.Plan.Slug+":"+other.Tasks[1].Slug+" waits on it") {
		t.Errorf("deleted, or the wrong error: %v", err)
	}
	if _, err := s.Delete(context.Background(), d.Plan.ID); err == nil || !strings.Contains(err.Error(), "waits on its blocker B1") {
		t.Errorf("deleted the plan, or the wrong error: %v", err)
	}
	err := s.Update(context.Background(), func(tx *Tx) error {
		_, err := tx.DeletePlans(context.Background(), []string{d.Plan.ID, other.Plan.ID})
		return err
	})
	if err != nil {
		t.Errorf("both plans together: %v", err)
	}
}

// TestLoopThroughAnotherPlansAction: a task of one plan waits on an action of another, which waits on that task.
func TestLoopThroughAnotherPlansAction(t *testing.T) {
	s, d, _ := blockedFixture(t)
	d = save(t, s, action(d, "merge it")).Doc
	other := save(t, s, basic(t)).Doc
	on := other.Tasks[1]
	other.Waits = append(other.Waits, plan.Wait{ID: plan.NewID(), PlanID: other.Plan.ID, TaskID: plan.NullID(on.ID), BlockingBlockerID: plan.NullID(last(d).ID)})
	save(t, s, other)
	d.Waits = append(d.Waits, plan.Wait{ID: plan.NewID(), PlanID: d.Plan.ID, BlockerID: plan.NullID(last(d).ID), BlockingTaskID: plan.NullID(on.ID)})
	if err := tryToSave(s, d); err == nil || !strings.Contains(err.Error(), "a blocker would close a loop: plan-b:B1 → ") {
		t.Errorf("got %v", err)
	}
}

// TestUnshownQuestionWaitGoes: a question that waits on a task that's gone, its blocker now external,
// isn't held by a wait the document can't show: saving the plan deletes that wait.
func TestUnshownQuestionWaitGoes(t *testing.T) {
	ctx := context.Background()
	s, d, _ := blockedFixture(t)
	q := plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.BlockerQuestion, Title: "Which?"}
	d = clone(d)
	d.Blockers = append(slices.Clone(d.Blockers), q)
	d.Waits = append(slices.Clone(d.Waits), plan.Wait{ID: plan.NewID(), PlanID: d.Plan.ID, BlockerID: plan.NullID(q.ID), BlockingTaskID: plan.NullID(task(d, "1.2").ID)})
	d = save(t, s, d).Doc
	// As when the watched task is deleted from another plan (trigger tasks_before_delete): its blocker is external.
	if _, err := s.DB().ExecContext(ctx, `UPDATE blockers SET kind = 'external', watched_task_id = NULL, title = 'gone' WHERE kind = 'task'`); err != nil {
		t.Fatal(err)
	}
	save(t, s, load(t, s, d.Plan.Slug))
	var n int
	if err := s.DB().QueryRowContext(ctx, `SELECT count(*) FROM blocker_waits WHERE waiting_blocker_id = ?`, q.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("the question still waits: %d rows, %v", n, err)
	}
}

// TestHeldCantChangeKind: an open action that another plan's task waits on isn't deleted by changing
// it to another kind either, which would free that task without an outcome.
func TestHeldCantChangeKind(t *testing.T) {
	s, d, _ := blockedFixture(t)
	s.SetChange(Change{Session: "human"}) // as the user, who may delete or drop what was asked
	d = save(t, s, action(d, "merge it")).Doc
	other := save(t, s, basic(t)).Doc
	other.Waits = append(other.Waits, plan.Wait{ID: plan.NewID(), PlanID: other.Plan.ID, TaskID: plan.NullID(other.Tasks[1].ID), BlockingBlockerID: plan.NullID(last(d).ID)})
	save(t, s, other)
	changed := clone(d)
	b := last(changed)
	b.Kind, b.TaskID = plan.BlockerExternal, plan.NullID(task(changed, "1.2").ID)
	if err := tryToSave(s, changed); err == nil || !strings.Contains(err.Error(), "can't be deleted: "+other.Plan.Slug+":"+other.Tasks[1].Slug+" waits on it") {
		t.Errorf("changed, or the wrong error: %v", err)
	}
}
