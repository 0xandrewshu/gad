package store

import (
	"context"
	"fmt"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store/db"
)

// 🚫 Blocked is a stored status kept in step with the task's blockers. After each save:
//
//  1. Refusals, unless --force: a task the save created or changed that is 🚫 with no
//     open blocker; a task whose status the save changed to ⬜ or ⌛ while blockers it already had
//     are open.
//  2. Blocking: a blocker the save wrote that is open sets its ⬜ or ⌛ task to 🚫.
//  3. Unblocking, in every plan: a 🚫 task with at least one blocker and none open goes to ⌛ if it
//     has a Work Log entry, else ⬜.
//
// The sync acts on changes, so a status set with --force sticks: it skips the tasks whose status
// the forced save changed, and a 🚫 task with no blockers at all is never unblocked. ⏸️, ✅ and ⏩
// are left alone. Each status it moves is reported through the warn hook (Store.SetWarn) once the
// transaction commits.

// StatusError is a task status that disagrees with the task's blockers. Index is the task's
// place in the saved document.
type StatusError struct {
	Index  int
	TaskID string
	Slug   string
	Msg    string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("tasks[%d] (%s): %s: %s", e.Index, e.TaskID, e.Slug, e.Msg)
}

// InvalidBlockedMsg is the problem with a 🚫 task that has no open blocker.
const InvalidBlockedMsg = "status blocked is invalid: it has no open blocker; add one with gad blockers create, or set another status"

// syncStatuses runs the refusals and the sync after sv saved doc as the plan planID.
func (t *Tx) syncStatuses(ctx context.Context, sv *saver, doc plan.Document, planID string) error {
	q := t.q
	open, err := q.ListOpenBlockersByPlan(ctx, planID)
	if err != nil {
		return err
	}
	openBy := map[string][]db.OpenBlocker{} // task id -> its open blockers
	isOpen := map[string]bool{}             // blocker id -> open
	for _, b := range open {
		openBy[b.TaskID] = append(openBy[b.TaskID], b)
		isOpen[b.ID] = true
	}
	slugOf := map[string]string{} // stored task id -> slug, for this plan
	for _, tk := range doc.Tasks {
		slugOf[sv.taskIDs[tk.ID]] = tk.Slug
	}

	if !t.force {
		for i, tk := range doc.Tasks {
			id := sv.taskIDs[tk.ID]
			if tk.Status == plan.StatusBlocked && sv.touched[id] && len(openBy[id]) == 0 {
				// A 🚫 this save didn't set, on a task that has blockers (all closed now, such as a
				// date that passed), isn't refused: the unblock below moves it.
				_, set := sv.statusFrom[id]
				had, err := q.ListBlockersByTask(ctx, id)
				if err != nil {
					return err
				}
				if set || !sv.existed[id] || len(had) == 0 {
					return &StatusError{i, id, tk.Slug, InvalidBlockedMsg + " (--force saves it anyway)"}
				}
			}
			from, changed := sv.statusFrom[id]
			if !changed || from == string(tk.Status) || (tk.Status != plan.StatusTodo && tk.Status != plan.StatusInProgress) {
				continue
			}
			var had []string
			for _, b := range openBy[id] {
				if !sv.newBlockers[b.ID] {
					d, err := t.describe(ctx, b, slugOf)
					if err != nil {
						return err
					}
					had = append(had, d)
				}
			}
			if len(had) > 0 {
				return &StatusError{i, id, tk.Slug, fmt.Sprintf(
					"status %s while blockers are open: %s; clear them first (gad blockers update with an outcome), or --force",
					tk.Status, strings.Join(had, ", "))}
			}
		}
	}

	forced := func(taskID string) bool { _, ok := sv.statusFrom[taskID]; return t.force && ok }
	touchedPlans := map[string]bool{}

	// Blocking: open blockers this save wrote.
	for _, bid := range sv.wrote {
		if !isOpen[bid] {
			continue
		}
		var b db.OpenBlocker
		for _, ob := range open {
			if ob.ID == bid {
				b = ob
			}
		}
		tk, err := q.GetTaskByID(ctx, b.TaskID)
		if err != nil {
			return err
		}
		from := plan.Status(tk.Status)
		if (from != plan.StatusTodo && from != plan.StatusInProgress) || forced(tk.ID) {
			continue
		}
		if err := q.SetTaskStatus(ctx, db.SetTaskStatusParams{Status: string(plan.StatusBlocked), UpdatedAt: t.now, ID: tk.ID}); err != nil {
			return err
		}
		touchedPlans[tk.PlanID] = true
		d, err := t.describe(ctx, b, slugOf)
		if err != nil {
			return err
		}
		t.warnf("%s: %s → %s: it has an open blocker (%s)", t.name(ctx, tk), from.Symbol(), plan.StatusBlocked.Symbol(), d)
	}

	if err := t.unblock(ctx, forced, touchedPlans); err != nil {
		return err
	}
	if len(touchedPlans) > 0 {
		sv.changed = true
	}
	return t.touch(ctx, touchedPlans)
}

