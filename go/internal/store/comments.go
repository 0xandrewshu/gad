package store

import (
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
		ID: c.ID, PlanID: c.PlanID.String, TaskID: plan.NullID(c.TaskID.String), BlockerID: plan.NullID(c.BlockerID.String),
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
	if !c.Kind.Valid() {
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
		if c.TaskID == "" && c.BlockerID == "" {
			c.TaskID, c.BlockerID = parent.TaskID, parent.BlockerID
		}
	}
	planID, err := t.commentedPlan(ctx, c)
	if err != nil {
		return plan.Comment{}, err
	}
	if c.PlanID != "" && c.PlanID != planID {
		return plan.Comment{}, fmt.Errorf("what it's on is in plan %s, not in plan_id %s", planID, c.PlanID)
	}
	if c.ParentID != "" && parent.PlanID != planID {
		return plan.Comment{}, fmt.Errorf("parent_id %s is a comment in another plan", c.ParentID)
	}
	c.PlanID = planID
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
	return c, t.q.InsertComment(ctx, db.InsertCommentParams{
		ID: c.ID, PlanID: nullID(c.PlanID), TaskID: nullID(string(c.TaskID)), BlockerID: nullID(string(c.BlockerID)),
		ParentID: nullID(string(c.ParentID)), Kind: string(c.Kind), Verdict: nullStr(c.Verdict), Body: c.Body,
		Actor: c.Actor, Agent: nullStr(c.Agent), Session: nullStr(c.Session), Host: nullStr(c.Host), Repo: nullStr(c.Repo),
		Cwd: nullStr(c.Cwd), StartedAt: nullStr(c.StartedAt), CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	})
}

// commentedPlan checks what c is on, and returns its plan.
func (t *Tx) commentedPlan(ctx context.Context, c plan.Comment) (string, error) {
	switch {
	case (c.TaskID == "") == (c.BlockerID == ""):
		return "", errors.New("a comment is on one thing: give task_id or blocker_id, or parent_id to reply to a comment")
	case c.TaskID != "":
		id, err := t.TaskPlanID(ctx, string(c.TaskID))
		if errors.Is(err, ErrNotFound) {
			return "", fmt.Errorf("task_id: %w", notFound{"task", string(c.TaskID)})
		}
		return id, err
	}
	b, err := t.q.GetBlockerByID(ctx, string(c.BlockerID))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", fmt.Errorf("blocker_id: %w", notFound{"blocker", string(c.BlockerID)})
	case err != nil:
		return "", err
	case b.Kind == string(plan.BlockerTask):
		// Several tasks may wait on one question, each with a blocker, and a comment is about the question.
		return "", fmt.Errorf("blocker %s waits on a task: comment on that task (task_id %s)", c.BlockerID, b.BlockingTaskID.String)
	}
	return b.PlanID, nil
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
	return c, t.q.SetComment(ctx, db.SetCommentParams{Kind: string(c.Kind), Body: c.Body, UpdatedAt: c.UpdatedAt, ID: c.ID})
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
// were: plan by plan, oldest first, so that each comes before its replies.
func (t *Tx) DeleteComments(ctx context.Context, ids []string) ([]plan.Comment, error) {
	gone := map[string]bool{}
	var plans []string
	for _, id := range ids {
		c, err := t.Comment(ctx, id)
		if err != nil {
			return nil, err
		}
		gone[id] = true
		if !slices.Contains(plans, c.PlanID) {
			plans = append(plans, c.PlanID)
		}
	}
	var out []plan.Comment
	for _, p := range plans {
		cs, err := t.Comments(ctx, p)
		if err != nil {
			return nil, err
		}
		// Ones saved at the same moment can come before what they reply to, so look until nothing is new.
		for n := -1; n != len(gone); {
			n = len(gone)
			for _, c := range cs {
				if gone[string(c.ParentID)] {
					gone[c.ID] = true
				}
			}
		}
		cs = slices.DeleteFunc(cs, func(c plan.Comment) bool { return !gone[c.ID] })
		for len(cs) > 0 {
			// The oldest one that replies to none of the others that are left.
			i := slices.IndexFunc(cs, func(c plan.Comment) bool {
				return !slices.ContainsFunc(cs, func(p plan.Comment) bool { return p.ID == string(c.ParentID) })
			})
			out, cs = append(out, cs[i]), slices.Delete(cs, i, i+1)
		}
	}
	for _, id := range ids {
		if err := t.q.DeleteComment(ctx, id); err != nil {
			return nil, err
		}
	}
	return out, nil
}
