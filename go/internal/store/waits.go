package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Waits: what a question or an action for
// the user holds up, and what it waits on itself. A row is added or deleted, never changed, and is known by its two
// ends, so a document's wait with another ID is the stored one if both ends are the same.

// refuseHeld refuses to delete an open blocker that something still waits on.
func (sv *saver) refuseHeld(ctx context.Context, b docBlocker, r refRows, keptTasks map[string]bool) error {
	waits, err := sv.q.ListWaitsOnBlocker(ctx, b.blockerID)
	if err != nil {
		return err
	}
	var held []string
	for _, w := range waits {
		id := w.TaskID.String + w.WaitingBlockerID.String
		if w.PlanID == b.PlanID && !keptTasks[id] && !r.blockerMatch.claimed[id] {
			continue // goes in this save too
		}
		name, err := refName(ctx, sv.q, id)
		if err != nil {
			return err
		}
		held = append(held, name)
	}
	if len(held) == 0 {
		return nil
	}
	verb := "waits"
	if len(held) > 1 {
		verb = "wait"
	}
	return fmt.Errorf("blocker %s can't be deleted: %s %s on it; resolve it with an outcome, or first save it holding up nothing",
		b.Slug, strings.Join(held, ", "), verb)
}

// refuseHeldElsewhere refuses to delete a plan with an open question or action that another plan still waits on, unless
// that plan goes with it.
func (t *Tx) refuseHeldElsewhere(ctx context.Context, doc plan.Document, going []string) error {
	for _, b := range doc.Blockers {
		if !b.Kind.OnUser() || b.ResolvedAt != nil {
			continue
		}
		waits, err := t.q.ListWaitsOnBlocker(ctx, b.ID)
		if err != nil {
			return err
		}
		for _, w := range waits {
			if slices.Contains(going, w.PlanID) {
				continue
			}
			name, err := refName(ctx, t.q, w.TaskID.String+w.WaitingBlockerID.String)
			if err != nil {
				return err
			}
			return fmt.Errorf("plan %s can't be deleted: %s waits on its blocker %s; resolve that with an outcome first", doc.Plan.Slug, name, b.Slug)
		}
	}
	return nil
}

// nextNumber is the next number of the plan's questions and actions, B1, B2 and so on: one more than the highest it
// has had, counting deleted ones (from the history) and the document's own.
func (sv *saver) nextNumber(ctx context.Context, planID string, blockers []plan.Blocker) (string, error) {
	slugs, err := sv.q.ListBlockerSlugsEver(ctx, planID)
	if err != nil {
		return "", err
	}
	for _, b := range blockers {
		slugs = append(slugs, b.Slug)
	}
	highest := 0
	for _, s := range slugs {
		if plan.ValidBlockerNumber(s) {
			if n, err := strconv.Atoi(s[1:]); err == nil {
				highest = max(highest, n)
			}
		}
	}
	return fmt.Sprintf("B%d", highest+1), nil
}

// saveWaits makes the plan's stored waits match the document's, after its tasks and blockers are saved.
func (sv *saver) saveWaits(ctx context.Context, planID string, waits []plan.Wait, r refRows, taskID map[string]string) error {
	type row struct{ id, task, waiting, on string }
	key := func(x row) [3]string { return [3]string{x.task, x.waiting, x.on} }
	var rows []row
	want := map[[3]string]bool{}
	for _, w := range waits {
		x := row{id: w.ID, task: taskID[string(w.TaskID)]}
		if w.BlockerID != "" {
			x.waiting = r.blockerMatch.storedID(string(w.BlockerID))
		}
		on, err := sv.waitTarget(ctx, planID, w, r, taskID)
		if err != nil {
			return err
		}
		x.on = on
		if !want[key(x)] {
			want[key(x)] = true
			rows = append(rows, x)
		}
	}
	// A question's wait on something outside gad, such as a task that was deleted, can't be in the document, so the
	// question would stay hidden behind it: it goes.
	for _, id := range r.unshown {
		if err := sv.q.DeleteBlockerWait(ctx, id); err != nil {
			return err
		}
		sv.changed = true
	}
	have := map[[3]string]bool{}
	for _, w := range r.waits {
		x := row{id: w.ID, task: w.TaskID.String, waiting: w.BlockerID.String, on: w.blockerID}
		if have[key(x)] = true; !want[key(x)] {
			if x.task != "" && r.keptTasks[x.task] {
				if err := sv.tx.keepWaits(ctx, x.on); err != nil {
					return err
				}
			}
			if err := sv.q.DeleteBlockerWait(ctx, w.ID); err != nil {
				return err
			}
			sv.changed = true
		}
	}
	for _, x := range rows {
		if have[key(x)] {
			continue
		}
		if err := sv.insertWait(ctx, x.id, planID, x.task, x.waiting, x.on); err != nil {
			return fmt.Errorf("wait %s: %w", x.id, err)
		}
		if x.task != "" {
			sv.noteWrote(x.on, x.task, true)
		}
	}
	// What nothing waits on any more: a task's blocker, or an external one.
	return sv.q.DeleteUnwaitedBlockers(ctx, planID)
}

