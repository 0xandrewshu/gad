package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestRemoveRequestPlan: a plan taken off a request is gone from its plans and no longer counts as its open request, a
// check that ran meanwhile or proposed changes is thrown away, and a request that can't do without it refuses.
func TestRemoveRequestPlan(t *testing.T) {
	ctx := context.Background()
	body := "Add a task."
	// fixture has plan-b and a second plan, and one request of the kind about both, or about plan-b alone.
	fixture := func(t *testing.T, kind string, both, draft bool) (*Store, Request, plan.Document) {
		t.Helper()
		s, d, _ := blockedFixture(t)
		other := basic(t)
		other = save(t, s, other).Doc
		plans := []string{d.Plan.ID}
		if both {
			plans = append(plans, other.Plan.ID)
		}
		var r Request
		in := NewRequest{Kind: kind, Plans: plans, CheckOnly: draft}
		if InWords(kind) {
			in.Body = &body
		}
		mustUpdate(t, s, func(tx *Tx) (err error) { r, err = tx.CreateRequest(ctx, in); return err })
		return s, r, other
	}
	remove := func(s *Store, r Request, ref string) (out Request, err error) {
		err = s.Update(ctx, func(tx *Tx) error { out, err = tx.RemoveRequestPlan(ctx, r.Slug, ref); return err })
		return out, err
	}

	t.Run("a name that another plan has since", func(t *testing.T) {
		s, r, other := fixture(t, RequestUpdate, false, false) // about plan-b alone
		renamed := clone(load(t, s, "plan-b"))
		renamed.Plan.Slug = "plan-b-old"
		save(t, s, renamed)
		taker := clone(load(t, s, other.Plan.Slug))
		taker.Plan.Slug = "plan-b"
		save(t, s, taker)
		if _, err := remove(s, r, "plan-b"); err == nil || !strings.Contains(err.Error(), "isn't about plan") {
			t.Errorf("removing by the name of a plan it isn't about: %v", err)
		}
	})

	t.Run("during a check", func(t *testing.T) {
		s, r, other := fixture(t, RequestUpdate, true, false)
		mustUpdate(t, s, func(tx *Tx) (err error) { r, err = tx.StartCheck(ctx, r.Slug); return err })
		got, err := remove(s, r, "plan-b")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Plans) != 1 || got.Plans[0].PlanID != other.Plan.ID || len(got.Removed) != 1 {
			t.Errorf("plans %+v, removed %+v", got.Plans, got.Removed)
		}
		if got.Status != StatusReview || deref(got.Step) != StepQueued {
			t.Errorf("it's %s/%s, want queued again", got.Status, deref(got.Step))
		}
		err = s.Update(ctx, func(tx *Tx) error { _, err := tx.SaveCheck(ctx, r.Slug, r.UpdatedAt, Check{}); return err })
		if !errors.Is(err, ErrRequestChanged) {
			t.Errorf("saving the old check: %v", err)
		}
		// plan-b is free for a request that needs it to itself.
		mustUpdate(t, s, func(tx *Tx) error {
			_, err := tx.CreateRequest(ctx, NewRequest{Kind: RequestClose, Plans: []string{got.Removed[0].PlanID}})
			return err
		})
		if _, err := remove(s, r, "plan-b"); err == nil || !strings.Contains(err.Error(), "isn't about") {
			t.Errorf("removing it twice: %v", err)
		}
	})

	t.Run("drafts", func(t *testing.T) {
		s, r, other := fixture(t, RequestUpdate, true, true)
		mustUpdate(t, s, func(tx *Tx) (err error) {
			if r, err = tx.StartCheck(ctx, r.Slug); err != nil {
				return err
			}
			proposal, err := json.Marshal(map[string]any{"changes": []Proposed{{Op: "task", Plan: "plan-b", Title: "New"}}})
			if err != nil {
				return err
			}
			_, err = tx.SaveCheck(ctx, r.Slug, r.UpdatedAt, Check{Proposal: proposal})
			return err
		})
		got, err := remove(s, r, other.Plan.ID) // by its ID too
		if err != nil {
			t.Fatal(err)
		}
		if got.Proposal != nil || got.Status != StatusReview || deref(got.Step) != StepQueued {
			t.Errorf("it's %s/%s with %s, want queued with no proposal", got.Status, deref(got.Step), got.Proposal)
		}
	})

	t.Run("finished", func(t *testing.T) {
		s, r, _ := fixture(t, RequestClose, false, false)
		mustUpdate(t, s, func(tx *Tx) error { _, err := tx.CancelRequest(ctx, r.Slug); return err })
		got, err := remove(s, r, "plan-b")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Plans) != 0 || got.Status != StatusDropped {
			t.Errorf("it's %s about %+v", got.Status, got.Plans)
		}
	})

	t.Run("refused", func(t *testing.T) {
		s, r, _ := fixture(t, RequestClose, false, false)
		if _, err := remove(s, r, "plan-b"); err == nil || !strings.Contains(err.Error(), "cancel it instead") {
			t.Errorf("an open close's only plan: %v", err)
		}
		s, r, other := fixture(t, RequestCombine, true, false)
		if _, err := remove(s, r, other.Plan.Slug); err == nil || !strings.Contains(err.Error(), "cancel it instead") {
			t.Errorf("one of an open combine's two: %v", err)
		}
	})
}

func mustUpdate(t *testing.T, s *Store, f func(tx *Tx) error) {
	t.Helper()
	if err := s.Update(context.Background(), f); err != nil {
		t.Fatal(err)
	}
}
