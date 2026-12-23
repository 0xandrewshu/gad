package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Comments are saved one by one, not with a plan document, so a push
// never touches them, and saving one doesn't move the plan's updated_at.

func comment(c db.Comment) plan.Comment {
	return plan.Comment{
		ID: c.ID, PlanID: plan.NullID(c.PlanID.String), BlockerID: plan.NullID(c.BlockerID.String),
		ParentID: plan.NullID(c.ParentID.String), Kind: plan.CommentKind(c.Kind), Verdict: strPtr(c.Verdict), Body: c.Body,
		Actor: c.Actor, Agent: strPtr(c.Agent), Session: strPtr(c.Session), Host: strPtr(c.Host), Repo: strPtr(c.Repo),
		Cwd: strPtr(c.Cwd), StartedAt: strPtr(c.StartedAt), CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

// Comments returns a plan's comments, oldest first.
func (t *Tx) Comments(ctx context.Context, planID string) ([]plan.Comment, error) {
	rows, err := t.q.ListCommentsByPlan(ctx, nullID(planID))
	if err != nil {
		return nil, err
	}
	out := make([]plan.Comment, len(rows))
	for i, r := range rows {
		out[i] = comment(r)
	}
	return out, nil
}

// BlockerComments returns the thread of the blocker with the given ID, oldest first: the comments on it, replies
// included. A blocker that waits on a task has none, and says so.
func (t *Tx) BlockerComments(ctx context.Context, blockerID string) ([]plan.Comment, error) {
	if _, err := t.commentedPlan(ctx, plan.Comment{BlockerID: plan.NullID(blockerID)}); err != nil {
		return nil, err
	}
	rows, err := t.q.ListCommentsByBlocker(ctx, nullID(blockerID))
	if err != nil {
		return nil, err
	}
	out := make([]plan.Comment, len(rows))
	for i, r := range rows {
		out[i] = comment(r)
	}
	return out, nil
}

// Comment returns the comment with the given ID, or an ErrNotFound that names it.
func (t *Tx) Comment(ctx context.Context, id string) (plan.Comment, error) {
	c, err := t.q.GetCommentByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return plan.Comment{}, notFound{"comment", id}
	}
	return comment(c), err
}

// AddComment saves a new comment and returns it as stored. c says what it's on, what it replies to, or
// both: a reply that doesn't say is on what its parent is on. An empty ID gets a new one, and the plan
// and the timestamps are filled in.
func (t *Tx) AddComment(ctx context.Context, c plan.Comment) (plan.Comment, error) {
	if strings.TrimSpace(c.Body) == "" {
		return plan.Comment{}, errors.New("body is empty")
	}
	if !c.Kind.Valid() && !c.Kind.Entry() { // the CLI refuses entries before this: they're gad's
		return plan.Comment{}, fmt.Errorf("unknown comment kind %q", c.Kind)
	}
	if isReview := c.Kind == plan.CommentReview; isReview != (c.Verdict != nil) ||
		isReview && *c.Verdict != plan.VerdictFine && *c.Verdict != plan.VerdictConcern {
		return plan.Comment{}, fmt.Errorf("a review has the verdict %s or %s, and no other comment has one", plan.VerdictFine, plan.VerdictConcern)
	}
	var parent plan.Comment
	if c.ParentID != "" {
		var err error
		if parent, err = t.Comment(ctx, string(c.ParentID)); err != nil {
			return plan.Comment{}, fmt.Errorf("parent_id: %w", err)
		}
		if c.BlockerID == "" {
			c.BlockerID = parent.BlockerID
		}
	}
	planID, err := t.commentedPlan(ctx, c)
	if err != nil {
		return plan.Comment{}, err
	}
	if c.PlanID != "" && string(c.PlanID) != planID {
		return plan.Comment{}, fmt.Errorf("what it's on is in plan %s, not in plan_id %s", planID, c.PlanID)
	}
	if c.ParentID != "" && string(parent.PlanID) != planID {
		return plan.Comment{}, fmt.Errorf("parent_id %s is a comment in another plan", c.ParentID)
	}
	if c.ParentID != "" && planID == "" && parent.BlockerID != c.BlockerID {
		return plan.Comment{}, fmt.Errorf("parent_id %s is on another blocker: a reply on a request's blocker is on the same one", c.ParentID)
	}
	c.PlanID = plan.NullID(planID)
	if c.ID == "" {
		c.ID = t.newID()
	} else if _, err := t.Comment(ctx, c.ID); err == nil {
		return plan.Comment{}, fmt.Errorf("comment %s already exists", c.ID)
	} else if !errors.Is(err, ErrNotFound) {
		return plan.Comment{}, err
	}
	if c.Actor == "" {
		c.Actor = "unknown"
	}
	c.CreatedAt, c.UpdatedAt = t.now, t.now
	machine, err := t.machine(ctx, t.by.Machine)
	if err != nil {
		return plan.Comment{}, err
	}
	err = t.q.InsertComment(ctx, db.InsertCommentParams{
		ID: c.ID, PlanID: nullID(string(c.PlanID)), BlockerID: nullID(string(c.BlockerID)),
		ParentID: nullID(string(c.ParentID)), Kind: string(c.Kind), Verdict: nullStr(c.Verdict), Body: c.Body,
		Actor: c.Actor, Agent: nullStr(c.Agent), Session: nullStr(c.Session), Host: nullStr(c.Host), Repo: nullStr(c.Repo),
		Cwd: nullStr(c.Cwd), MachineID: machine.id, StartedAt: nullStr(c.StartedAt), CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	})
	if err != nil {
		return plan.Comment{}, err
	}
	// A check of a request that started before this comment isn't saved, as after an edit.
	return c, t.q.TouchRequestOfComment(ctx, db.TouchRequestOfCommentParams{UpdatedAt: t.now, CommentID: c.ID})
}

// commentedPlan checks what c is on, and returns its plan.
func (t *Tx) commentedPlan(ctx context.Context, c plan.Comment) (string, error) {
	if c.BlockerID == "" {
		return "", errors.New("a comment is on a blocker: give blocker_id, or parent_id to reply to a comment")
	}
	b, err := t.q.GetBlockerByID(ctx, string(c.BlockerID))
	if errors.Is(err, sql.ErrNoRows) {
		if _, werr := t.q.GetBlockerWaitByID(ctx, string(c.BlockerID)); werr == nil { // a task's wait on a task
			return "", fmt.Errorf("blocker %s waits on a task, and has no comments", c.BlockerID)
		}
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", fmt.Errorf("blocker_id: %w", notFound{"blocker", string(c.BlockerID)})
	case err != nil:
		return "", err
	case b.Kind == string(plan.BlockerTask):
		return "", fmt.Errorf("blocker %s waits on a task, and has no comments", c.BlockerID)
	case !b.PlanID.Valid: // a request's: the comment has no plan either
		return "", nil
	}
	return b.PlanID.String, nil
}

// EditComment changes what a comment says, and returns it as stored.
func (t *Tx) EditComment(ctx context.Context, id, body string) (plan.Comment, error) {
	c, err := t.Comment(ctx, id)
	if err != nil {
		return c, err
	}
	return t.setComment(ctx, c, c.Kind, body)
}

func (t *Tx) setComment(ctx context.Context, c plan.Comment, kind plan.CommentKind, body string) (plan.Comment, error) {
	if c.Kind == kind && c.Body == body {
		return c, nil
	}
	if strings.TrimSpace(body) == "" {
		return c, errors.New("body is empty")
	}
	c.Kind, c.Body, c.UpdatedAt = kind, body, t.now
	if err := t.q.SetComment(ctx, db.SetCommentParams{Kind: string(c.Kind), Body: c.Body, UpdatedAt: c.UpdatedAt, ID: c.ID}); err != nil {
		return c, err
	}
	// A check of a request that read this comment before the edit isn't saved.
	return c, t.q.TouchRequestOfComment(ctx, db.TouchRequestOfCommentParams{UpdatedAt: t.now, CommentID: c.ID})
}

// RecordAnswer keeps the thread of a question in step with what the user wrote on it. before and after are
// the question around the change, and by says who saved it, and where. While nobody has replied to
// what was there before, its comment changes along, or goes when the answer was taken back. After that
// it stays, and what the user writes next is a new one.
func (t *Tx) RecordAnswer(ctx context.Context, before, after plan.Blocker, by plan.Comment) error {
	comments, err := t.Comments(ctx, after.PlanID)
	if err != nil {
		return err
	}
	old, had := plan.AnswerComment(comments, before)
	replied := had && slices.ContainsFunc(comments, func(c plan.Comment) bool { return string(c.ParentID) == old.ID })
	if !after.UserWrote() {
		if had && !replied {
			return t.q.DeleteComment(ctx, old.ID)
		}
		return nil
	}
	kind := plan.CommentAnswer
	if after.SentBack() {
		kind = plan.CommentSendBack
	}
	if had && !replied {
		_, err = t.setComment(ctx, old, kind, *after.Outcome)
		return err
	}
	if _, has := plan.AnswerComment(comments, after); has && kind == plan.CommentAnswer {
		return nil // the same answer again: the reply is about this one too
	}
	by.BlockerID, by.Kind, by.Body = plan.NullID(after.ID), kind, *after.Outcome
	_, err = t.AddComment(ctx, by)
	return err
}

// DeleteComments deletes comments with all their replies, and returns every one it deleted, as they
// were: plan by plan (a request's come with no plan), oldest first, so that each comes before its replies.
func (t *Tx) DeleteComments(ctx context.Context, ids []string) ([]plan.Comment, error) {
	gone := map[string]bool{}
	var plans []string
	byPlan := map[string][]plan.Comment{}
	for _, id := range ids {
		c, err := t.Comment(ctx, id)
		if err != nil {
			return nil, err
		}
		if gone[id] { // a reply to one given before it
			continue
		}
		// The thread from it down, read by reply rather than by plan: a request's comments have none.
		for next := []plan.Comment{c}; len(next) > 0; {
			c, next = next[0], next[1:]
			if gone[c.ID] {
				continue
			}
			gone[c.ID] = true
			p := string(c.PlanID)
			if _, ok := byPlan[p]; !ok {
				plans = append(plans, p)
			}
			byPlan[p] = append(byPlan[p], c)
			rows, err := t.q.ListCommentReplies(ctx, nullID(c.ID))
			if err != nil {
				return nil, err
			}
			for _, r := range rows {
				next = append(next, comment(r))
			}
		}
	}
	var out []plan.Comment
	for _, p := range plans {
		cs := byPlan[p]
		slices.SortFunc(cs, func(a, b plan.Comment) int {
			return cmp.Or(strings.Compare(a.CreatedAt, b.CreatedAt), strings.Compare(a.ID, b.ID))
		})
		for len(cs) > 0 {
			// The oldest one that replies to none of the others that are left: ones saved at the same moment can
			// come before what they reply to.
			i := slices.IndexFunc(cs, func(c plan.Comment) bool {
				return !slices.ContainsFunc(cs, func(p plan.Comment) bool { return p.ID == string(c.ParentID) })
			})
			out, cs = append(out, cs[i]), slices.Delete(cs, i, i+1)
		}
	}
	for _, id := range ids {
		// A check of a request that read this comment before it went isn't saved. The lookup needs the row.
		if err := t.q.TouchRequestOfComment(ctx, db.TouchRequestOfCommentParams{UpdatedAt: t.now, CommentID: id}); err != nil {
			return nil, err
		}
		if err := t.q.DeleteComment(ctx, id); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AddReview posts a review of the user's reply to a question or action, under the comment that has the reply, which it
// adds when the reply was given some other way than on the page. The change being made says who wrote it.
func (t *Tx) AddReview(ctx context.Context, planID, blockerID, outcome, verdict, body string) error {
	comments, err := t.Comments(ctx, planID)
	if err != nil {
		return err
	}
	by := plan.Comment{BlockerID: plan.NullID(blockerID), Actor: t.by.Actor, Agent: nonEmpty(t.by.Agent), Session: nonEmpty(t.by.Session), Host: nonEmpty(t.by.Host), Cwd: nonEmpty(t.by.Cwd)}
	said := ""
	for _, c := range comments {
		if string(c.BlockerID) == blockerID && c.Kind == plan.CommentAnswer && c.Body == outcome {
			said = c.ID
		}
	}
	if said == "" {
		answer := by
		answer.Kind, answer.Body = plan.CommentAnswer, outcome
		if answer, err = t.AddComment(ctx, answer); err != nil {
			return err
		}
		said = answer.ID
	}
	by.ParentID, by.Kind, by.Verdict, by.Body = plan.NullID(said), plan.CommentReview, &verdict, body
	_, err = t.AddComment(ctx, by)
	return err
}
