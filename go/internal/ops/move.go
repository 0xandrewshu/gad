package ops

import (
	"context"
	"errors"

	"gad/internal/plan"
	"gad/internal/store"
)

// `tasks move`: a task goes to a phase of another plan, as a copy there.

// moveFields are the keys a move body may have.
var moveFields = []string{"id", "phase_id", "slug"}

// TaskMove is one item of a move: the task, the phase it goes to, and the copy's slug ("" for the
// phase's next number).
type TaskMove struct{ ID, PhaseID, Slug string }

// MoveItem reads one move item.
func MoveItem(obj Object) (TaskMove, error) {
	var m TaskMove
	if err := obj.CheckKeys(moveFields...); err != nil {
		return m, err
	}
	var ok bool
	var err error
	if m.ID, ok, err = obj.Str("id"); err != nil {
		return m, err
	} else if !ok {
		return m, errors.New("id is required: the task to move")
	}
	if m.PhaseID, ok, err = obj.Str("phase_id"); err != nil {
		return m, err
	} else if !ok {
		return m, errors.New("phase_id is required: the phase of another plan to move the task to")
	}
	if m.Slug, _, err = obj.Str("slug"); err != nil {
		return m, err
	}
	if !plan.ValidID(m.ID) {
		return m, BadID(m.ID)
	}
	return m, CheckItemSchema(obj, "tasks", "move")
}

// MoveTasks moves each task of moves to its phase, in order, as store's MoveTask does, and returns each original and its
// copy, original first, with what each move did for stderr. An error names its item of in.
func MoveTasks(ctx context.Context, tx *store.Tx, in BulkInput, newID func() string, moves []TaskMove) ([]plan.StoredTask, []string, error) {
	var ids, notes []string
	for i, m := range moves {
		cp, note, err := tx.MoveTask(ctx, newID, m.ID, m.PhaseID, m.Slug)
		if err != nil {
			return nil, nil, in.ItemErr(i, err)
		}
		ids, notes = append(ids, m.ID, cp), append(notes, note)
	}
	tasks := make([]plan.StoredTask, 0, len(ids))
	for _, x := range ids {
		doc, k, err := Task(ctx, tx, x)
		if err != nil {
			return nil, nil, err
		}
		stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
		if err != nil {
			return nil, nil, err
		}
		tasks = append(tasks, Stored(doc.Tasks[k], stamps))
	}
	return tasks, notes, nil
}