// unblock moves every 🚫 task in every plan that has blockers, none open, to ⌛ if it has a Work
// Log entry, else ⬜, skipping the tasks forced reports. It adds their plans to touched.
func (t *Tx) unblock(ctx context.Context, forced func(string) bool, touched map[string]bool) error {
	q := t.q
	done, err := q.ListTasksToUnblock(ctx)
	if err != nil {
		return err
	}
	for _, tk := range done {
		if forced(tk.ID) {
			continue
		}
		to := plan.StatusTodo
		if logged, err := q.TaskHasLog(ctx, nullID(tk.ID)); err != nil {
			return err
		} else if logged {
			to = plan.StatusInProgress
		}
		if err := q.SetTaskStatus(ctx, db.SetTaskStatusParams{Status: string(to), UpdatedAt: t.now, ID: tk.ID}); err != nil {
			return err
		}
		touched[tk.PlanID] = true
		t.warnf("%s: %s → %s: its blockers have closed", t.name(ctx, tk), plan.StatusBlocked.Symbol(), to.Symbol())
		if err := t.warnApproval(ctx, tk); err != nil {
			return err
		}
	}
	return nil
}

// warnApproval warns about an approval that the user can answer from now on, and that has nothing to look
// at. What it's about was just made, so this is when it can be linked.
func (t *Tx) warnApproval(ctx context.Context, tk db.Task) error {
	if tk.Kind != string(plan.KindDecision) {
		return nil
	}
	doc, err := t.LoadByID(ctx, tk.PlanID)
	if err != nil {
		return err
	}
	for _, d := range doc.Tasks {
		if d.ID == tk.ID {
			if p := mdplan.NothingToApprove(doc, d); p != "" {
				t.warnf("%s: the question %s", t.name(ctx, tk), p)
			}
		}
	}
	return nil
}

func (t *Tx) touch(ctx context.Context, plans map[string]bool) error {
	for id := range plans {
		if err := t.q.TouchPlan(ctx, db.TouchPlanParams{UpdatedAt: t.now, ID: id}); err != nil {
			return err
		}
	}
	return nil
}

// Unblock brings 🚫 statuses up to date in every plan, as a write does after it saves: a
// task whose blockers have all closed (a date passed, a blocking task finished elsewhere) goes
// to ⌛ or ⬜. `tasks next` runs it. It reports whether anything moved.
func (t *Tx) Unblock(ctx context.Context) (bool, error) {
	touched := map[string]bool{}
	if err := t.unblock(ctx, func(string) bool { return false }, touched); err != nil {
		return false, err
	}
	return len(touched) > 0, t.touch(ctx, touched)
}

// describe says what an open blocker waits on: "blocker-1: waits on 2.1", "blocker-2: user:
// Approve the schema", "blocker-4: until 2026-12-04".
func (t *Tx) describe(ctx context.Context, b db.OpenBlocker, slugOf map[string]string) (string, error) {
	switch plan.BlockerKind(b.Kind) {
	case plan.BlockerTask:
		name, ok := slugOf[b.BlockingTaskID.String]
		if !ok {
			var err error
			if name, err = taskRef(ctx, t.q, b.BlockingTaskID.String); err != nil {
				return "", err
			}
		}
		return b.Slug + ": waits on " + name, nil
	case plan.BlockerDate:
		return b.Slug + ": until " + b.NotBefore.String, nil
	case plan.BlockerUser:
		return b.Slug + ": user: " + b.Title, nil
	}
	return b.Slug + ": " + b.Title, nil
}

// name is "<plan-slug>:<task-slug>" for warnings, or the task's ID if the lookup fails.
func (t *Tx) name(ctx context.Context, tk db.Task) string {
	p, err := t.q.GetPlanByID(ctx, tk.PlanID)
	if err != nil {
		return tk.ID
	}
	return plan.TaskRef(p.Slug, tk.Slug)
}

func (t *Tx) warnf(format string, a ...any) { t.warns = append(t.warns, fmt.Sprintf(format, a...)) }

// InvalidBlocked returns the plan's tasks stored as 🚫 with no open blocker, for a read to
// warn about. It changes nothing.
func (t *Tx) InvalidBlocked(ctx context.Context, planID string) ([]string, error) {
	rows, err := t.q.ListBlockedWithoutOpenBlocker(ctx, planID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids, nil
}
