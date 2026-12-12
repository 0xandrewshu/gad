package store

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store/db"
)

// 🚫 Blocked is a stored status kept in step with the task's blockers. After each save:
//
//  1. Refusals, unless --force: a 🚫 task the save touched that has no open blocker, when
//     it has no blockers at all, or the save set it to 🚫 in an active plan; a task whose status the
//     save changed to ⬜ or ⌛ while blockers it already had are open.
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
	open, err := q.ListOpenBlockersOfTasks(ctx, planID)
	if err != nil {
		return err
	}
	// A question or an action of this plan can also hold up tasks of other plans.
	own, err := q.ListOpenBlockersByPlan(ctx, planID)
	if err != nil {
		return err
	}
	for _, b := range own {
		if b.TaskID.Valid && !slices.ContainsFunc(open, func(o db.OpenBlocker) bool { return o.ID == b.ID && o.TaskID == b.TaskID }) {
			open = append(open, b)
		}
	}
	openBy := map[string][]db.OpenBlocker{} // task id -> its open blockers
	for _, b := range open {
		openBy[b.TaskID.String] = append(openBy[b.TaskID.String], b)
	}
	slugOf := map[string]string{} // stored task id -> slug, for this plan
	for _, tk := range doc.Tasks {
		slugOf[sv.taskIDs[tk.ID]] = tk.Slug
	}
	// A task's wait on a task that the document resolves by hand is deleted (a wait has no state of its own), so the
	// task may have no blocker left to show it waited: the document is the evidence.
	ended := map[string]bool{} // stored task id
	for _, b := range doc.Blockers {
		if id := sv.taskIDs[string(b.TaskID)]; b.Kind == plan.BlockerTask && b.ResolvedAt != nil && id != "" {
			ended[id] = true
		}
	}

	// A completed or archived plan is a record nobody works on: what its tasks wait on can close after
	// the plan does (a task in another plan finishes). So a 🚫 there that has blockers, all closed, isn't
	// refused, even when this save sets it, such as loading an archived plan into a new database: the
	// unblock below moves it. The status is the stored one, since a plan's file doesn't say it.
	stored, err := q.GetPlanByID(ctx, planID)
	if err != nil {
		return err
	}
	closed := plan.PlanStatus(stored.Status).Closed()
	if !t.force {
		for i, tk := range doc.Tasks {
			id := sv.taskIDs[tk.ID]
			if tk.Status == plan.StatusBlocked && sv.touched[id] && len(openBy[id]) == 0 {
				// A 🚫 this save didn't set, on a task that has blockers (all closed now, such as a
				// date that passed), isn't refused: the unblock below moves it. That goes for a new
				// task too, such as one from a closed plan's file whose blocker in another plan was
				// met since: a lost database is rebuilt from those files. One with no blockers at all
				// always is.
				_, set := sv.statusFrom[id]
				had, err := q.ListBlockersByTask(ctx, id)
				if err != nil {
					return err
				}
				if len(had) == 0 && !ended[id] || (set && !closed) {
					return &StatusError{i, id, tk.Slug, InvalidBlockedMsg + " (--force saves it anyway)"}
				}
			}
			from, changed := sv.statusFrom[id]
			// Skipping a task lets go of the questions and actions that hold it up: the user's to decide once they've
			// written on one.
			if changed && from != string(tk.Status) && tk.Status == plan.StatusSkipped {
				for _, b := range openBy[id] {
					if !onUser(b.Kind) {
						continue
					}
					if ok, err := t.mayLetGo(ctx, b.PlanID.String, b.ID, b.Outcome.String); err != nil {
						return err
					} else if !ok {
						return &StatusError{i, id, tk.Slug, fmt.Sprintf("status skipped while %s holds it up: %s", b.Slug, theirsToDecide)}
					}
				}
			}
			if !changed || from == string(tk.Status) || (tk.Status != plan.StatusTodo && tk.Status != plan.StatusInProgress) {
				continue
			}
			var had []string
			for _, b := range openBy[id] {
				if !sv.newBlockers[b.ID] && !sv.newBlockers[b.ID+"/"+id] {
					d, err := t.describe(ctx, b, slugOf)
					if err != nil {
						return err
					}
					had = append(had, d)
				}
			}
			if len(had) > 0 {
				return &StatusError{i, id, tk.Slug, fmt.Sprintf(
					"status %s while blockers are open: %s; resolve them first (gad blockers update with an outcome), or --force",
					tk.Status, strings.Join(had, ", "))}
			}
		}
	}

	forced := func(taskID string) bool { _, ok := sv.statusFrom[taskID]; return t.force && ok }
	touchedPlans := map[string]bool{}

	// Blocking: open blockers this save wrote.
	for _, b := range open {
		if !slices.Contains(sv.wrote, b.ID) && !slices.Contains(sv.wrote, b.ID+"/"+b.TaskID.String) {
			continue
		}
		tk, err := q.GetTaskByID(ctx, b.TaskID.String)
		if err != nil {
			return err
		}
		from := plan.Status(tk.Status)
		if (from != plan.StatusTodo && from != plan.StatusInProgress) || forced(tk.ID) {
			continue
		}
		// A question that's opened again doesn't stop a task that has started: the page warns that its agent isn't told.
		if b.Kind == string(plan.BlockerQuestion) && from == plan.StatusInProgress && !sv.newBlockers[b.ID] && !sv.newBlockers[b.ID+"/"+tk.ID] {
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
	for id := range ended {
		if forced(id) || len(openBy[id]) > 0 {
			continue
		}
		tk, err := q.GetTaskByID(ctx, id)
		if err != nil {
			return err
		}
		if plan.Status(tk.Status) != plan.StatusBlocked {
			continue
		}
		if err := t.unblockTask(ctx, tk, touchedPlans); err != nil {
			return err
		}
	}
	for id, from := range sv.statusFrom {
		if !plan.Status(from).Done() {
			if err := t.warnApprovals(ctx, id); err != nil {
				return err
			}
		}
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
		if err := t.unblockTask(ctx, tk, touched); err != nil {
			return err
		}
	}
	return nil
}

// unblockTask moves a 🚫 task whose blockers have closed to ⌛ if it has a Work Log entry, else ⬜, and adds its plan
// to touched.
func (t *Tx) unblockTask(ctx context.Context, tk db.Task, touched map[string]bool) error {
	to := plan.StatusTodo
	if logged, err := t.q.TaskHasLog(ctx, nullID(tk.ID)); err != nil {
		return err
	} else if logged {
		to = plan.StatusInProgress
	}
	if err := t.q.SetTaskStatus(ctx, db.SetTaskStatusParams{Status: string(to), UpdatedAt: t.now, ID: tk.ID}); err != nil {
		return err
	}
	touched[tk.PlanID] = true
	t.warnf("%s: %s → %s: its blockers have closed", t.name(ctx, tk), plan.StatusBlocked.Symbol(), to.Symbol())
	return nil
}

// warnApprovals warns about an approval that waited on task id, that the user can answer from now on, and that has
// nothing to look at. What it's about was just made, so this is when it can be linked.
func (t *Tx) warnApprovals(ctx context.Context, id string) error {
	tk, err := t.q.GetTaskByID(ctx, id)
	if err != nil || !plan.Status(tk.Status).Done() {
		return err
	}
	waits, err := t.q.ListWaitsOnTask(ctx, id)
	if err != nil {
		return err
	}
	for _, w := range waits {
		doc, err := t.LoadByID(ctx, w.PlanID)
		if err != nil {
			return err
		}
		for _, b := range doc.Blockers {
			if b.ID == w.WaitingBlockerID.String {
				if p := mdplan.NothingToApprove(doc, b); p != "" {
					t.warnf("%s: the question %s", plan.TaskRef(doc.Plan.Slug, b.Slug), p)
				}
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

// describe says what an open blocker waits on: "waits on 2.1", "B2: user: Approve the schema",
// "external_1.2_1: vendor quota".
func (t *Tx) describe(ctx context.Context, b db.OpenBlocker, slugOf map[string]string) (string, error) {
	switch plan.BlockerKind(b.Kind) {
	case plan.BlockerTask:
		name, ok := slugOf[b.WatchedTaskID.String]
		if !ok {
			var err error
			if name, err = taskRef(ctx, t.q, b.WatchedTaskID.String); err != nil {
				return "", err
			}
		}
		return "waits on " + name, nil // its slug, task_<name>, says no more
	case plan.BlockerQuestion, plan.BlockerAction:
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