// waitOnBlockers turns each blocker of kind task whose target is a question or an action of another plan into a wait.
// That's how a file says it that was written when questions were tasks.
func waitOnBlockers(ctx context.Context, q *db.Queries, doc *plan.Document) error {
	var kept []plan.Blocker
	var waits []plan.Wait
	for _, b := range doc.Blockers {
		on, err := blockerTarget(ctx, q, b)
		if err != nil {
			return err
		}
		if on.ID == "" || !plan.BlockerKind(on.Kind).OnUser() {
			kept = append(kept, b)
			continue
		}
		if b.ResolvedAt != nil && !on.ResolvedAt.Valid {
			continue // it was resolved by hand, and a wait has no state of its own
		}
		waits = append(waits, plan.Wait{ID: b.ID, PlanID: b.PlanID, TaskID: b.TaskID, BlockingBlockerID: plan.NullID(on.ID)})
	}
	if len(kept) < len(doc.Blockers) {
		doc.Blockers, doc.Waits = kept, append(slices.Clone(doc.Waits), waits...)
	}
	return nil
}

// blockerTarget is the stored blocker that b, of kind task, names as a task; none when it names a task, or nothing
// that's stored.
func blockerTarget(ctx context.Context, q *db.Queries, b plan.Blocker) (on db.Blocker, err error) {
	switch {
	case b.Kind != plan.BlockerTask:
		return on, nil
	case b.BlockingTaskID != "":
		on, err = q.GetBlockerByID(ctx, string(b.BlockingTaskID))
	case b.BlockingTaskRef != nil:
		ps, slug, _ := plan.SplitTaskRef(*b.BlockingTaskRef)
		on, err = q.GetBlockerBySlug(ctx, db.GetBlockerBySlugParams{PlanSlug: ps, BlockerSlug: slug})
	}
	if errors.Is(err, sql.ErrNoRows) {
		return db.Blocker{}, nil
	}
	return on, err
}

// waitTarget is the ID of the blocker that w waits on: a question or an action of this document (by its incoming ID),
// or a stored one in any plan, by ID or, from markdown, by name; or for a task, the plan's blocker for that task.
func (sv *saver) waitTarget(ctx context.Context, planID string, w plan.Wait, r refRows, taskID map[string]string) (string, error) {
	switch {
	case w.BlockingTaskID != "":
		id, _, err := sv.taskTarget(ctx, string(w.BlockingTaskID), planID, taskID)
		if err != nil {
			return "", fmt.Errorf("wait %s: blocking_task_id %w", w.ID, err)
		}
		return sv.watchedBlocker(ctx, planID, id)
	case w.BlockingBlockerID != "":
		id := r.blockerMatch.storedID(string(w.BlockingBlockerID))
		b, err := sv.q.GetBlockerByID(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("wait %s: blocking_blocker_id %s is not a stored blocker", w.ID, id)
		} else if err != nil {
			return "", err
		}
		if !onUser(b.Kind) || !b.PlanID.Valid {
			return "", fmt.Errorf("wait %s: blocking_blocker_id %s is a %s blocker; only a plan's question or action can be waited on", w.ID, id, b.Kind)
		}
		return id, nil
	default:
		ps, slug, _ := plan.SplitTaskRef(*w.BlockingRef)
		b, err := sv.q.GetBlockerBySlug(ctx, db.GetBlockerBySlugParams{PlanSlug: ps, BlockerSlug: slug})
		if err == nil && onUser(b.Kind) {
			return b.ID, nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		t, err := sv.q.GetTaskBySlug(ctx, db.GetTaskBySlugParams{PlanSlug: ps, TaskSlug: slug})
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("a wait on %s: it isn't stored", *w.BlockingRef)
		} else if err != nil {
			return "", err
		}
		return sv.watchedBlocker(ctx, planID, t.ID)
	}
}

