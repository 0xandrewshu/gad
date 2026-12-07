package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
