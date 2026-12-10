package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestRequestMoves goes through every move a request could make, from every state it can be in.
func TestRequestMoves(t *testing.T) {
	states := []string{
		"review/queued", "review/checking", "review/applying", "open/questions", "open/draft", "open/failed", "ready/answers",
		"done/changed", "done/unchanged", "dropped/",
	}
	// What each may become, besides dropped. A finished one becomes nothing.
	fromReview := []string{"review/queued", "review/checking", "review/applying", "open/questions", "open/draft", "open/failed", "done/changed", "done/unchanged"}
	allowed := map[string][]string{
		"review/queued": fromReview, "review/checking": fromReview, "review/applying": fromReview,
		"open/questions": {"review/queued", "open/questions", "open/draft", "open/failed", "ready/answers"},
		"open/failed":    {"review/queued", "open/questions", "open/draft", "open/failed", "ready/answers"},
		"open/draft":     {"review/queued", "open/questions", "open/draft", "open/failed", "ready/answers", "done/changed", "done/unchanged"},
		"ready/answers":  {"review/queued", "open/questions", "open/draft", "open/failed", "ready/answers"},
	}
	for _, from := range states {
		status, step, _ := strings.Cut(from, "/")
		r := Request{Status: status, Step: nonEmpty(step)}
		want := map[string]bool{}
		for _, to := range allowed[from] {
			want[to] = true
		}
		if OpenRequest(status) {
			want["dropped/"] = true
		}
		for _, to := range states {
			s, st, _ := strings.Cut(to, "/")
			if got := checkMove(r, s, st) == nil; got != want[to] {
				t.Errorf("%s to %s: allowed %v, want %v", from, to, got, want[to])
			}
		}
	}
}

