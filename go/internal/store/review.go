package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// A plan's review times say when the user last reviewed it, and when an AI last did and with which model. They're
// shown only: nothing waits on them. Setting one isn't a change to the plan's contents, so updated_at stays, but the
// history records it like any write, so it undoes.

// PlanReview is a plan's review times; each is empty when it never happened.
type PlanReview struct {
	HumanAt string // when the user last marked the plan reviewed (RFC 3339, UTC)
	AIAt    string // when an AI review last finished
	AIModel string // that review's model, as gad names it ("opus_5.5")
}

// PlanReview reads a stored plan's review times.
func (t *Tx) PlanReview(ctx context.Context, planID string) (PlanReview, error) {
	p, err := t.plan(ctx, planID)
	if err != nil {
		return PlanReview{}, err
	}
	return reviewOf(p), nil
}

func reviewOf(p db.Plan) PlanReview {
	return PlanReview{HumanAt: p.LastHumanReviewAt.String, AIAt: p.LastAiReviewAt.String, AIModel: p.LastAiReviewModel.String}
}

func (t *Tx) plan(ctx context.Context, planID string) (db.Plan, error) {
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return db.Plan{}, ErrNotFound
	}
	return p, err
}

// SetHumanReview records that the user reviewed a plan now, or with reviewed false clears it, so the plan shows as
// never reviewed. It reports whether anything changed: clearing a plan that has no review changes nothing. The review
// is the user's: an agent sets or clears it only with their own words asking for it (Change.UserAsked), as it does
// their Agent Instructions.
func (t *Tx) SetHumanReview(ctx context.Context, planID string, reviewed bool) (bool, error) {
	p, err := t.plan(ctx, planID)
	if err != nil {
		return false, err
	}
	if !t.ForUser() && len(strings.Fields(t.by.UserAsked)) < minAsked {
		return false, fmt.Errorf("plan %s: its review is the user's: mark it only when the user says they reviewed the plan, "+
			"and send their own words with --user-asked \"<their words>\" (at least %d words)", p.Slug, minAsked)
	}
	at := sql.NullString{String: t.now, Valid: reviewed}
	if !reviewed && !p.LastHumanReviewAt.Valid {
		return false, nil
	}
	return true, t.q.SetPlanHumanReview(ctx, db.SetPlanHumanReviewParams{LastHumanReviewAt: at, ID: planID})
}

// SetAIReview records that an AI review of a plan finished now, with the model that made it; an empty model clears
// both. It reports whether anything changed.
func (t *Tx) SetAIReview(ctx context.Context, planID, model string) (bool, error) {
	p, err := t.plan(ctx, planID)
	if err != nil {
		return false, err
	}
	if model == "" && !p.LastAiReviewAt.Valid && !p.LastAiReviewModel.Valid {
		return false, nil
	}
	return true, t.q.SetPlanAIReview(ctx, db.SetPlanAIReviewParams{
		LastAiReviewAt:    sql.NullString{String: t.now, Valid: model != ""},
		LastAiReviewModel: sql.NullString{String: model, Valid: model != ""},
		ID:                planID,
	})
}

// reviewedColumns are, by entity, the columns of a plan's text: a change to one is a change since a review. An
// entity not listed never counts: a comment, a wait, a tie between an artifact and a task, a Work Log entry. Nor
// does a column not listed: a task's status or comments, a question's answer, the plan's status, priority or tags,
// the review times themselves. nil means every column but the times.
var reviewedColumns = map[string][]string{
	"plans":         {"slug", "title", "objective"},
	"phases":        {"slug", "title"},
	"tasks":         {"phase_id", "slug", "title", "kind", "design", "relevant_files", "unknowns", "verification"},
	"blockers":      {"slug", "title", "kind", "body", "relevant_files"},
	"notes":         nil, // before the sections had columns; a Work Log note is left out below
	"plan_sections": nil, // Project Background and Agent Instructions
	"links":         nil,
	"artifacts":     nil,
}

// ChangesSince returns the IDs of the changes made to a plan's text after the given time, oldest first: what a
// reviewer at that time hasn't seen. A row's create and delete always count; an update counts when one of the
// columns in reviewedColumns differs from the row's state before it. With since empty, every such change counts. The
// store's own baselines never count: they record rows as they were, as an upgrade that moved them does.
func (t *Tx) ChangesSince(ctx context.Context, planID, since string) ([]string, error) {
	var items []db.ChangeItem
	var err error
	if since == "" {
		items, err = t.q.ListChangeItemsByPlan(ctx, planID)
	} else {
		items, err = t.q.ListChangeItemsOfRowsSince(ctx, db.ListChangeItemsOfRowsSinceParams{PlanID: planID, Since: since})
	}
	if err != nil {
		return nil, err
	}
	baselines, err := t.q.ListBaselineChanges(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	before := map[string]map[string]any{} // each row as it was after the item last read
	for _, it := range items {
		cols, ok := reviewedColumns[it.Entity]
		if !ok {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal([]byte(it.Row), &row); err != nil {
			return nil, fmt.Errorf("change item %s: %w", it.ID, err)
		}
		key := it.Entity + "/" + it.RowID
		prev, seen := before[key]
		before[key] = row
		if it.CreatedAt <= since || (len(out) > 0 && out[len(out)-1] == it.ChangeID) || slices.Contains(baselines, it.ChangeID) {
			continue
		}
		if it.Entity == "notes" && (row["kind"] == "log" || prev["kind"] == "log") {
			continue
		}
		if it.Op != "update" || !seen || textChanged(cols, prev, row) {
			out = append(out, it.ChangeID)
		}
	}
	return out, nil
}

// textChanged is whether an update changed one of cols, or with cols nil any column but the bookkeeping ones.
func textChanged(cols []string, prev, row map[string]any) bool {
	if cols == nil {
		for c := range merged(prev, row) {
			switch c {
			case "updated_at", "created_at", "rank":
				continue
			}
			if !reflect.DeepEqual(prev[c], row[c]) {
				return true
			}
		}
		return false
	}
	for _, c := range cols {
		if !reflect.DeepEqual(prev[c], row[c]) {
			return true
		}
	}
	return false
}

func merged(a, b map[string]any) map[string]bool {
	m := map[string]bool{}
	for c := range a {
		m[c] = true
	}
	for c := range b {
		m[c] = true
	}
	return m
}

// Review returns a stored plan's review times, with the changes to its text since each. A review that never happened
// counts nothing: the plan shows as not reviewed, which says more.
func (t *Tx) Review(ctx context.Context, planID string) (plan.Review, error) {
	p, err := t.plan(ctx, planID)
	if err != nil {
		return plan.Review{}, err
	}
	return t.reviewOfRow(ctx, p)
}

// reviewOfRow is Review for a plans row read already.
func (t *Tx) reviewOfRow(ctx context.Context, p db.Plan) (plan.Review, error) {
	var err error
	r := plan.Review{HumanAt: strPtr(p.LastHumanReviewAt), AIAt: strPtr(p.LastAiReviewAt), AIModel: strPtr(p.LastAiReviewModel)}
	count := func(at *string) (int, error) {
		if at == nil {
			return 0, nil
		}
		ids, err := t.ChangesSince(ctx, p.ID, *at)
		return len(ids), err
	}
	if r.HumanChanges, err = count(r.HumanAt); err != nil {
		return r, err
	}
	r.AIChanges, err = count(r.AIAt)
	return r, err
}
