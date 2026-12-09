package ops

import (
	"context"
	"maps"
	"slices"

	"gad/internal/plan"
	"gad/internal/store"
)

// StoredBlockers returns a loaded plan's blockers as stored, in plan order.
func StoredBlockers(ctx context.Context, tx *store.Tx, doc plan.Document) ([]plan.StoredBlocker, error) {
	stamps, err := tx.BlockerStamps(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	open, err := tx.OpenBlockerIDs(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	out := make([]plan.StoredBlocker, len(doc.Blockers))
	for i, b := range doc.Blockers {
		out[i] = plan.StoredBlocker{
			Blocker: b, CreatedAt: stamps[b.ID].CreatedAt, UpdatedAt: stamps[b.ID].UpdatedAt,
			Status: stamps[b.ID].Status, Step: stamps[b.ID].Step,
			Open: open[b.ID], TaskRef: plan.TaskRef(doc.Plan.Slug, taskSlug(doc, string(b.TaskID))),
		}
		if !b.Kind.OnUser() {
			continue
		}
		out[i].TaskRef = plan.TaskRef(doc.Plan.Slug, b.Slug)
		held, err := tx.HeldTasks(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		out[i].Holds = doc.Holds(b)
		for _, id := range slices.Sorted(maps.Keys(held)) {
			if held[id] != doc.Plan.ID {
				out[i].Holds = append(out[i].Holds, id)
			}
		}
		for _, w := range doc.Waits {
			if string(w.BlockerID) == b.ID {
				out[i].WaitsOn = append(out[i].WaitsOn, w.On())
			}
		}
	}
	return out, nil
}

// taskSlug returns the slug of the task with the given ID in d, or "".
func taskSlug(d plan.Document, id string) string {
	for _, t := range d.Tasks {
		if t.ID == id {
			return t.Slug
		}
	}
	return ""
}
