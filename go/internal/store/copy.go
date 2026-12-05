package store

import (
	"context"
	"database/sql"
	"errors"

	"gad/internal/plan"
)

// CopyPlan is what a copy of the plans needs to know of one before it loads it (internal/plancopy).
type CopyPlan struct {
	ID, Slug     string
	Status       plan.PlanStatus
	Repo, Branch *string // where it was first stored
	Change       int64   // differs after any change to the plan
}

// CopyPlans lists every plan, the closed ones too.
func (t *Tx) CopyPlans(ctx context.Context) ([]CopyPlan, error) {
	rows, err := t.q.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	changes, err := t.q.LastChangeByPlan(ctx)
	if err != nil {
		return nil, err
	}
	last := map[string]int64{}
	for _, c := range changes {
		last[c.PlanID] = c.LastChange
	}
	out := make([]CopyPlan, 0, len(rows))
	for _, r := range rows {
		out = append(out, CopyPlan{r.ID, r.Slug, plan.PlanStatus(r.Status), strPtr(r.Repo), strPtr(r.Branch), last[r.ID]})
	}
	return out, nil
}

// DatabaseID names the database, and not only its file: a restored backup has the same one. "" before the first change.
func (t *Tx) DatabaseID(ctx context.Context) (string, error) {
	id, err := t.q.FirstChange(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}
