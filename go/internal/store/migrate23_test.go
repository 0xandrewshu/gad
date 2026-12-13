package store

import (
	"context"
	"testing"
	"time"
)

// TestMigrate23 takes a question that's being checked down to version 22, where it's asked, and up again. Only one stage of a thing can be live.
func TestMigrate23(t *testing.T) {
	ctx := context.Background()
	s, d, _ := blockedFixture(t)
	d = save(t, s, action(d, "merge it", "1.1")).Doc
	id := last(d).ID
	if err := s.Update(ctx, func(tx *Tx) error { return tx.SetBlockerChecking(ctx, id, time.Now().Add(time.Minute)) }); err != nil {
		t.Fatal(err)
	}
	stage := func(stageID string) error {
		_, err := s.DB().ExecContext(ctx, `INSERT INTO run_stages (id, plan_id, entity, row_id, session, kind, stage, created_at, updated_at)
			VALUES (?, ?, 'blockers', ?, 'serve-x', 'filed', 'queued', '2026-12-12T00:00:00Z', '2026-12-12T00:00:00Z')`, stageID, d.Plan.ID, id)
		return err
	}
	if err := stage("one"); err != nil {
		t.Fatal(err)
	}
	if err := stage("two"); err == nil {
		t.Error("a second live stage for the same question was saved")
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE run_stages SET ended_at = '2026-12-12T00:00:01Z', outcome = 'done'`); err != nil {
		t.Fatal(err)
	}
	if err := stage("two"); err != nil {
		t.Errorf("a stage after one that ended: %v", err)
	}

	is := func(what, want string) {
		t.Helper()
		var got string
		if err := s.DB().QueryRowContext(ctx, `SELECT status || '/' || coalesce(step, '') FROM blockers WHERE id = ?`, id).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %q (%v), want %q", what, got, err, want)
		}
	}
	is("being checked", "not_ready/checking")
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 22); err != nil {
		t.Fatal(err)
	}
	is("at version 22", "open/")
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	is("at version 23 again", "open/")
}
