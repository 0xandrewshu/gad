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

// Undo by an agent: when later work is in the way, gad can't undo alone. The user asks an
// agent instead, with a request of kind undo. It's checked like the other kinds: the agent says how to keep the later
// work, with an undo op and the changes that give that work a place, and asks when there's no clear one. All or nothing:
// gad never undoes the easy part first.

// commentUndo is the kind of a request's comment that lists the changes it undoes, one ID a line after its first line.
const commentUndo = "undo"

// AskUndo saves a request for an agent to undo changes, queued. Its plans are those the changes touched, and it's an
// undo of a request when every change was made for that one.
func (t *Tx) AskUndo(ctx context.Context, ids []string, title string) (Request, error) {
	ids, err := t.InEffect(ctx, ids)
	if err != nil {
		return Request{}, err
	}
	if len(ids) == 0 {
		return Request{}, errors.New("those changes are undone already")
	}
	planIDs, err := t.q.PlansOfChanges(ctx, ids)
	if err != nil {
		return Request{}, err
	}
	slices.Sort(planIDs)
	var plans []db.Plan
	for _, id := range planIDs {
		p, err := t.q.GetPlanByID(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			continue // deleted since: the undo brings it back
		}
		if err != nil {
			return Request{}, err
		}
		open, err := t.inTheWay(ctx, p.ID, RequestUndo, "")
		if err != nil {
			return Request{}, err
		}
		if open != "" {
			return Request{}, fmt.Errorf("plan %s has an open request already, number %s: wait for it, or cancel it", p.Slug, open)
		}
		plans = append(plans, p)
	}
	of, err := t.q.ListChangeRequests(ctx, ids)
	if err != nil {
		return Request{}, err
	}
	slug, err := t.q.NextRequestSlug(ctx)
	if err != nil {
		return Request{}, err
	}
	if title == "" {
		title = fmt.Sprintf("Undo: %d %s", len(ids), map[bool]string{true: "change", false: "changes"}[len(ids) == 1])
	}
	actor := t.by.Actor
	if actor == "" {
		actor = "unknown"
	}
	id := t.newID()
	in := db.InsertRequestParams{
		ID: id, Slug: slug, Title: title, Kind: RequestUndo, Status: StatusReview, Step: nullStr(nonEmpty(StepQueued)), Actor: actor,
		Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now, Priority: string(plan.PriorityMedium),
	}
	if len(of) == 1 {
		in.UndoOfID = of[0]
	}
	if err := t.q.InsertRequest(ctx, in); err != nil {
		return Request{}, err
	}
	for _, p := range plans {
		err := t.q.InsertRequestPlan(ctx, db.InsertRequestPlanParams{ID: t.newID(), RequestID: id, PlanID: p.ID, PlanSlug: p.Slug, Role: "source", CreatedAt: t.now, UpdatedAt: t.now})
		if err != nil {
			return Request{}, err
		}
	}
	err = t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
		ID: t.newID(), RequestID: nullID(id), Kind: commentUndo, Body: "Changes to undo:\n" + strings.Join(ids, "\n"), Actor: actor,
		Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now,
	})
	if err != nil {
		return Request{}, err
	}
	return t.Request(ctx, id)
}

// UndoIDs are the changes that a request of kind undo undoes.
func (t *Tx) UndoIDs(ctx context.Context, id string) ([]string, error) {
	cs, err := t.RequestComments(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, c := range cs {
		if c.Kind == commentUndo {
			_, list, _ := strings.Cut(c.Body, "\n")
			return strings.Fields(list), nil
		}
	}
	return nil, fmt.Errorf("request %s names no changes to undo", id)
}

// UndoAsked maps each change that an open undo request will undo to that request's number.
func (t *Tx) UndoAsked(ctx context.Context) (map[string]string, error) {
	rs, err := t.Requests(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, r := range rs {
		if r.Kind != RequestUndo || !r.Holds() {
			continue
		}
		ids, err := t.UndoIDs(ctx, r.ID)
		if err != nil {
			continue // one made by gad alone, which has none
		}
		for _, id := range ids {
			out[id] = r.Slug
		}
	}
	return out, nil
}

// undoNow is the undo op of a request of kind undo: it undoes the changes as the agent said, and returns a step for
// each row that went back. It runs before the other ops, which then see the plans as the undo left them.
func (c *carry) undoNow(p Proposed) ([]string, error) {
	resolve := UndoResolve(p.Status)
	if resolve != UndoLater && resolve != UndoOld {
		return nil, fmt.Errorf("an undo's status %q: want later or old", p.Status)
	}
	ids, err := c.t.UndoIDs(c.ctx, c.r.ID)
	if err != nil {
		return nil, err
	}
	res, err := c.t.Undo(c.ctx, ids, resolve)
	if err != nil {
		return nil, err
	}
	steps := make([]string, 0, len(res.Rows)+len(res.Kept))
	for _, r := range res.Rows {
		steps = append(steps, undoStep(r))
	}
	for _, k := range res.Kept {
		steps = append(steps, fmt.Sprintf("%s: kept the later work (%s)", k.Ref, k.Why))
	}
	return steps, nil
}

// UndoAlone carries out a request of kind undo that nothing is in the way of anymore, as gad would have at first: no
// agent is needed. An UndoError when there is something.
func (t *Tx) UndoAlone(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	ids, err := t.UndoIDs(ctx, r.ID)
	if err != nil {
		return r, err
	}
	res, err := t.Undo(ctx, ids, UndoStop)
	if err != nil {
		return r, err
	}
	steps := []string{"Nothing was in the way anymore, so gad undid it with no agent"}
	for _, row := range res.Rows {
		steps = append(steps, undoStep(row))
	}
	for _, s := range steps {
		err := t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
			ID: t.newID(), RequestID: nullID(r.ID), Kind: "step", Body: s, Actor: "gad", CreatedAt: t.now, UpdatedAt: t.now,
		})
		if err != nil {
			return r, err
		}
	}
	done := sql.NullString{String: t.now, Valid: true}
	if _, err := t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{Status: StatusDone, Step: nullStr(nonEmpty(StepChanged)), FinishedAt: done, UpdatedAt: t.now, ID: r.ID}); err != nil {
		return r, err
	}
	t.request = r.ID
	t.by.Command = CommandUndo
	return t.Request(ctx, r.ID)
}

// UndoPreview says what undoing a request's changes runs into, for the agent: what's in the way, and what would go
// back if the later work were kept. It undoes to find out, so call it only in a transaction that's rolled back (DryRun).
func (t *Tx) UndoPreview(ctx context.Context, id string) (inWay []UndoConflict, later UndoResult, err error) {
	ids, err := t.UndoIDs(ctx, id)
	if err != nil {
		return nil, later, err
	}
	_, err = t.Undo(ctx, ids, UndoStop)
	var stop *UndoError
	if errors.As(err, &stop) {
		inWay, err = stop.Conflicts, nil
	}
	if err != nil || len(inWay) == 0 {
		return nil, later, err // nothing in the way: that undo went through
	}
	later, err = t.Undo(ctx, ids, UndoLater)
	var hard *UndoError
	if errors.As(err, &hard) {
		err = nil // keeping the later work isn't enough either: the agent has to say how
	}
	return inWay, later, err
}
