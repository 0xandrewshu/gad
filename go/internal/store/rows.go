package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Lookups for the blockers and links commands (cli/refs.go), like NoteStamps and
// NotePlanID for notes.

// BlockerStamps returns the timestamps of every blocker of a plan, by blocker ID.
func (t *Tx) BlockerStamps(ctx context.Context, planID string) (map[string]Stamps, error) {
	rows, err := t.q.ListBlockersByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]Stamps, len(rows))
	for _, r := range rows {
		m[r.ID] = Stamps{CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	return m, nil
}

// LinkStamps returns the timestamps of every link of a plan, by link ID.
func (t *Tx) LinkStamps(ctx context.Context, planID string) (map[string]Stamps, error) {
	rows, err := t.q.ListLinksByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]Stamps, len(rows))
	for _, r := range rows {
		m[r.ID] = Stamps{CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	return m, nil
}

// BlockerPlanID returns the ID of the plan the blocker with the given ID belongs to.
func (t *Tx) BlockerPlanID(ctx context.Context, id string) (string, error) {
	b, err := t.q.GetBlockerByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return b.PlanID, err
}

// LinkPlanID returns the ID of the plan the link with the given ID belongs to.
func (t *Tx) LinkPlanID(ctx context.Context, id string) (string, error) {
	l, err := t.q.GetLinkByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return l.PlanID, err
}

// OpenBlockerIDs returns the plan's open blockers (the open_blockers view), as a set of IDs.
func (t *Tx) OpenBlockerIDs(ctx context.Context, planID string) (map[string]bool, error) {
	rows, err := t.q.ListOpenBlockersByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]bool, len(rows))
	for _, r := range rows {
		m[r.ID] = true
	}
	return m, nil
}

// PlanIDs returns every stored plan's ID, in `plans list` order.
func (t *Tx) PlanIDs(ctx context.Context) ([]string, error) {
	rows, err := t.q.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids, nil
}

// LinksInto returns the IDs of links from other plans into the plan or its tasks, each with the
// ID of the plan that holds it.
func (t *Tx) LinksInto(ctx context.Context, planID string) (ids, planIDs []string, err error) {
	rows, err := t.q.ListLinksToPlan(ctx, nullID(planID))
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rows {
		ids = append(ids, r.ID)
		planIDs = append(planIDs, r.PlanID)
	}
	return ids, planIDs, nil
}

// Now is the transaction's timestamp (RFC 3339, UTC), the one its writes record.
func (t *Tx) Now() string { return t.now }

// Warn adds a warning, printed on stderr once the transaction commits.
func (t *Tx) Warn(format string, a ...any) { t.warnf(format, a...) }

// resolveOrphans links the orphan links of other plans whose text names the plan just saved
// : "x", "plans/x.md", "`x`", each optionally
// followed by a task number ("x:1.1", or before the colon form "x 1.1", "plans/x.md Task 1.1"). Only the last path element is
// compared with the slug, so a repo prefix or an archive folder doesn't matter. Text naming a task
// the plan doesn't have stays an orphan. Each link it links is reported as a warning.
func (t *Tx) resolveOrphans(ctx context.Context, planID, slug string) (bool, error) {
	rows, err := t.q.ListOrphanLinks(ctx)
	if err != nil {
		return false, err
	}
	touched := map[string]bool{}
	for _, l := range rows {
		if l.PlanID == planID || !l.ToRef.Valid {
			continue
		}
		f := splitRefTarget(l.ToRef.String)
		if f == nil || refSlug(f[1]) != slug {
			continue
		}
		var taskID sql.NullString
		if f[2] != "" {
			tk, err := t.q.GetTaskBySlug(ctx, db.GetTaskBySlugParams{PlanSlug: slug, TaskSlug: f[2]})
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return false, err
			}
			if l.FromTaskID.Valid && l.FromTaskID.String == tk.ID {
				continue
			}
			taskID = nullID(tk.ID)
		}
		if err := t.q.UpdateLink(ctx, db.UpdateLinkParams{
			FromTaskID: l.FromTaskID, ToPlanID: nullID(planID), ToTaskID: taskID,
			Title: l.Title, Kind: l.Kind, Orphan: 0, ToRef: sql.NullString{}, UpdatedAt: t.now, ID: l.ID,
		}); err != nil {
			return false, err
		}
		touched[l.PlanID] = true
		from, err := t.q.GetPlanByID(ctx, l.PlanID)
		if err != nil {
			return false, err
		}
		t.warnf("%s %s: linked to %s (it was text, %q)", from.Slug, l.Slug, map[bool]string{true: plan.TaskRef(slug, f[2]), false: slug}[f[2] != ""], l.ToRef.String)
	}
	return len(touched) > 0, t.touch(ctx, touched)
}

// PlansWaitingOn returns the IDs of the plans holding a task blocker that waits on the given
// task and isn't cleared, in the order those blockers were created, each plan once.
func (t *Tx) PlansWaitingOn(ctx context.Context, taskID string) ([]string, error) {
	rows, err := t.q.ListBlockersByBlockingTask(ctx, nullID(taskID))
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range rows {
		if !r.ClearedAt.Valid && !slices.Contains(ids, r.PlanID) {
			ids = append(ids, r.PlanID)
		}
	}
	return ids, nil
}