// TestBlockerStates: a plan blocker's status follows its row and what it waits on, and a request's moves with its
// replies and checks.
func TestBlockerStates(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	d := save(t, s, basic(t)).Doc
	update := func(fn func(*Tx) error) error { return s.Update(ctx, fn) }
	check := func(r Request, issues ...string) Request {
		t.Helper()
		err := update(func(tx *Tx) (err error) {
			if r, err = tx.StartCheck(ctx, r.Slug); err != nil {
				return err
			}
			r, err = tx.SaveCheck(ctx, r.Slug, r.UpdatedAt, Check{Proposal: json.RawMessage(`{"changes": []}`), Issues: issues})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	var r Request
	if err := update(func(tx *Tx) (err error) {
		r, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestClose, Plans: []string{d.Plan.ID}, CheckOnly: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	is := func(what, want string) {
		t.Helper()
		if err := s.View(ctx, func(tx *Tx) (err error) { r, err = tx.Request(ctx, r.Slug); return err }); err != nil {
			t.Fatal(err)
		}
		got := r.Status + "/" + deref(r.Step)
		for _, b := range r.Blockers {
			got += " " + b.Slug + ":" + b.Status
			if (b.ResolvedAt != nil) != (b.Status == StatusDone || b.Status == StatusDropped) {
				t.Errorf("%s: %s is %s, resolved %v", what, b.Slug, b.Status, b.ResolvedAt)
			}
		}
		if got != want {
			t.Fatalf("%s: %q, want %q", what, got, want)
		}
	}
	check(r, "One?", "Two?")
	is("a check with questions", "open/questions B1:open B2:open")
	answer := func(b string) error {
		return update(func(tx *Tx) error { _, err := tx.AnswerRequestBlocker(ctx, r.Slug, b, "A"); return err })
	}
	resubmit := func() error {
		return update(func(tx *Tx) error { _, err := tx.ResubmitRequest(ctx, r.Slug); return err })
	}
	if err := answer("B1"); err != nil {
		t.Fatal(err)
	}
	is("one answered", "open/questions B1:ready B2:open")
	if err := resubmit(); err == nil {
		t.Error("sent with a question open")
	}
	if err := answer("B2"); err != nil {
		t.Fatal(err)
	}
	is("all answered", "ready/answers B1:ready B2:ready")
	if err := resubmit(); err != nil {
		t.Fatal(err)
	}
	is("sent", "review/queued B1:review B2:review")
	if err := update(func(tx *Tx) error {
		if _, err := tx.StartCheck(ctx, r.Slug); err != nil {
			return err
		}
		_, err := tx.FailRequest(ctx, r.Slug, "it stopped")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	is("the agent failed", "open/failed B1:ready B2:ready")
	if err := update(func(tx *Tx) error { return tx.RequeueRequest(ctx, r.Slug) }); !errors.Is(err, ErrRequestChanged) {
		t.Errorf("requeued one that isn't in review: %v", err)
	}
	if err := update(func(tx *Tx) error { _, err := tx.RetryRequest(ctx, r.Slug); return err }); err != nil {
		t.Fatal(err)
	}
	is("tried again", "review/queued B1:review B2:review")
	check(r, "Three?")
	is("the check closes what it was given, and asks more", "open/questions B1:done B2:done B3:open")
	if err := update(func(tx *Tx) error { _, err := tx.CancelRequest(ctx, r.Slug); return err }); err != nil {
		t.Fatal(err)
	}
	is("cancelled", "dropped/ B1:done B2:done B3:dropped")
	// Reopening changes the request's status only: its blockers stay as they were, nothing is queued, and it's logged.
	if err := update(func(tx *Tx) error { _, err := tx.ReopenRequest(ctx, r.Slug); return err }); err != nil {
		t.Fatal(err)
	}
	is("reopened", "open/reopened B1:done B2:done B3:dropped")
	var finished sql.NullString
	var logged int
	if err := s.DB().QueryRow("SELECT finished_at FROM requests WHERE slug = ?", r.Slug).Scan(&finished); err != nil || finished.Valid {
		t.Errorf("a reopened request's finished_at: %v, %v", finished, err)
	}
	if err := s.DB().QueryRow("SELECT count(*) FROM runs WHERE entity = 'requests' AND row_id = ? AND action = 'reopened'", r.ID).Scan(&logged); err != nil || logged != 1 {
		t.Errorf("reopen log rows: %d, %v", logged, err)
	}
	if err := update(func(tx *Tx) error { _, err := tx.ReopenRequest(ctx, r.Slug); return err }); err == nil {
		t.Error("reopened a request that is open")
	}
	if err := update(func(tx *Tx) error { _, err := tx.CancelRequest(ctx, r.Slug); return err }); err != nil {
		t.Fatal(err)
	}
	if err := answer("B3"); err == nil {
		t.Error("answered a blocker of a dropped request")
	}

	// A plan's: not_ready while it waits, then the user's, an agent's once sent back, and done.
	status := func(id, want string) {
		t.Helper()
		var got string
		if err := s.DB().QueryRow("SELECT status || '/' || coalesce(step, '') FROM blockers WHERE id = ?", id).Scan(&got); err != nil || got != want {
			t.Errorf("blocker %s: %q %v, want %q", id, got, err, want)
		}
	}
	waiting := d.Tasks[1]
	q := plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Slug: "B1", Kind: plan.BlockerQuestion, Title: "Which?"}
	edit := func(fn func(*plan.Document)) {
		t.Helper()
		doc, err := s.Load(ctx, d.Plan.Slug)
		if err != nil {
			t.Fatal(err)
		}
		fn(&doc)
		save(t, s, doc)
	}
	edit(func(doc *plan.Document) {
		doc.Blockers = append(doc.Blockers, q)
		doc.Waits = append(doc.Waits, plan.Wait{ID: plan.NewID(), PlanID: d.Plan.ID, BlockerID: plan.NullID(q.ID), BlockingTaskID: plan.NullID(waiting.ID)})
	})
	status(q.ID, "not_ready/")
	edit(func(doc *plan.Document) {
		for i := range doc.Tasks {
			if doc.Tasks[i].ID == waiting.ID {
				doc.Tasks[i].Status = plan.StatusCompleted
			}
		}
	})
	status(q.ID, "open/")
	set := func(outcome, resolved *string) {
		t.Helper()
		edit(func(doc *plan.Document) {
			for i := range doc.Blockers {
				if doc.Blockers[i].ID == q.ID {
					doc.Blockers[i].Outcome, doc.Blockers[i].ResolvedAt = outcome, resolved
				}
			}
		})
	}
	set(new("Clarify: which one?"), nil)
	status(q.ID, "review/clarify")
	set(new("A"), new("2026-12-02T00:00:00Z"))
	status(q.ID, "done/")
	s.SetChange(Change{Session: "human"}) // they replied, so dropping it is theirs
	set(new("Dropped: not needed"), new("2026-12-02T00:00:00Z"))
	status(q.ID, "dropped/")
	set(nil, nil)
	status(q.ID, "open/")
}