// fillWaits sets the read-only fields of waits on something in another plan (plan.Wait.BlockingRef).
func fillWaits(ctx context.Context, q *db.Queries, d *plan.Document) error {
	own := map[string]bool{}
	for _, t := range d.Tasks {
		own[t.ID] = true
	}
	for _, b := range d.Blockers {
		own[b.ID] = true
	}
	for i := range d.Waits {
		w := &d.Waits[i]
		if w.On() == "" || own[w.On()] {
			continue
		}
		ref, err := refName(ctx, q, w.On())
		if errors.Is(err, sql.ErrNoRows) {
			continue
		} else if err != nil {
			return err
		}
		open := false
		if w.BlockingTaskID != "" {
			t, err := q.GetTaskByID(ctx, w.On())
			if err != nil {
				return err
			}
			open = t.Status != string(plan.StatusCompleted) && t.Status != string(plan.StatusSkipped)
		} else {
			b, err := q.GetBlockerByID(ctx, w.On())
			if err != nil {
				return err
			}
			open = !b.ResolvedAt.Valid
			kind := plan.BlockerKind(b.Kind)
			w.BlockingKind = &kind
		}
		w.BlockingRef, w.BlockingOpen = &ref, &open
	}
	return nil
}

// refName names a stored task or blocker "<plan-slug>:<slug>".
func refName(ctx context.Context, q *db.Queries, id string) (string, error) {
	ref, err := taskRef(ctx, q, id)
	if !errors.Is(err, sql.ErrNoRows) {
		return ref, err
	}
	b, err := q.GetBlockerByID(ctx, id)
	if err != nil {
		return "", err
	}
	p, err := q.GetPlanByID(ctx, b.PlanID.String)
	return plan.TaskRef(p.Slug, b.Slug), err
}

// waitsOn lists what a stored task or blocker waits on: tasks, and blockers that aren't resolved (those don't wait).
func (sv *saver) waitsOn(ctx context.Context, id string) ([]string, error) {
	byTask, err := sv.q.ListWaitsByTask(ctx, id)
	if err != nil {
		return nil, err
	}
	byBlocker, err := sv.q.ListWaitsByBlocker(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, w := range append(byTask, byBlocker...) {
		b, err := sv.q.GetBlockerByID(ctx, w.BlockerID)
		if err != nil {
			return nil, err
		}
		switch {
		case b.WatchedTaskID.Valid:
			out = append(out, b.WatchedTaskID.String)
		case !b.ResolvedAt.Valid:
			out = append(out, b.ID)
		}
	}
	return out, nil
}

// checkLoops refuses a wait of this plan that closes a loop through another plan, of tasks, questions and actions.
// (Validate already refused loops within the document.) It runs after everything is saved, so it reads every plan's
// waits as they will be.
func (sv *saver) checkLoops(ctx context.Context, planID string) error {
	blockers, waits, err := loadDocRows(ctx, sv.q, planID)
	if err != nil {
		return err
	}
	own := map[string]bool{}
	for _, b := range blockers {
		if onUser(b.Kind) {
			own[b.ID] = true
		}
	}
	var starts []string // what waits on something in another plan
	start := func(id, on string) error {
		if own[on] || slices.Contains(starts, id) {
			return nil
		}
		t, err := sv.q.GetTaskByID(ctx, on)
		if errors.Is(err, sql.ErrNoRows) || err == nil && t.PlanID != planID {
			starts = append(starts, id)
			return nil
		}
		return err
	}
	for _, b := range blockers {
		if b.BlockingTaskID.Valid && !b.ResolvedAt.Valid {
			if err := start(b.TaskID.String, b.BlockingTaskID.String); err != nil {
				return err
			}
		}
	}
	for _, w := range waits {
		if i := slices.IndexFunc(blockers, func(b docBlocker) bool { return b.ID == w.BlockerID.String }); i >= 0 && blockers[i].ResolvedAt.Valid {
			continue
		}
		if err := start(w.Waiting(), w.On()); err != nil {
			return err
		}
	}
	for _, from := range starts {
		seen := map[string]bool{}
		path := []string{from}
		var find func(id string) (bool, error)
		find = func(id string) (bool, error) {
			next, err := sv.waitsOn(ctx, id)
			if err != nil {
				return false, err
			}
			for _, n := range next {
				if n != from && seen[n] {
					continue
				}
				seen[n] = true
				path = append(path, n)
				if n == from {
					return true, nil
				}
				if ok, err := find(n); ok || err != nil {
					return ok, err
				}
				path = path[:len(path)-1]
			}
			return false, nil
		}
		found, err := find(from)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		names := make([]string, len(path))
		for i, id := range path {
			if names[i], err = refName(ctx, sv.q, id); err != nil {
				return err
			}
		}
		return fmt.Errorf("a blocker would close a loop: %s", strings.Join(names, " → "))
	}
	return nil
}
