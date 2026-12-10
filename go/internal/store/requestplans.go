package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// RoleRemoved is the role of a plan that was taken off a request.
const RoleRemoved = "removed"

// RemoveRequestPlan takes a plan, given by its ID or slug, off a request, whoever linked it. What the request changed
// already stays. An open request is checked again without the plan: at once when it's an agent's or has drafts, and
// otherwise when the user sends it. One that can't do without the plan is refused, to cancel instead.
func (t *Tx) RemoveRequestPlan(ctx context.Context, ref, planRef string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	id, err := t.PlanIDBySlug(ctx, planRef)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return r, err
	}
	named := err == nil
	if !named {
		id = planRef // an ID, or the slug of a plan renamed or deleted since
	}
	i := slices.IndexFunc(r.Plans, func(p RequestPlan) bool { return p.PlanID == id || !named && p.PlanSlug == planRef })
	if i < 0 {
		return r, fmt.Errorf("request %s isn't about plan %s", r.Slug, planRef)
	}
	p := r.Plans[i]
	if p.Role != "source" {
		return r, fmt.Errorf("request %s made plan %s, so that link stays", r.Slug, p.PlanSlug)
	}
	open := OpenRequest(r.Status)
	if open && !canDoWithout(r) {
		return r, fmt.Errorf("request %s (%s) can't do without plan %s: cancel it instead", r.Slug, r.Kind, p.PlanSlug)
	}
	if err := t.q.SetRequestPlanRole(ctx, db.SetRequestPlanRoleParams{Role: RoleRemoved, UpdatedAt: t.now, RequestID: r.ID, PlanID: p.PlanID}); err != nil {
		return r, err
	}
	if err := t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
		ID: t.newID(), RequestID: nullID(r.ID), Kind: "step", Body: "Removed the plan " + p.PlanSlug + " from the request", Actor: t.actor(),
		CreatedAt: t.now, UpdatedAt: t.now,
	}); err != nil {
		return r, err
	}
	if open {
		if err := t.recheckWithout(ctx, r.ID); err != nil {
			return r, err
		}
	}
	return t.Request(ctx, r.ID)
}

// canDoWithout reports whether an open request still makes sense with one plan fewer. A request in words, or for a new
// plan, may be about none; a combine needs two; a spin-off and an undo need what they have.
func canDoWithout(r Request) bool {
	left := -1
	for _, p := range r.Plans {
		if p.Role == "source" {
			left++
		}
	}
	switch r.Kind {
	case RequestGeneral, RequestUpdate, RequestNewPlan:
		return true
	case RequestClose, RequestArchive, RequestReopen:
		return left >= 1
	case RequestCombine:
		return left >= 2
	}
	return false
}

// recheckWithout drops what an open request's last check proposed, which may change a plan that was just taken off it,
// and queues the check again when no answer of the user's is due first.
func (t *Tx) recheckWithout(ctx context.Context, id string) error {
	r, err := t.Request(ctx, id)
	if err != nil {
		return err
	}
	drafted := r.Drafted()
	// updated_at moves too, so a check that's running now isn't saved (SaveCheck).
	step := r.Step
	if r.Status == StatusReview {
		step = nonEmpty(StepQueued)
	}
	if _, err := t.q.SetRequestCheck(ctx, db.SetRequestCheckParams{
		CheckSession: nullStr(r.CheckSession), Status: r.Status, Step: nullStr(step), UpdatedAt: t.now, ID: r.ID,
	}); err != nil {
		return err
	}
	if !drafted {
		return nil
	}
	// Another request may have taken a plan since the drafts, which hold none: then the user says when to check again.
	if why := t.alone(ctx, r); why != nil {
		return t.moveRequest(ctx, r, StatusOpen, StepFailed, "A plan was removed from it, so it needs another check. "+why.Error())
	}
	return t.moveRequest(ctx, r, StatusReview, StepQueued, "")
}

// linkedStep starts the step that says an agent linked a plan. A request gets such links once (Linked), so a check
// can't add plans without end.
const linkedStep = "Linked the plan "

// Linked reports whether a check has linked plans to the request already.
func (t *Tx) Linked(ctx context.Context, id string) (bool, error) {
	cs, err := t.RequestComments(ctx, id)
	return slices.ContainsFunc(cs, func(c plan.Comment) bool { return c.Kind == "step" && strings.HasPrefix(c.Body, linkedStep) }), err
}

// LinkRequestPlans adds the plans that a running check says the request's words are about, given by slug, and queues the
// request to be checked again with them: the agent reads them in full then, and their versions are recorded. It adds
// them only to a request in words, as it was when the check started (updatedAt), that has no linked plan yet. It leaves
// out a slug of no plan, one the request has, and one the user took off it. n is how many it added; with none, the check
// is to be saved as it is. A plan that another request has to itself is an error.
func (t *Tx) LinkRequestPlans(ctx context.Context, ref, updatedAt string, slugs []string) (n int, err error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return 0, err
	}
	if r.Status != StatusReview || deref(r.Step) != StepChecking || r.UpdatedAt != updatedAt {
		return 0, ErrRequestChanged
	}
	if !InWords(r.Kind) {
		return 0, nil
	}
	if linked, err := t.Linked(ctx, r.ID); err != nil || linked {
		return 0, err
	}
	has := map[string]bool{}
	for _, p := range slices.Concat(r.Plans, r.Removed) {
		has[p.PlanID] = true
	}
	for _, slug := range slugs {
		id, err := t.PlanIDBySlug(ctx, slug)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return n, err
		}
		if has[id] {
			continue
		}
		has[id] = true
		open, err := t.inTheWay(ctx, id, r.Kind, r.Slug)
		if err != nil {
			return n, err
		}
		if open != "" {
			return n, fmt.Errorf("it's about plan %s, which request %s has to itself: wait for it, or cancel it, then try again", slug, open)
		}
		if err := t.q.InsertRequestPlan(ctx, db.InsertRequestPlanParams{ID: t.newID(), RequestID: r.ID, PlanID: id, PlanSlug: slug, Role: "source", CreatedAt: t.now, UpdatedAt: t.now}); err != nil {
			return n, err
		}
		if err := t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
			ID: t.newID(), RequestID: nullID(r.ID), Kind: "step", Body: linkedStep + slug + ": your words are about it", Actor: "agent",
			CreatedAt: t.now, UpdatedAt: t.now,
		}); err != nil {
			return n, err
		}
		n++
	}
	if n == 0 {
		return 0, nil
	}
	return n, t.moveRequest(ctx, r, StatusReview, StepQueued, "")
}
