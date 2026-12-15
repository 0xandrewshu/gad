package store

import (
	"context"
	"testing"
	"time"

	"gad/internal/plan"
)

// TestBlockerChecking: a question that a second agent checks isn't the user's yet, though it holds up its tasks. It's
// asked once the check ends, or once its time has passed, also when nothing writes to the database then.
func TestBlockerChecking(t *testing.T) {
	ctx := context.Background()
	s, d, _ := blockedFixture(t)
	d = save(t, s, action(d, "merge it", "1.1")).Doc
	id := last(d).ID
	update := func(fn func(*Tx) error) {
		t.Helper()
		if err := s.Update(ctx, fn); err != nil {
			t.Fatal(err)
		}
	}
	checking := func(d time.Duration) {
		t.Helper()
		update(func(tx *Tx) error { return tx.SetBlockerChecking(ctx, id, time.Now().Add(d)) })
	}
	is := func(what, want string, yours bool) {
		t.Helper()
		if err := s.View(ctx, func(tx *Tx) error {
			stamps, err := tx.BlockerStamps(ctx, d.Plan.ID)
			if err != nil {
				return err
			}
			if got := stamps[id].Status + "/" + stamps[id].Step; got != want {
				t.Errorf("%s: %s, want %s", what, got, want)
			}
			rows, err := tx.q.ListYours(ctx)
			if err != nil {
				return err
			}
			if got := len(rows) > 0; got != yours {
				t.Errorf("%s: waits on the user %v, want %v", what, got, yours)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if got := statusOf(t, s, "plan-b", "1.1"); got != plan.StatusBlocked {
			t.Errorf("%s: its task is %s, want blocked", what, got)
		}
	}
	is("filed", "open/", true)
	before := last(d).Title

	// A write sees what it just changed, though it asked before.
	update(func(tx *Tx) error {
		for _, want := range []string{"open", "not_ready"} {
			stamps, err := tx.BlockerStamps(ctx, d.Plan.ID)
			if err != nil {
				return err
			}
			if got := stamps[id].Status; got != want {
				t.Errorf("within a write: %s, want %s", got, want)
			}
			if err := tx.SetBlockerChecking(ctx, id, time.Now().Add(time.Minute)); err != nil {
				return err
			}
		}
		return tx.SetBlockerChecked(ctx, id)
	})
	checking(time.Minute)
	is("being checked", "not_ready/checking", false)

	// The time passes, and nothing but this column changes: the stored status stays behind, as with no server running.
	if _, err := s.DB().ExecContext(ctx, `UPDATE blockers SET checking_until = '2026-12-12T00:00:00.000000Z' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := s.DB().QueryRowContext(ctx, `SELECT status FROM blockers WHERE id = ?`, id).Scan(&stored); err != nil || stored != StatusNotReady {
		t.Fatalf("stored status %q (%v), want it still not_ready", stored, err)
	}
	is("its time has passed", "open/", true)
	update(func(*Tx) error { return nil })
	if err := s.DB().QueryRowContext(ctx, `SELECT status FROM blockers WHERE id = ?`, id).Scan(&stored); err != nil || stored != StatusOpen {
		t.Errorf("stored status after the next write %q (%v), want open", stored, err)
	}

	checking(time.Minute)
	update(func(tx *Tx) error { return tx.SetBlockerChecked(ctx, id) })
	is("checked", "open/", true)

	// The user's reply counts, though the check hasn't ended.
	checking(time.Minute)
	outcome := "merged"
	last(d).Outcome = &outcome
	d = save(t, s, d).Doc
	is("answered early", "review/", false)
	if got := last(d).Title; got != before {
		t.Errorf("title %q, want %q", got, before)
	}
}
