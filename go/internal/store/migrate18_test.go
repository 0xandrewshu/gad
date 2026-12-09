package store

import (
	"context"
	"path/filepath"
	"testing"
)

// TestMigrate18 puts a row in each old state at version 17, and checks the state each gets.
func TestMigrate18(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "gad.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test cleanup
	d := save(t, s, basic(t)).Doc
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	const at, later, draft, none = "2026-12-01T00:00:00Z", "2026-12-02T00:00:00Z", `{"changes":[{}]}`, `{"changes":[]}`
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB().ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	requests, blockers := map[string]string{}, map[string]string{} // slug or ID: "status/step"
	request := func(slug, want, status string, checkOnly bool, proposal, planID, created string) {
		t.Helper()
		var prop any
		if proposal != "" {
			prop = proposal
		}
		var finished any
		if status == "done" || status == "checked" || status == "failed" || status == "cancelled" {
			finished = at
		}
		exec(`INSERT INTO requests (id, slug, title, kind, status, check_only, proposal, actor, finished_at, created_at, updated_at)
			VALUES (?, ?, 'x', 'close', ?, ?, ?, 'user', ?, ?, ?)`, "r"+slug, slug, status, checkOnly, prop, finished, created, created)
		exec(`INSERT INTO request_plans (id, request_id, plan_id, plan_slug, role, created_at, updated_at) VALUES (?, ?, ?, 'p', 'source', ?, ?)`,
			"rp"+slug, "r"+slug, planID, created, created)
		requests[slug] = want
	}
	blocker := func(id, want, requestSlug, kind, outcome, resolved, said string) {
		t.Helper()
		var planID, requestID, out, res any = d.Plan.ID, nil, nil, nil
		if requestSlug != "" {
			planID, requestID = nil, "r"+requestSlug
		}
		if outcome != "" {
			out = outcome
		}
		if resolved != "" {
			res = resolved
		}
		exec(`INSERT INTO blockers (id, plan_id, request_id, slug, title, kind, outcome, resolved_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'x', ?, ?, ?, ?, ?)`, id, planID, requestID, id, kind, out, res, at, at)
		if said != "" {
			exec(`INSERT INTO comments (id, blocker_id, kind, body, actor, created_at, updated_at) VALUES (?, ?, ?, 'x', 'user', ?, ?)`, "c"+id, id, said, at, at)
		}
		blockers[id] = want
	}
	request("1", "review/queued", "queued", false, "", "p1", at)
	request("2", "review/checking", "checking", false, "", "p2", at)
	request("3", "review/applying", "checking", false, draft, "p3", at)
	request("4", "open/questions", "waiting", false, "", "p4", at)
	blocker("open", "open/", "4", "user_question", "", "", "")
	request("5", "ready/answers", "waiting", false, "", "p5", at)
	blocker("answered", "ready/", "5", "user_question", "A", at, "answer")
	blocker("sentback", "ready/clarify", "5", "user_question", "", "", "send_back")
	request("6", "open/draft", "waiting", true, draft, "p6", at)
	// A reply waiting to be sent counts before the drafts it was written about.
	request("15", "ready/answers", "waiting", true, draft, "p15", at)
	blocker("onDraft", "ready/", "15", "user_question", "A", at, "answer")
	// A check is the request's comment, not the blocker's: an answer it already read stays done.
	request("16", "open/questions", "waiting", false, "", "p16", at)
	blocker("read", "done/", "16", "user_question", "A", at, "answer")
	blocker("asked", "open/", "16", "user_question", "", "", "")
	exec(`INSERT INTO comments (id, request_id, kind, body, actor, created_at, updated_at) VALUES ('checked', 'r16', 'check', 'x', 'agent', ?, ?)`, later, later)
	request("7", "review/queued", "queued", false, "", "p7", at)
	blocker("sent", "review/", "7", "user_question", "A", at, "answer")
	request("8", "open/draft", "checked", true, draft, "p8", at)
	request("9", "done/unchanged", "checked", true, none, "p9", at)
	request("10", "open/failed", "failed", false, "", "p10", at)
	request("11", "dropped/", "failed", false, "", "shared", at)
	request("12", "done/unchanged", "done", false, "", "shared", later)
	request("13", "dropped/", "cancelled", false, "", "p13", at)
	blocker("cancelled", "dropped/", "13", "user_question", "", "", "")
	request("14", "done/changed", "done", false, "", "p14", at)
	exec(`INSERT INTO comments (id, request_id, kind, body, actor, created_at, updated_at) VALUES ('step', 'r14', 'step', 'x', 'gad', ?, ?)`, at, at)
	blocker("mine", "open/", "", "user_question", "", "", "")
	blocker("resolved", "done/", "", "user_question", "A", at, "")
	blocker("dropped", "dropped/", "", "user_action", "Dropped: no need", at, "")
	blocker("clarify", "review/clarify", "", "user_question", "Clarify: what?", "", "")
	blocker("changes", "review/changes", "", "user_question", "Request changes: no", "", "")
	blocker("outside", "not_ready/", "", "external", "", "", "")
	blocker("waits", "not_ready/", "", "user_question", "", "", "")
	exec(`INSERT INTO blocker_waits (id, plan_id, waiting_blocker_id, blocker_id, created_at, updated_at) VALUES ('w', ?, 'waits', 'mine', ?, ?)`, d.Plan.ID, at, at)
	exec(`DELETE FROM change_pending`) // what the inserts above recorded

	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	state := func(table, column, key string) (got string, resolved bool) {
		t.Helper()
		closed := "finished_at"
		if table == "blockers" {
			closed = "resolved_at"
		}
		q := "SELECT status || '/' || coalesce(step, ''), " + closed + " IS NOT NULL FROM " + table + " WHERE " + column + " = ?"
		if err := s.DB().QueryRowContext(ctx, q, key).Scan(&got, &resolved); err != nil {
			t.Fatal(err)
		}
		return got, resolved
	}
	for _, c := range []struct {
		table, column string
		want          map[string]string
	}{{"requests", "slug", requests}, {"blockers", "id", blockers}} {
		for key, want := range c.want {
			got, resolved := state(c.table, c.column, key)
			closed := want[0] == 'd' // done or dropped
			if got != want || resolved != closed {
				t.Errorf("%s %s: %s, resolved %v; want %s, %v", c.table, key, got, resolved, want, closed)
			}
		}
	}
	var staged int
	if err := s.DB().QueryRowContext(ctx, `SELECT count(*) FROM change_pending`).Scan(&staged); err != nil || staged != 0 {
		t.Errorf("the migration recorded %d changes, %v", staged, err)
	}
}
