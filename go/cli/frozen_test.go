package cli

import (
	"strings"
	"testing"
)

// What was asked stays as filed. Once the user has written on it, an agent drops, replaces or frees what it holds up
// only with their word, and never deletes it. A replacement takes over what the old one held up.
func TestBlockerFrozen(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("a", "blockers", "create", `{"kind":"user_action","holds":["p:1.3"],"title":"Release it","body":"Run the release."}`)

	u.refuses("a", "stay as filed", "blockers", "update", "p:B1", `{"body":"Tag it."}`)
	u.refuses("human", "stay as filed", "blockers", "update", "p:B1", `{"title":"Tag it"}`)
	u.refuses("a", "can't be deleted", "blockers", "delete", "p:B1")

	u.run("human", "blockers", "update", "p:B1", `{"outcome":"Which release?"}`)
	u.refuses("a", "can't be dropped", "blockers", "update", "p:B1", `{"outcome":"Dropped: not needed"}`)
	u.refuses("a", "can't stop holding up", "blockers", "update", "p:B1", `{"holds":[]}`)
	const next = `{"kind":"user_action","replaces":"p:B1","why":"It's a tag now.","title":"Tag it","body":"1. Tag it."`
	u.refuses("a", "send user_asked", "blockers", "create", next+`}`)
	u.refuses("a", "quote the user's own words", "blockers", "create", next+`,"user_asked":"yes, replace it"}`)
	u.refuses("a", "quote the user's own words", "blockers", "create", next+`,"user_asked":"which"}`)
	u.run("a", "blockers", "create", next+`,"user_asked":"Which release?"}`)

	old, made := blockerOf(t, u.run("a", "blockers", "get", "p:B1")), blockerOf(t, u.run("a", "blockers", "get", "p:B2"))
	if old.Status != "dropped" || *old.Outcome != "Dropped: replaced by B2: It's a tag now." || *old.Body != "Run the release." || len(old.Holds) != 0 {
		t.Errorf("old: %+v", old)
	}
	if !made.Open || len(made.Holds) != 1 {
		t.Errorf("new: %+v", made)
	}
	if got := u.run("a", "comments", "list", "p"); !strings.Contains(got, "Replaces B1 (Release it): It's a tag now.") {
		t.Errorf("comments: %s", got)
	}
	u.refuses("a", "is closed", "blockers", "create", next+`}`)

	// One the user hasn't written on is the agent's to drop.
	u.run("a", "blockers", "update", "p:B2", `{"outcome":"Dropped: the task is gone"}`)
}

// The protection can't be got around: not with a "Request changes:" an agent wrote, not by clearing a reply first, not
// with a replacement that's already closed. A replacement may hold the same task, and a move still works.
func TestBlockerFrozenHolds(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	create := func(title string) {
		u.run("a", "blockers", "create", `{"kind":"user_action","holds":["p:1.3"],"title":"`+title+`","body":"Do it."}`)
	}
	const dropped = `{"outcome":"Dropped: no"}`

	create("One")
	u.run("a", "blockers", "update", "p:B1", `{"outcome":"Request changes: mine"}`)
	u.refuses("a", "can't be dropped", "blockers", "update", "p:B1", dropped)

	create("Two")
	u.run("human", "blockers", "update", "p:B2", `{"outcome":"Which one?"}`)
	u.run("a", "blockers", "update", "p:B2", `{"resolved_at":null,"outcome":null,"updated_at":"`+blockerOf(t, u.run("a", "blockers", "get", "p:B2")).UpdatedAt+`"}`)
	u.refuses("a", "can't be dropped", "blockers", "update", "p:B2", dropped)

	create("Three") // their own send-back does let it go
	u.run("human", "blockers", "update", "p:B3", `{"outcome":"Request changes: split it"}`)
	u.run("a", "blockers", "update", "p:B3", dropped)

	create("Four")
	const next = `{"kind":"user_action","replaces":"p:B4","why":"Changed.","title":"Five","body":"Do it.","holds":["p:1.3"]`
	u.refuses("a", "has to be open", "blockers", "create", next+`,"outcome":"Dropped: x"}`)
	u.run("a", "blockers", "create", next+`}`)
	if got := blockerOf(t, u.run("a", "blockers", "get", "p:B5")); len(got.Holds) != 1 {
		t.Errorf("holds: %v", got.Holds)
	}

	u.run("human", "blockers", "update", "p:B5", `{"outcome":"When?"}`)
	u.run("setup", "plans", "create", `{"title":"Q","slug":"q"}`)
	u.run("setup", "phases", "create", `{"plan_id":"q","title":"One","slug":"1"}`)
	u.run("a", "tasks", "move", "p:1.3", `{"phase_id":"q:1"}`)
}

// A plan with a question or an action open for the user is the user's to delete: an agent archives it instead.
func TestPlanDeleteGuard(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("a", "blockers", "create", `{"kind":"user_action","holds":["p:1.3"],"title":"Release it","body":"Run the release."}`)
	u.refuses("a", "is open for the user", "plans", "delete", "p")
	u.refuses("a", "Archive it instead", "plans", "delete", "p", "--dry-run") // a dry run says what would happen
	u.run("human", "plans", "delete", "p")                                    // the user may
}
