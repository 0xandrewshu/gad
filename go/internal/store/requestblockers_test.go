package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"gad/internal/plan"
)

// TestAnswerDropsSavedProposal: changing an answer after a check saved its proposal, before gad carried
// it out, drops the proposal and queues the request for another check; while a check runs, it only moves updated_at.
func TestAnswerDropsSavedProposal(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	var r Request
	err := s.Update(ctx, func(tx *Tx) (err error) {
		if r, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestGeneral, Body: new("Explain 1.2.")}); err != nil {
			return err
		}
		if _, err = tx.AddRequestBlocker(ctx, r.Slug, NewRequestBlocker{Kind: plan.BlockerQuestion, Title: "Which?"}); err != nil {
			return err
		}
		if _, err = tx.AnswerRequestBlocker(ctx, r.Slug, "B1", "A: the first."); err != nil {
			return err
		}
		r, err = tx.StartCheck(ctx, r.Slug)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// While the check runs, a new answer moves updated_at: its result isn't saved.
	tick()
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.AnswerRequestBlocker(ctx, r.Slug, "B1", "B: the second."); return err }); err != nil {
		t.Fatal(err)
	}
	err = s.Update(ctx, func(tx *Tx) error {
		_, err := tx.SaveCheck(ctx, r.Slug, r.UpdatedAt, Check{Proposal: json.RawMessage(`{"changes": []}`)})
		return err
	})
	if !errors.Is(err, ErrRequestChanged) {
		t.Errorf("a check that started before the answer: %v", err)
	}
	// A saved proposal goes with a new answer.
	tick()
	err = s.Update(ctx, func(tx *Tx) (err error) {
		if r, err = tx.Request(ctx, r.Slug); err != nil {
			return err
		}
		if r, err = tx.SaveCheck(ctx, r.Slug, r.UpdatedAt, Check{Proposal: json.RawMessage(`{"changes": []}`)}); err != nil {
			return err
		}
		if r.Status != RequestChecking || r.Proposal == nil {
			t.Fatalf("after the check: %s, proposal %s", r.Status, r.Proposal)
		}
		_, err = tx.AnswerRequestBlocker(ctx, r.Slug, "B1", "A: the first, after all.")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	err = s.View(ctx, func(tx *Tx) (err error) { r, err = tx.Request(ctx, r.Slug); return err })
	if err != nil || r.Status != RequestQueued || r.Proposal != nil {
		t.Errorf("after the new answer: %s, proposal %s, %v", r.Status, r.Proposal, err)
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.CarryOut(ctx, r.Slug); return err }); err == nil {
		t.Error("the old proposal was carried out")
	}
}
