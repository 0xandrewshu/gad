package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"gad/internal/plan"
)

// PlanTimes returns when gad inserted a plan's row, "" for a plan stored before it kept that, and when the plan or
// any of its rows last changed, as gad plans list says (both RFC 3339, UTC). In a transaction that changed the plan,
// updated is that change's time.
func (t *Tx) PlanTimes(ctx context.Context, planID string) (inserted, updated string, err error) {
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", fmt.Errorf("plan not found: %s: %w", planID, ErrNotFound)
	}
	return p.InsertedAt.String, p.UpdatedAt, err
}

// PausedSince is when a paused plan was paused, from its history: the first change of the latest run of changes that
// left it paused (RFC 3339, UTC). It's "" for a plan that isn't paused, and while the change that paused it is still in
// its transaction, which records it only at the end.
func (t *Tx) PausedSince(ctx context.Context, planID string) (string, error) {
	rows, err := t.q.ListPlanStatuses(ctx, planID)
	if err != nil {
		return "", err
	}
	since := ""
	for _, r := range rows {
		if r.Status != string(plan.PlanPaused) {
			break
		}
		since = r.CreatedAt
	}
	return since, nil
}
