package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Proposals: the changes an agent's reply listed that the user's words
// didn't ask for are kept as a request that only checks, drafted already, with no check run. Apply, Discard, Check
// again and Undo then come as a check's drafts do.

// Draft is a proposal to keep for the user.
type Draft struct {
	Title    string     // what it changes, in a line
	Body     string     // what the entry says, and where it was proposed: what a Check again works from
	Changes  []Proposed // as checkSchema's changes
	Versions map[string]string
}

// ProposeDraft saves d as a request of kind update that only checks, drafted, made by this transaction's actor and
// session. Versions are its plans, each with the version the changes were made against: one that has moved since makes
// Apply ask for a check again. A draft doesn't hold its plans (Request.Holds), so no other request is in the way.
func (t *Tx) ProposeDraft(ctx context.Context, d Draft) (Request, error) {
	if len(d.Changes) == 0 || len(d.Versions) == 0 {
		return Request{}, errors.New("a proposal needs changes, and the plans they're about")
	}
	proposal, err := json.Marshal(map[string]any{"changes": d.Changes})
	if err != nil {
		return Request{}, err
	}
	slug, err := t.q.NextRequestSlug(ctx)
	if err != nil {
		return Request{}, err
	}
	actor := t.by.Actor
	if actor == "" {
		actor = "unknown"
	}
	id, body := t.newID(), strings.TrimSpace(d.Body)
	err = t.q.InsertRequest(ctx, db.InsertRequestParams{
		ID: id, Slug: slug, Title: d.Title, Kind: RequestUpdate, Status: StatusOpen, Step: nullStr(nonEmpty(StepDraft)),
		Body: nullStr(nonEmpty(body)), CheckOnly: 1, Actor: actor, Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now,
		Priority: string(plan.PriorityMedium),
	})
	if err != nil {
		return Request{}, err
	}
	for planID, v := range d.Versions {
		p, err := t.q.GetPlanByID(ctx, planID)
		if err != nil {
			return Request{}, err
		}
		err = t.q.InsertRequestPlan(ctx, db.InsertRequestPlanParams{ID: t.newID(), RequestID: id, PlanID: planID, PlanSlug: p.Slug, Role: "source", CreatedAt: t.now, UpdatedAt: t.now})
		if err != nil {
			return Request{}, err
		}
		if err := t.q.SetRequestPlanVersion(ctx, db.SetRequestPlanVersionParams{PlanVersion: nullStr(&v), UpdatedAt: t.now, RequestID: id, PlanID: planID}); err != nil {
			return Request{}, err
		}
	}
	if _, err := t.q.SetRequestCheck(ctx, db.SetRequestCheckParams{
		Proposal: sql.NullString{String: string(proposal), Valid: true}, CheckSession: nullStr(nonEmpty(t.by.Session)),
		Status: StatusOpen, Step: nullStr(nonEmpty(StepDraft)), UpdatedAt: t.now, ID: id,
	}); err != nil {
		return Request{}, err
	}
	return t.Request(ctx, id)
}

// AddRequestEntry posts an entry of a request's Conversation (plan.CommentKind.Entry), under the message parent.
func (t *Tx) AddRequestEntry(ctx context.Context, requestID, parent string, kind plan.CommentKind, body string) error {
	if !kind.Entry() {
		return errors.New("not an entry: " + string(kind))
	}
	return t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
		ID: t.newID(), RequestID: nullID(requestID), ParentID: nullID(parent), Kind: string(kind), Body: body, Actor: t.actor(),
		Agent: nullStr(nonEmpty(t.by.Agent)), Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now,
	})
}
