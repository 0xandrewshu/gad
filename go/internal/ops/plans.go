package ops

import (
	"context"
	"slices"

	"gad/internal/plan"
	"gad/internal/store"
)

// PlanGetInput names the plan `gad plans get` prints.
type PlanGetInput struct {
	ID   string // the plan's ID
	AsOf string // a change's ID: the plan as it was right after it; "" for now
}

// GetPlan returns a stored plan. A read fixes nothing, so it warns about a task whose 🚫 doesn't
// match its blockers.
func GetPlan(ctx context.Context, tx *store.Tx, _ Deps, in PlanGetInput) (plan.Document, error) {
	if in.AsOf != "" {
		doc, err := tx.PlanAsOf(ctx, in.ID, in.AsOf)
		if IsNotFound(err) {
			return plan.Document{}, notFound("%v (as of change %s)", err, in.AsOf)
		}
		return doc, err
	}
	doc, err := LoadPlan(ctx, tx, in.ID)
	if err != nil {
		return plan.Document{}, err
	}
	bad, err := tx.InvalidBlocked(ctx, doc.Plan.ID)
	if err != nil {
		return plan.Document{}, err
	}
	for i, t := range doc.Tasks {
		if slices.Contains(bad, t.ID) {
			tx.Warn("tasks[%d] (%s): %s: %s", i, t.ID, t.Slug, store.InvalidBlockedMsg)
		}
	}
	return doc, nil
}

// LoadPlan loads the plan with the given ID.
func LoadPlan(ctx context.Context, tx *store.Tx, id string) (plan.Document, error) {
	doc, err := tx.LoadByID(ctx, id)
	if IsNotFound(err) {
		return plan.Document{}, notFound("plan not found: %s", id)
	}
	return doc, err
}
