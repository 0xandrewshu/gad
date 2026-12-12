package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"gad/internal/plan"
)

// changeSetFixture is plan-b with a question, B1: something to comment on.
func changeSetFixture(t *testing.T) (*Store, plan.Document) {
	t.Helper()
	s, d, _ := blockedFixture(t)
	d = clone(d)
	d.Blockers = append(d.Blockers, plan.Blocker{
		ID: plan.NewID(), PlanID: d.Plan.ID, Slug: "B1", Title: "Which?", Kind: plan.BlockerQuestion,
	})
	return s, save(t, s, d).Doc
}

func agentBy(session string) Change {
	return Change{Actor: "agent", Agent: "claude-code", Session: session}
}

// TestMakeChangesIsItsOwnChange: a change set made in a transaction that
// also writes comments before and after it is recorded as a change of its own, and undoing that change takes back the set
// and leaves the comments.
func TestMakeChangesIsItsOwnChange(t *testing.T) {
	ctx := context.Background()
	s, d := changeSetFixture(t)
	b1 := plan.NullID(blockerBySlug(d, "B1").ID)
	var made Made
	var note, reply plan.Comment
	err := s.Update(ctx, func(tx *Tx) (err error) {
		if note, err = tx.AddComment(ctx, plan.Comment{BlockerID: b1, Kind: plan.CommentPlain, Body: "Finish 1.1 instead."}); err != nil {
			return err
		}
		v, err := tx.PlanVersion(ctx, d.Plan.ID)
		if err != nil {
			return err
		}
		made, err = tx.MakeChanges(ctx, ChangeSet{
			Changes:  []Proposed{{Op: "task_status", Task: "plan-b:1.1", Status: "completed", Why: "your note"}},
			Versions: map[string]string{d.Plan.ID: v},
			By:       agentBy("run-1"),
		})
		if err != nil {
			return err
		}
		reply, err = tx.AddComment(ctx, plan.Comment{ParentID: plan.NullID(note.ID), Kind: plan.CommentPlain, Body: "Done."})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if made.ChangeID == "" || len(made.Steps) != 1 || !strings.Contains(made.Steps[0], "status in_progress → completed. Why: your note") {
		t.Fatalf("made %+v", made)
	}
	if got := statusOf(t, s, "plan-b", "1.1"); got != plan.StatusCompleted {
		t.Fatalf("1.1 is %s, want completed", got)
	}
	err = s.View(ctx, func(tx *Tx) error {
		c, err := tx.q.GetChange(ctx, made.ChangeID)
		if err != nil {
			return err
		}
		if c.Actor != "agent" || c.Session.String != "run-1" || c.Command != CommandAgentChanges {
			t.Errorf("change is by %s, session %q, command %q; want agent, run-1, %q", c.Actor, c.Session.String, c.Command, CommandAgentChanges)
		}
		items, err := tx.q.ListChangeItemsByChange(ctx, made.ChangeID)
		if err != nil {
			return err
		}
		for _, i := range items {
			if i.Entity == "comments" {
				t.Errorf("the change set's change has a comment: %s", i.Row)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Undo(ctx, []string{made.ChangeID}, UndoStop); return err }); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if got := statusOf(t, s, "plan-b", "1.1"); got != plan.StatusInProgress {
		t.Errorf("after the undo 1.1 is %s, want in_progress", got)
	}
	err = s.View(ctx, func(tx *Tx) error {
		for _, id := range []string{note.ID, reply.ID} {
			if _, err := tx.Comment(ctx, id); err != nil {
				t.Errorf("comment %s after the undo: %v", id, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestMakeChangesRefuses: a change set is the agent's, about the plans it read, as they were, with no op that needs a
// request. Each refusal leaves nothing changed.
func TestMakeChangesRefuses(t *testing.T) {
	ctx := context.Background()
	finish := Proposed{Op: "task_status", Task: "plan-b:1.1", Status: "completed"}
	for _, tc := range []struct {
		name  string
		set   func(version string) ChangeSet
		want  string
		isErr error
	}{
		{"as gad", func(v string) ChangeSet {
			return ChangeSet{Changes: []Proposed{finish}, Versions: map[string]string{planBID: v}, By: Change{Actor: "gad"}}
		}, `not as "gad"`, nil},
		{"a request's op", func(v string) ChangeSet {
			return ChangeSet{Changes: []Proposed{{Op: "new_plan", Title: "X"}}, Versions: map[string]string{planBID: v}, By: agentBy("r")}
		}, "only a request does that", nil},
		{"plan moved", func(v string) ChangeSet {
			return ChangeSet{Changes: []Proposed{finish}, Versions: map[string]string{planBID: "2000-01-01T00:00:00Z"}, By: agentBy("r")}
		}, "", ErrPlansChanged},
		{"plan not read", func(string) ChangeSet {
			return ChangeSet{Changes: []Proposed{finish}, By: agentBy("r")}
		}, "this change set isn't about plan plan-b", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := changeSetFixture(t)
			err := s.Update(ctx, func(tx *Tx) error {
				v, err := tx.PlanVersion(ctx, planBID)
				if err != nil {
					return err
				}
				_, err = tx.MakeChanges(ctx, tc.set(v))
				return err
			})
			switch {
			case tc.isErr != nil && !errors.Is(err, tc.isErr):
				t.Errorf("err %v, want %v", err, tc.isErr)
			case tc.isErr == nil && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("err %v, want one with %q", err, tc.want)
			}
			if got := statusOf(t, s, "plan-b", "1.1"); got != plan.StatusInProgress {
				t.Errorf("1.1 is %s, want in_progress", got)
			}
		})
	}
}

// TestTryTakesBackAFailedSet: a change set that fails partway, inside Try, leaves nothing: not its first change, not
// its history. What the transaction wrote before it stays, and is recorded.
func TestTryTakesBackAFailedSet(t *testing.T) {
	ctx := context.Background()
	s, d := changeSetFixture(t)
	b1 := plan.NullID(blockerBySlug(d, "B1").ID)
	var tried error
	err := s.Update(ctx, func(tx *Tx) error {
		if _, err := tx.AddComment(ctx, plan.Comment{BlockerID: b1, Kind: plan.CommentPlain, Body: "Before."}); err != nil {
			return err
		}
		v, err := tx.PlanVersion(ctx, d.Plan.ID)
		if err != nil {
			return err
		}
		tried = tx.Try(ctx, func() error {
			_, err := tx.MakeChanges(ctx, ChangeSet{
				Changes: []Proposed{
					{Op: "task_status", Task: "plan-b:1.1", Status: "completed", Why: "first"},
					{Op: "task_status", Task: "plan-b:9.9", Status: "completed", Why: "no such task"},
				},
				Versions: map[string]string{d.Plan.ID: v},
				By:       agentBy("run-1"),
			})
			return err
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if tried == nil {
		t.Fatal("the set with a task that isn't there was made")
	}
	if got := statusOf(t, s, "plan-b", "1.1"); got == plan.StatusCompleted {
		t.Error("the set's first change stayed")
	}
	err = s.View(ctx, func(tx *Tx) error {
		cs, err := tx.Comments(ctx, d.Plan.ID)
		if err != nil {
			return err
		}
		if len(cs) != 1 || cs[0].Body != "Before." {
			t.Errorf("comments: %+v", cs)
		}
		changes, err := tx.q.ListChangesBySession(ctx, sql.NullString{String: "run-1", Valid: true})
		if err != nil {
			return err
		}
		for _, c := range changes {
			if c.Command == CommandAgentChanges {
				t.Errorf("the failed set was recorded: %+v", c)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestUndoneOfFollowsTheChain: a change is undone, in effect again, and undone again as each undo is undone in turn.
func TestUndoneOfFollowsTheChain(t *testing.T) {
	ctx := context.Background()
	s, d := changeSetFixture(t)
	made, err := makeAsAgentOn(t, s, d.Plan.ID, Proposed{Op: "task_status", Task: "plan-b:1.1", Status: "completed", Why: "x"})
	if err != nil {
		t.Fatal(err)
	}
	last := made.ChangeID
	for i, want := range []bool{true, false, true} {
		err := s.Update(ctx, func(tx *Tx) error {
			tx.As(Change{Actor: "user", Session: "human"})
			r, err := tx.Undo(ctx, []string{last}, UndoStop)
			last = r.ChangeID
			return err
		})
		if err != nil {
			t.Fatalf("undo %d: %v", i+1, err)
		}
		err = s.View(ctx, func(tx *Tx) error {
			got, err := tx.UndoneOf(ctx, []string{made.ChangeID})
			if _, undone := got[made.ChangeID]; undone != want {
				t.Errorf("after undo %d: undone %v, want %v", i+1, undone, want)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// makeAsAgentOn makes changes as an agent's change set on plan planID as it is now.
func makeAsAgentOn(t *testing.T, s *Store, planID string, changes ...Proposed) (Made, error) {
	t.Helper()
	ctx := context.Background()
	var made Made
	err := s.Update(ctx, func(tx *Tx) error {
		v, err := tx.PlanVersion(ctx, planID)
		if err != nil {
			return err
		}
		made, err = tx.MakeChanges(ctx, ChangeSet{Changes: changes, Versions: map[string]string{planID: v}, By: agentBy("run-1")})
		return err
	})
	return made, err
}
