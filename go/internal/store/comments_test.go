package store

import (
	"context"
	"testing"

	"gad/internal/plan"
)

// TestCommentCascades: comments go with what they're on and what they reply to, history keeps them, and
// saving one leaves the plan's version alone.
func TestCommentCascades(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	fakeClock(s)
	d := basic(t)
	d.Blockers = append(d.Blockers,
		plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.BlockerAction, Title: "say no"},
		plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.BlockerAction, Title: "say maybe"},
		plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.BlockerAction, Title: "say yes"})
	d = save(t, s, d).Doc
	n := len(d.Blockers)
	on, other, blocker := plan.NullID(d.Blockers[n-3].ID), plan.NullID(d.Blockers[n-2].ID), plan.NullID(d.Blockers[n-1].ID)
	version := func() (v string) {
		t.Helper()
		if err := s.View(ctx, func(tx *Tx) (err error) { v, err = tx.PlanVersion(ctx, d.Plan.ID); return err }); err != nil {
			t.Fatal(err)
		}
		return v
	}
	was := version()
	add := func(c plan.Comment) plan.NullID {
		t.Helper()
		if c.Kind == "" {
			c.Kind = plan.CommentPlain
		}
		c.Body = "x"
		if err := s.Update(ctx, func(tx *Tx) (err error) { c, err = tx.AddComment(ctx, c); return err }); err != nil {
			t.Fatal(err)
		}
		return plan.NullID(c.ID)
	}
	fine := plan.VerdictFine
	answer := add(plan.Comment{BlockerID: on, Kind: plan.CommentAnswer})
	review := add(plan.Comment{ParentID: answer, Kind: plan.CommentReview, Verdict: &fine})
	add(plan.Comment{ParentID: review, BlockerID: other, Kind: plan.CommentRaised}) // on another blocker of the plan
	add(plan.Comment{BlockerID: other})
	add(plan.Comment{BlockerID: blocker})
	if got := version(); got != was {
		t.Errorf("a comment moved the plan's updated_at from %s to %s", was, got)
	}

	s.SetChange(Change{Session: "human"}) // deleting what was asked is the user's
	d.Blockers = d.Blockers[:len(d.Blockers)-1]
	d = save(t, s, d).Doc
	if n := count(t, s, "comments"); n != 4 {
		t.Errorf("after deleting the blocker: %d comments, want 4", n)
	}
	var gone []plan.Comment
	if err := s.Update(ctx, func(tx *Tx) (err error) {
		gone, err = tx.DeleteComments(ctx, []string{string(review)})
		return err
	}); err != nil || len(gone) != 2 {
		t.Errorf("deleting the review: %d gone, %v; want it and its reply", len(gone), err)
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Delete(ctx, d.Plan.ID); return err }); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "comments"); n != 0 {
		t.Errorf("after deleting the plan: %d comments", n)
	}
	ops := map[string]int{}
	if err := s.View(ctx, func(tx *Tx) error {
		_, items, err := tx.Changes(ctx, d.Plan.ID)
		for _, i := range items {
			if i.Entity == "comments" {
				ops[i.Op]++
			}
		}
		return err
	}); err != nil || ops["create"] != 5 || ops["delete"] != 5 {
		t.Errorf("history: %v, %v; want 5 creates and 5 deletes", ops, err)
	}
}

// TestDeleteCommentOrder: comments saved at the same moment can be listed before what they reply to. All of
// them are returned, each after that.
func TestDeleteCommentOrder(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	d := save(t, s, withAction(t)).Doc
	ids := []string{plan.NewID(), plan.NewID(), plan.NewID()} // ascending
	var gone []plan.Comment
	if err := s.Update(ctx, func(tx *Tx) (err error) {
		for i, id := range []string{ids[2], ids[1], ids[0]} {
			c := plan.Comment{ID: id, Kind: plan.CommentPlain, Body: "x", BlockerID: plan.NullID(d.Blockers[0].ID)}
			if i > 0 {
				c.ParentID = plan.NullID(ids[3-i])
			}
			if _, err := tx.AddComment(ctx, c); err != nil {
				return err
			}
		}
		gone, err = tx.DeleteComments(ctx, []string{ids[2]})
		return err
	}); err != nil || len(gone) != 3 || gone[0].ID != ids[2] || gone[1].ID != ids[1] || gone[2].ID != ids[0] {
		t.Errorf("gone %+v, %v", gone, err)
	}
}

// TestCommentBaseline: comments from before history was recorded are in the baseline.
func TestCommentBaseline(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	fakeClock(s)
	d := save(t, s, withAction(t)).Doc
	if err := s.Update(ctx, func(tx *Tx) error {
		_, err := tx.AddComment(ctx, plan.Comment{BlockerID: plan.NullID(d.Blockers[0].ID), Kind: plan.CommentPlain, Body: "x"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"DELETE FROM change_items", "DELETE FROM changes"} {
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Update(ctx, func(*Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB().QueryRow("SELECT count(*) FROM change_items WHERE entity = 'comments' AND op = 'create'").Scan(&n); err != nil || n != 1 {
		t.Errorf("baseline: %d comments, %v; want 1", n, err)
	}
}

// withAction is basic with an action for the user, to comment on.
func withAction(t *testing.T) plan.Document {
	d := basic(t)
	d.Blockers = append(d.Blockers, plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.BlockerAction, Title: "say yes"})
	return d
}

// TestRequestBlockerCommentsDelete: adding a comment on a request's blocker, and deleting it, each move
// the request's updated_at, so a check that read the thread before isn't saved; and deleting a thread on a request's
// blocker, which has no plan, returns all of it, each comment before its replies, for gad comments create to restore.
func TestRequestBlockerCommentsDelete(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	var r Request
	var b RequestBlocker
	err := s.Update(ctx, func(tx *Tx) (err error) {
		if r, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestGeneral, Body: new("Explain 1.2.")}); err != nil {
			return err
		}
		b, err = tx.AddRequestBlocker(ctx, r.Slug, NewRequestBlocker{Kind: plan.BlockerQuestion, Title: "Which?"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	updated := func() string {
		var got Request
		if err := s.View(ctx, func(tx *Tx) (err error) { got, err = tx.Request(ctx, r.Slug); return err }); err != nil {
			t.Fatal(err)
		}
		return got.UpdatedAt
	}
	var root, reply plan.Comment
	before := updated()
	tick()
	if err := s.Update(ctx, func(tx *Tx) (err error) {
		if root, err = tx.AddComment(ctx, plan.Comment{Kind: plan.CommentPlain, Body: "Why?", BlockerID: plan.NullID(b.ID)}); err != nil {
			return err
		}
		reply, err = tx.AddComment(ctx, plan.Comment{Kind: plan.CommentPlain, Body: "Because.", ParentID: plan.NullID(root.ID)})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if now := updated(); now == before {
		t.Errorf("adding a comment left updated_at at %s", now)
	}
	before = updated()
	tick()
	var gone []plan.Comment
	if err := s.Update(ctx, func(tx *Tx) (err error) { gone, err = tx.DeleteComments(ctx, []string{root.ID}); return err }); err != nil {
		t.Fatal(err)
	}
	if len(gone) != 2 || gone[0].ID != root.ID || gone[1].ID != reply.ID {
		t.Errorf("gone %+v, want the comment then its reply", gone)
	}
	if now := updated(); now == before {
		t.Errorf("deleting a comment left updated_at at %s", now)
	}
}
