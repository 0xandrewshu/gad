package store

import (
	"context"
	"errors"
	"testing"

	"gad/internal/plan"
)

// A plan's review times: set and cleared by SetHumanReview and SetAIReview without moving updated_at, undone like any
// change, and ChangesSince counts the changes to the plan's text after a review, not a status move or the review itself.
func TestPlanReview(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	d := save(t, s, basic(t)).Doc
	id := d.Plan.ID
	update := func(fn func(tx *Tx) error) {
		t.Helper()
		tick()
		if err := s.Update(ctx, fn); err != nil {
			t.Fatal(err)
		}
	}
	review := func() (r PlanReview) {
		t.Helper()
		if err := s.View(ctx, func(tx *Tx) (err error) { r, err = tx.PlanReview(ctx, id); return err }); err != nil {
			t.Fatal(err)
		}
		return r
	}
	since := func(at string) (ids []string) {
		t.Helper()
		if err := s.View(ctx, func(tx *Tx) (err error) { ids, err = tx.ChangesSince(ctx, id, at); return err }); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	updatedAt := func() (at string) {
		t.Helper()
		if err := s.DB().QueryRow(`SELECT updated_at FROM plans WHERE id = ?`, id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	lastChange := func() (c string) {
		t.Helper()
		if err := s.DB().QueryRow(`SELECT max(id) FROM changes`).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	setHuman := func(reviewed bool) (changed bool) {
		t.Helper()
		tick()
		user := Change{Actor: "user", Command: "plans review", Session: "human"}
		if err := s.UpdateAs(ctx, user, func(tx *Tx) (err error) { changed, err = tx.SetHumanReview(ctx, id, reviewed); return err }); err != nil {
			t.Fatal(err)
		}
		return changed
	}

	// An agent marks the user's review only with their words.
	agent := Change{Actor: "agent", Command: "plans review", Session: "s1"}
	mark := func(tx *Tx) error { _, err := tx.SetHumanReview(ctx, id, true); return err }
	if err := s.UpdateAs(ctx, agent, mark); err == nil {
		t.Error("an agent marked the user's review without their words")
	}
	agent.UserAsked = "I read it, mark it reviewed"
	if err := s.UpdateAs(ctx, agent, mark); err != nil {
		t.Errorf("an agent with the user's words: %v", err)
	}
	if !setHuman(false) {
		t.Error("clearing the agent's mark changed nothing")
	}

	if r := review(); r != (PlanReview{}) {
		t.Errorf("a new plan: %+v, want no review", r)
	}
	if setHuman(false) {
		t.Error("clearing a review the plan doesn't have reported a change")
	}
	before := updatedAt()
	if !setHuman(true) {
		t.Error("marking it reviewed changed nothing")
	}
	reviewed := review().HumanAt
	if reviewed == "" {
		t.Fatal("marked reviewed, but no time")
	}
	if got := updatedAt(); got != before {
		t.Errorf("a review moved updated_at from %s to %s", before, got)
	}
	if got := since(reviewed); len(got) != 0 {
		t.Errorf("right after the review: %d changes since, want 0", len(got))
	}

	// A status move isn't a change to the text; a new title is.
	d.Tasks[0].Status = plan.StatusInProgress
	tick()
	save(t, s, d)
	if got := since(reviewed); len(got) != 0 {
		t.Errorf("after a status move: %d changes since, want 0", len(got))
	}
	d.Tasks[0].Title += " (renamed)"
	tick()
	save(t, s, d)
	renamed := lastChange()
	if got := since(reviewed); len(got) != 1 || got[0] != renamed {
		t.Errorf("after a rename: changes since %v, want [%s]", got, renamed)
	}
	if err := s.View(ctx, func(tx *Tx) error {
		r, err := tx.Review(ctx, id)
		if err == nil && (r.HumanAt == nil || *r.HumanAt != reviewed || r.HumanChanges != 1 || r.AIAt != nil || r.AIChanges != 0) {
			t.Errorf("Review after a rename: %+v", r)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if all := since(""); len(all) < 2 {
		t.Errorf("never reviewed: %d changes since, want the plan's creation and the rename at least", len(all))
	}

	// Clearing the review, then undoing that, puts the time back.
	if !setHuman(false) {
		t.Error("clearing the review changed nothing")
	}
	if r := review(); r.HumanAt != "" {
		t.Errorf("cleared: %+v", r)
	}
	update(func(tx *Tx) error { _, err := tx.Undo(ctx, []string{lastChange()}, UndoStop); return err })
	if got := review().HumanAt; got != reviewed {
		t.Errorf("after undoing the clear: %q, want %q", got, reviewed)
	}

	// An AI's review: its time and model, cleared together.
	update(func(tx *Tx) error { _, err := tx.SetAIReview(ctx, id, "opus_5.5"); return err })
	if r := review(); r.AIAt == "" || r.AIModel != "opus_5.5" || r.HumanAt != reviewed {
		t.Errorf("after an AI review: %+v", r)
	}
	var changed bool
	update(func(tx *Tx) (err error) { changed, err = tx.SetAIReview(ctx, id, ""); return err })
	if r := review(); !changed || r.AIAt != "" || r.AIModel != "" {
		t.Errorf("after clearing the AI review: %+v, changed %v", r, changed)
	}
	update(func(tx *Tx) (err error) { changed, err = tx.SetAIReview(ctx, id, ""); return err })
	if changed {
		t.Error("clearing an AI review the plan doesn't have reported a change")
	}

	if err := s.View(ctx, func(tx *Tx) error { _, err := tx.PlanReview(ctx, "no-such-plan"); return err }); !errors.Is(err, ErrNotFound) {
		t.Errorf("a plan that doesn't exist: %v, want ErrNotFound", err)
	}
}

// Migration 3 sets a plan's review time from an approved "Is this plan ready to start?", recorded in history, drops the
// open ones with an outcome that says why, and lets the tasks only they held start: in progress if they have a Work Log
// entry, else to do. A question of the user's own that only begins the same way stays. Down takes the columns away again.
func TestMigrateReviewTimes(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Plan a's question was approved; plan b's is open and holds 1.1 and 1.3 alone, and 1.2 with another open question;
	// 1.3 has a Work Log entry. Plan c has only a question of the user's own that begins the same way.
	exec(`INSERT INTO plans (id, slug, title, updated_at) VALUES ('a', 'a', 'A', 'now'), ('b', 'b', 'B', 'now'), ('c', 'c', 'C', 'now')`)
	exec(`INSERT INTO phases (id, plan_id, slug, title, created_at, updated_at) VALUES ('ph', 'b', '1', 'One', 'now', 'now')`)
	exec(`INSERT INTO tasks (id, plan_id, phase_id, slug, title, status, priority, created_at, updated_at) VALUES
		('t1', 'b', 'ph', '1.1', 'T1', 'blocked', 'medium', 'now', 'now'),
		('t2', 'b', 'ph', '1.2', 'T2', 'blocked', 'medium', 'now', 'now'),
		('t3', 'b', 'ph', '1.3', 'T3', 'blocked', 'medium', 'now', 'now')`)
	exec(`INSERT INTO notes (id, plan_id, task_id, slug, title, kind, body, rank, created_at, updated_at) VALUES
		('n3', 'b', 't3', 'log_task_1.3', '', 'log', '- **1.3**: started', 'a', 'now', 'now')`)
	exec(`INSERT INTO blockers (id, plan_id, slug, title, kind, outcome, resolved_at, status, created_at, updated_at) VALUES
		('qa', 'a', 'B1', 'Is this plan ready to start?', 'user_question', 'Approve: go', '2026-12-01T10:00:00Z', 'done', 'now', 'now'),
		('qb', 'b', 'B1', 'Is this plan ready to start?', 'user_question', NULL, NULL, 'open', 'now', 'now'),
		('qo', 'b', 'B2', 'Which colour?', 'user_question', NULL, NULL, 'open', 'now', 'now'),
		('qc', 'c', 'B1', 'Is this plan ready to start? The API part', 'user_question', NULL, NULL, 'open', 'now', 'now')`)
	exec(`INSERT INTO blocker_waits (id, plan_id, task_id, blocker_id, created_at, updated_at) VALUES
		('w1', 'b', 't1', 'qb', 'now', 'now'), ('w2', 'b', 't2', 'qb', 'now', 'now'), ('w3', 'b', 't2', 'qo', 'now', 'now'),
		('w4', 'b', 't3', 'qb', 'now', 'now')`)
	exec(`DELETE FROM change_pending`)
	exec(`INSERT INTO changes (id, actor, command, created_at) VALUES ('c0', 'user', 'plans create', 'now')`) // a database with history

	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	str := func(q string) string {
		t.Helper()
		var v *string
		if err := s.DB().QueryRow(q).Scan(&v); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if v == nil {
			return "NULL"
		}
		return *v
	}
	for q, want := range map[string]string{
		`SELECT last_human_review_at FROM plans WHERE id = 'a'`: "2026-12-01T10:00:00Z",
		`SELECT last_human_review_at FROM plans WHERE id = 'b'`: "NULL",
		`SELECT last_human_review_at FROM plans WHERE id = 'c'`: "NULL",
		`SELECT status FROM blockers WHERE id = 'qb'`:           "dropped",
		`SELECT status FROM blockers WHERE id = 'qa'`:           "done",
		`SELECT status FROM blockers WHERE id = 'qo'`:           "open",
		`SELECT status FROM tasks WHERE id = 't1'`:              "todo",
		`SELECT status FROM tasks WHERE id = 't2'`:              "blocked",
		`SELECT status FROM tasks WHERE id = 't3'`:              "in_progress",
		`SELECT status FROM blockers WHERE id = 'qc'`:           "open",
		// The baseline records the review time with plan a's row.
		`SELECT json_extract(row, '$.last_human_review_at') FROM change_items WHERE entity = 'plans' AND row_id = 'a'`: "2026-12-01T10:00:00Z",
		`SELECT count(*) FROM change_pending`: "0",
	} {
		if got := str(q); got != want {
			t.Errorf("%s: %s, want %s", q, got, want)
		}
	}
	if got := str(`SELECT outcome FROM blockers WHERE id = 'qb'`); got == "NULL" || str(`SELECT resolved_at FROM blockers WHERE id = 'qb'`) == "NULL" {
		t.Errorf("the dropped question has outcome %q and no resolved_at", got)
	}

	if _, err := p.DownTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if got := str(`SELECT count(*) FROM pragma_table_info('plans') WHERE name LIKE 'last_%review%'`); got != "0" {
		t.Errorf("after Down: %s review columns, want 0", got)
	}
}
