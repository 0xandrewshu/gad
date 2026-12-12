package store

import (
	"context"
	"strings"
	"testing"

	"gad/internal/plan"
)

// questionFixture is plan-b with three questions: B1 holds 1.2, B2 holds nothing, and B3 holds 1.1 and has a comment of
// the user's. note, when it isn't "", is B1's outcome, written by actor by (a comment of that kind with those words).
func questionFixture(t *testing.T, note, by string) *Store {
	t.Helper()
	ctx := context.Background()
	s, d, _ := blockedFixture(t)
	d = clone(d)
	q := func(slug, title string) plan.Blocker {
		return plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Slug: slug, Title: title, Kind: plan.BlockerQuestion}
	}
	b1, b2, b3 := q("B1", "Keep the cache?"), q("B2", "Which store?"), q("B3", "Ship it?")
	d.Blockers = append(d.Blockers, b1, b2, b3)
	hold := func(task, b string) plan.Wait {
		id := taskBySlug(d, task)
		return plan.Wait{ID: plan.WaitID(id, b), PlanID: d.Plan.ID, TaskID: plan.NullID(id), BlockingBlockerID: plan.NullID(b)}
	}
	d.Waits = append(d.Waits, hold("1.2", b1.ID), hold("1.1", b3.ID))
	task(d, "1.1").Status = plan.StatusBlocked
	task(d, "1.2").Status = plan.StatusBlocked
	save(t, s, d)
	err := s.Update(ctx, func(tx *Tx) error {
		tx.As(Change{Actor: "user", Session: "human"})
		if _, err := tx.AddComment(ctx, plan.Comment{BlockerID: plan.NullID(b3.ID), Kind: plan.CommentPlain, Body: "Not yet.", Actor: "user"}); err != nil {
			return err
		}
		if note == "" {
			return nil
		}
		doc, err := tx.LoadByID(ctx, d.Plan.ID)
		if err != nil {
			return err
		}
		blockerBySlug(doc, "B1").Outcome = &note
		if _, err := tx.SaveByID(ctx, doc); err != nil {
			return err
		}
		_, err = tx.AddComment(ctx, plan.Comment{BlockerID: plan.NullID(b1.ID), Kind: plan.CommentSendBack, Body: note, Actor: by})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func taskBySlug(d plan.Document, slug string) string { return task(d, slug).ID }

// makeAsAgent makes changes as an agent's change set, about plan-b as it is now.
func makeAsAgent(t *testing.T, s *Store, changes ...Proposed) (Made, error) {
	t.Helper()
	ctx := context.Background()
	var made Made
	err := s.Update(ctx, func(tx *Tx) error {
		tx.As(agentBy("run-1"))
		v, err := tx.PlanVersion(ctx, planBID)
		if err != nil {
			return err
		}
		made, err = tx.MakeChanges(ctx, ChangeSet{Changes: changes, Versions: map[string]string{planBID: v}, By: agentBy("run-1")})
		return err
	})
	return made, err
}

func outcomeOf(t *testing.T, s *Store, slug string) (string, bool) {
	t.Helper()
	b := blockerBySlug(load(t, s, "plan-b"), slug)
	if b.Outcome == nil {
		return "", b.ResolvedAt != nil
	}
	return *b.Outcome, b.ResolvedAt != nil
}

func drop(slug, why string) Proposed {
	return Proposed{Op: "drop_question", Question: "plan-b:" + slug, Why: why}
}

// TestNoteDropsWhatItNames: the user's Other: note on B1 lets an agent drop B1 and B2, which it names, in either order,
// but not B3, which it doesn't name and the user has written on. A refusal changes nothing.
func TestNoteDropsWhatItNames(t *testing.T) {
	const note = "Other: drop this and B2, both moot since 1.3"
	s := questionFixture(t, note, "user")
	if _, err := makeAsAgent(t, s, drop("B1", "your note"), drop("B3", "moot")); err == nil || !strings.Contains(err.Error(), "B3: the user has replied") {
		t.Fatalf("B3 dropped: %v", err)
	}
	if got, closed := outcomeOf(t, s, "B1"); got != note || closed {
		t.Fatalf("B1 after the refusal: %q, closed %v", got, closed)
	}
	made, err := makeAsAgent(t, s, drop("B1", "your note"), drop("B2", "your note"))
	if err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"B1", "B2"} {
		if got, closed := outcomeOf(t, s, slug); got != "Dropped: your note" || !closed {
			t.Errorf("%s: %q, closed %v", slug, got, closed)
		}
	}
	if len(made.Steps) != 2 || made.Steps[0] != "plan-b:B1 Keep the cache?: dropped. Why: your note" {
		t.Errorf("steps: %q", made.Steps)
	}
	if got := statusOf(t, s, "plan-b", "1.2"); got != plan.StatusTodo {
		t.Errorf("1.2, which only B1 held, is %s", got)
	}
}

// TestNoteCoversWhatYouWroteOn: B3 has the user's comment, so only a note that names it lets an agent drop it: as B3 or
// plan-b:B3, with the note's own question dropped first, but not as another plan's B3.
func TestNoteCoversWhatYouWroteOn(t *testing.T) {
	for _, note := range []string{"Other: drop this and B3", "Other: drop this and plan-b:B3"} {
		s := questionFixture(t, note, "user")
		if _, err := makeAsAgent(t, s, drop("B1", "your note"), drop("B3", "your note")); err != nil {
			t.Errorf("%q: %v", note, err)
		}
	}
	s := questionFixture(t, "Other: drop this and plan-a:B3", "user")
	if _, err := makeAsAgent(t, s, drop("B3", "moot")); err == nil || !strings.Contains(err.Error(), "B3: the user has replied") {
		t.Errorf("B3 dropped on a note that names plan-a:B3: %v", err)
	}
}

// TestAgentsOwnNoteLetsGoOfNothing: an Other: outcome an agent wrote, with a comment of its own, isn't the user's
// consent, for B1 or for B2 that it names; and B2, which nobody has written on, may go anyway.
func TestAgentsOwnNoteLetsGoOfNothing(t *testing.T) {
	s := questionFixture(t, "Other: drop this and B3", "agent")
	for _, slug := range []string{"B1", "B3"} {
		if _, err := makeAsAgent(t, s, drop(slug, "moot")); err == nil {
			t.Errorf("%s dropped on the agent's own note", slug)
		}
	}
	if _, err := makeAsAgent(t, s, drop("B2", "moot")); err != nil {
		t.Errorf("B2, which nobody wrote on: %v", err)
	}
}

// TestFreeAndReplace: a note lets an agent stop B1 holding 1.2, or replace B1 with a new question that holds what B1 held.
func TestFreeAndReplace(t *testing.T) {
	t.Run("free", func(t *testing.T) {
		s := questionFixture(t, "Other: 1.2 doesn't need this", "user")
		made, err := makeAsAgent(t, s, Proposed{Op: "free_task", Question: "plan-b:B1", Task: "plan-b:1.2"})
		if err != nil {
			t.Fatal(err)
		}
		if got := statusOf(t, s, "plan-b", "1.2"); got != plan.StatusTodo || made.Steps[0] != "plan-b:B1 Keep the cache? no longer holds up plan-b:1.2" {
			t.Errorf("1.2 is %s; steps %q", got, made.Steps)
		}
		if _, closed := outcomeOf(t, s, "B1"); closed {
			t.Error("B1 closed")
		}
	})
	t.Run("replace", func(t *testing.T) {
		s := questionFixture(t, "Other: ask about the TTL instead", "user")
		made, err := makeAsAgent(t, s, Proposed{Op: "replace_question", Question: "plan-b:B1", Title: "Which TTL?", Body: "- A: 1h\n- B: 1d", Why: "your note"})
		if err != nil {
			t.Fatal(err)
		}
		d := load(t, s, "plan-b")
		if got, closed := outcomeOf(t, s, "B1"); !closed || !strings.HasPrefix(got, "Dropped: replaced by B4") {
			t.Errorf("B1: %q", got)
		}
		b4 := blockerBySlug(d, "B4")
		if b4 == nil || b4.Title != "Which TTL?" || !strings.Contains(made.Steps[0], "replaced by B4 Which TTL?") {
			t.Fatalf("B4: %+v; steps %q", b4, made.Steps)
		}
		if got := statusOf(t, s, "plan-b", "1.2"); got != plan.StatusBlocked {
			t.Errorf("1.2 is %s, want blocked: B4 holds it now", got)
		}
	})
}

// TestSkipHeldTask: skipping a task is letting go of the questions that hold it up, so an agent can't skip 1.1 while B3,
// which the user commented on, holds it; once a note drops B3 in the same set, it can.
func TestSkipHeldTask(t *testing.T) {
	skip := Proposed{Op: "task_status", Task: "plan-b:1.1", Status: "skipped"}
	s := questionFixture(t, "", "")
	if _, err := makeAsAgent(t, s, skip); err == nil || !strings.Contains(err.Error(), "status skipped while B3 holds it up") {
		t.Fatalf("skipped: %v", err)
	}
	ctx := context.Background()
	err := s.Update(ctx, func(tx *Tx) error {
		tx.As(agentBy("terminal"))
		d, err := tx.LoadByID(ctx, planBID)
		if err != nil {
			return err
		}
		task(d, "1.1").Status = plan.StatusSkipped
		_, err = tx.SaveByID(ctx, d)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "status skipped while B3 holds it up") {
		t.Fatalf("skipped from a shell: %v", err)
	}
	s = questionFixture(t, "Other: drop B3 and skip 1.1", "user")
	if _, err := makeAsAgent(t, s, skip, drop("B3", "your note on B1")); err != nil {
		t.Fatalf("with the note: %v", err)
	}
	if got := statusOf(t, s, "plan-b", "1.1"); got != plan.StatusSkipped {
		t.Errorf("1.1 is %s", got)
	}
}

// TestApplyIsConsent: drafts the user applies may drop a question they wrote on: Apply is their yes. The same change
// carried out without their Apply (a request that starts automatically, as actor gad) is refused.
func TestApplyIsConsent(t *testing.T) {
	ctx := context.Background()
	for _, checkOnly := range []bool{true, false} {
		s := questionFixture(t, "", "")
		proposal := []byte(`{"changes": [{"op": "drop_question", "question": "plan-b:B3", "why": "moot"}]}`)
		var r Request
		err := s.Update(ctx, func(tx *Tx) (err error) {
			if r, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestUpdate, Body: new("Drop B3"), Plans: []string{planBID}, CheckOnly: checkOnly}); err != nil {
				return err
			}
			if r, err = tx.StartCheck(ctx, r.Slug); err != nil {
				return err
			}
			v, err := tx.PlanVersion(ctx, planBID)
			if err != nil {
				return err
			}
			r, err = tx.SaveCheck(ctx, r.Slug, r.UpdatedAt, Check{Proposal: proposal, Versions: map[string]string{planBID: v}})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		err = s.Update(ctx, func(tx *Tx) error {
			tx.As(Change{Actor: "gad"})
			_, err := tx.CarryOut(ctx, r.Slug)
			return err
		})
		_, closed := outcomeOf(t, s, "B3")
		if checkOnly && (err != nil || !closed) {
			t.Errorf("applied drafts: %v, closed %v", err, closed)
		}
		if !checkOnly && (err == nil || closed) {
			t.Errorf("carried out alone: %v, closed %v", err, closed)
		}
	}
}
