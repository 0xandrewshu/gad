package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestHoldForReview: a new question is held back for a server with a reviewer, reworded until the user is asked, and not
// after. Open pages hear of it when a check begins and ends, also by time alone.
func TestHoldForReview(t *testing.T) {
	ctx := context.Background()
	s, d, _ := blockedFixture(t)
	s.clock = nil // the database compares with the real time
	d = save(t, s, action(d, "merge it", "1.1")).Doc
	id := last(d).ID
	update := func(fn func(*Tx) error) {
		t.Helper()
		if err := s.Update(ctx, fn); err != nil {
			t.Fatal(err)
		}
	}
	hold := func(want bool) {
		t.Helper()
		update(func(tx *Tx) error {
			held, err := tx.HoldForReview(ctx, id)
			if held != want {
				t.Errorf("held %v, want %v", held, want)
			}
			return err
		})
	}
	version := func() string {
		t.Helper()
		v, err := s.Version(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	hold(false) // no server
	s.SetChange(Change{Actor: "agent", Command: "serve", Machine: &Machine{ID: "01a24ead-0000-7000-8000-00000000000a", Host: "laptop"}})
	update(func(tx *Tx) error { return tx.SeeReviewer(ctx) })
	before := version()
	update(func(tx *Tx) error { return tx.SeeReviewer(ctx) })
	if version() != before {
		t.Error("saying that a reviewer is there makes pages load again")
	}
	hold(true)
	checking := version()
	if checking == before {
		t.Error("pages don't hear that a check began")
	}
	var filed []Filed
	update(func(tx *Tx) (err error) { filed, err = tx.Filed(ctx); return err })
	// The clock may have been set back since, but not the times that gad saves (lastTime).
	if len(filed) != 1 || filed[0].ID != id || filed[0].Until.After(time.Now().Add(FiledPickUp+clockStep)) || filed[0].Limit.Before(filed[0].Until) {
		t.Fatalf("filed: %+v", filed)
	}
	reword := func(title string) error {
		return s.Update(ctx, func(tx *Tx) error { return tx.RewriteQuestion(ctx, d.Plan.ID, id, title, "1. Merge it.") })
	}
	if err := reword("merge the branch"); err != nil {
		t.Fatal(err)
	}
	checking = version()
	if _, err := s.DB().ExecContext(ctx, `UPDATE blockers SET checking_until = '2026-12-12T00:00:00.000000Z' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if v := version(); v == checking {
		t.Error("pages don't hear that a check's time is up")
	}
	if err := reword("merge something else"); err == nil || !strings.Contains(err.Error(), "asked this already") {
		t.Errorf("reworded while the user is asked: %v", err)
	}
	if err := s.View(ctx, func(tx *Tx) error {
		now, err := tx.LoadByID(ctx, d.Plan.ID)
		if b := last(now); err == nil && (b.Title != "merge the branch" || b.Body == nil || *b.Body != "1. Merge it.") {
			t.Errorf("it reads %q, %v", b.Title, b.Body)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
