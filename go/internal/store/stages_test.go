package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestRunStages: a run's live stage keeps other runs off the same thing, until it ends or is too old, and a run that
// lost its stage can't go on.
func TestRunStages(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	const limit = time.Minute
	mine := RunStage{Entity: RunRequest, RowID: "r", Session: "mine", Kind: "check", Stage: StageQueued}
	theirs := mine
	theirs.Session = "theirs"
	claim := func(r RunStage) error {
		return s.Update(ctx, func(tx *Tx) error { return tx.ClaimRun(ctx, r, limit) })
	}
	last := func() (out RunStage) {
		t.Helper()
		if err := s.View(ctx, func(tx *Tx) error {
			l, err := tx.LastRunStage(ctx, RunRequest, "r", "check")
			if l != nil {
				out = *l
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if err := claim(mine); err != nil {
		t.Fatal(err)
	}
	var claimed *ClaimedError
	if err := claim(theirs); !errors.As(err, &claimed) || claimed.Session != "mine" {
		t.Errorf("claimed twice: %v", err)
	}
	reply := theirs
	reply.Kind = "reply"
	if err := claim(reply); err != nil {
		t.Errorf("a run of another kind: %v", err)
	}
	mine.Stage, mine.Model = StageDrafting, "claude-opus-5-5"
	if err := s.Update(ctx, func(tx *Tx) error { return tx.NextRunStage(ctx, mine, StageDone, "") }); err != nil {
		t.Fatal(err)
	}
	if got := last(); got.Stage != StageDrafting || got.Model != mine.Model || got.EndedAt != "" {
		t.Errorf("the second stage: %+v", got)
	}

	if _, err := s.DB().ExecContext(ctx, `UPDATE run_stages SET created_at = ? WHERE session = 'mine'`, time.Now().Add(-limit-time.Second).UTC().Format(timeFormat)); err != nil {
		t.Fatal(err)
	}
	if err := claim(theirs); err != nil {
		t.Errorf("one older than the limit still holds it: %v", err)
	}
	for what, f := range map[string]func(*Tx) error{
		"next": func(tx *Tx) error { return tx.NextRunStage(ctx, mine, StageDone, "") },
		"end":  func(tx *Tx) error { return tx.EndRunStage(ctx, mine, StageDone, "") },
	} {
		if err := s.Update(ctx, f); !errors.Is(err, ErrStageLost) {
			t.Errorf("%s after another run took it: %v, want ErrStageLost", what, err)
		}
	}
	if err := s.Update(ctx, func(tx *Tx) error { return tx.EndRunStage(ctx, theirs, StageFailed, "why") }); err != nil {
		t.Fatal(err)
	}
	if got := last(); got.Session != "theirs" || got.Outcome != StageFailed || got.Note != "why" || got.EndedAt == "" {
		t.Errorf("ended: %+v", got)
	}
	if err := claim(mine); err != nil {
		t.Errorf("after it ended: %v", err)
	}
}
