package cli

import (
	"strings"
	"testing"

	"gad/internal/plan"
)

// A reply leaves a question open until a review closes it (migration 00018): tasks next offers it, one call can
// record and close it, and a concern asks again once.
func TestReplyAndReview(t *testing.T) {
	t.Parallel()
	db := basicCopies(t, "basic")
	run := func(args ...string) string { return mustRun(t, append(args, "--db", db)...) }
	q := blockerOf(t, run("blockers", "create", `{"kind": "user_question", "holds": ["basic:1.2"], "title": "Keep it?"}`))
	if q.Status != "open" {
		t.Fatalf("new question: %s", q.Status)
	}
	get := func() plan.StoredBlocker { return blockerOf(t, run("blockers", "get", q.ID)) }
	answer := func() { run("blockers", "update", q.ID, `{"outcome": "Yes"}`) }

	answer()
	if b := get(); b.Status != "review" || b.ResolvedAt != nil || !b.Open {
		t.Fatalf("answered: %+v", b)
	}
	if n := nextOf(t, run("tasks", "next", "basic")); n.Question == nil || n.Question.ID != q.ID {
		t.Fatalf("next: %+v", n.Question)
	}
	run("blockers", "update", q.ID, `{"outcome": null, "review": "Yes to what?", "updated_at": "`+get().UpdatedAt+`"}`)
	if b := get(); b.Status != "open" || b.Outcome != nil {
		t.Fatalf("asked again: %+v", b)
	}
	answer()
	run("blockers", "update", q.ID, `{"outcome": null, "review": "Still.", "updated_at": "`+get().UpdatedAt+`"}`)
	if b := get(); b.Status != "open" || b.Outcome != nil {
		t.Fatalf("asked a second time: %+v", b)
	}
	answer()
	run("blockers", "update", q.ID, `{"review": "1.2 can keep it."}`)
	if b := get(); b.Status != "done" || b.ResolvedAt == nil || b.Open {
		t.Fatalf("closed: %+v", b)
	}
	run("blockers", "update", q.ID, `{"resolved_at": null}`)
	if b := get(); b.Status != "open" || b.Outcome != nil {
		t.Fatalf("reopened: %+v", b)
	}
	run("blockers", "update", q.ID, `{"outcome": "No", "review": "Nothing to keep."}`)
	if b := get(); b.Status != "done" {
		t.Fatalf("one call: %+v", b)
	}
	run("blockers", "update", q.ID, `{"resolved_at": null}`)
	run("blockers", "update", q.ID, `{"outcome": "Dropped: not needed"}`)
	if b := get(); b.Status != "dropped" {
		t.Fatalf("dropped: %+v", b)
	}
}

// A blank reply is refused, an action's reply may begin like a send-back, and a deleted reply comes back unsent as it
// was, through delete's own output or undo.
func TestReplyEdges(t *testing.T) {
	t.Parallel()
	db := basicCopies(t, "basic")
	run := func(args ...string) string { return mustRun(t, append(args, "--db", db)...) }
	q := blockerOf(t, run("blockers", "create", `{"kind": "user_question", "title": "Keep it?", "plan_id": "`+planIDOf(t, db)+`"}`))
	code, _, stderr := runWithIDs("", plan.NewID, "blockers", "update", q.ID, `{"outcome": " "}`, "--db", db)
	if code != ExitError || !strings.Contains(stderr, "blank") {
		t.Fatalf("blank reply: exit %d, %s", code, stderr)
	}
	a := blockerOf(t, run("blockers", "create", `{"kind": "user_action", "holds": ["basic:1.2"], "title": "Turn it on"}`))
	run("blockers", "update", a.ID, `{"outcome": "Clarify: access is on now"}`)
	run("blockers", "update", a.ID, `{"review": "It's on."}`)
	if b := blockerOf(t, run("blockers", "get", a.ID)); b.Status != "done" {
		t.Fatalf("action reply: %+v", b)
	}
	unsent := plan.NewID()
	run("blockers", "create", `{"kind": "user_question", "holds": ["basic:1.2"], "title": "Ship it?", "id": "`+unsent+`", "outcome": "Yes", "status": "ready"}`)
	if b := blockerOf(t, run("blockers", "get", unsent)); b.Status != "ready" {
		t.Fatalf("restored: %s", b.Status)
	}
}

// Undoing a delete brings a reply back unsent: history has no status, and sending it is the user's to do.
func TestUndoDeletedReply(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	q := blockerOf(t, u.run("setup", "blockers", "create", `{"kind": "user_question", "plan_id": "p", "title": "Keep it?", "body": "It is old. Should it stay?"}`))
	u.run("setup", "blockers", "update", q.ID, `{"outcome": "Yes"}`)
	u.undo(u.do("human", "blockers", "delete", q.ID))
	if b := blockerOf(t, u.run("setup", "blockers", "get", q.ID)); b.Status != "ready" {
		t.Fatalf("restored: %s", b.Status)
	}
}

// "Other:" sends a question or an action back: it stays open, a review
// can't close it, and the agent clears it with {"outcome": null} once it has done what the note says.
func TestOtherIsNoAnswer(t *testing.T) {
	t.Parallel()
	db := basicCopies(t, "basic")
	run := func(args ...string) string { return mustRun(t, append(args, "--db", db)...) }
	q := blockerOf(t, run("blockers", "create", `{"kind": "user_question", "holds": ["basic:1.2"], "title": "Keep it?"}`))
	a := blockerOf(t, run("blockers", "create", `{"kind": "user_action", "holds": ["basic:1.2"], "title": "Turn it on"}`))
	for _, b := range []plan.StoredBlocker{q, a} {
		run("blockers", "update", b.ID, `{"outcome": "Other: not needed, 1.3 covers it"}`)
		got := blockerOf(t, run("blockers", "get", b.ID))
		if got.Status != "review" || got.ResolvedAt != nil || !got.SentBack() {
			t.Fatalf("%s: %+v", b.Kind, got)
		}
		code, _, stderr := runWithIDs("", plan.NewID, "blockers", "update", b.ID, `{"review": "done"}`, "--db", db)
		if code != ExitError || !strings.Contains(stderr, "sent it back") {
			t.Errorf("%s reviewed: exit %d, %s", b.Kind, code, stderr)
		}
		run("blockers", "update", b.ID, `{"outcome": null, "updated_at": "`+got.UpdatedAt+`"}`)
		if got := blockerOf(t, run("blockers", "get", b.ID)); got.Status != "open" || got.Outcome != nil {
			t.Errorf("%s asked again: %+v", b.Kind, got)
		}
	}
}
