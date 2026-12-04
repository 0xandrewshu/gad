package cli

import (
	"context"
	"errors"
	"io"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

var priorityRank = map[plan.Priority]int{plan.PriorityHigh: 0, plan.PriorityMedium: 1, plan.PriorityLow: 2}

// runNextTask prints the task to work on next under the plan's rule (the plan template's "How to
// pick the next task"): the first ⌛ task, else the first ⬜ by priority, in Task List order. It
// passes over ⏸️ and 🚫 tasks, any task with an open blocker, and decisions, unless the user sent one back, and lists them with their open
// blockers. It's a write: it first brings 🚫 statuses up to date in every plan, and says
// so on stderr. A blocker satisfied only because its task was ⏩ skipped is flagged.
func runNextTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks next")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	planStatus := planStatusFlag(fs)
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "tasks next: want at most one <plan-id>")
	}
	if !validPlanStatus(*planStatus) {
		return usageError(env, "tasks next: --plan-status %q: want %s or all", *planStatus, joinStatuses())
	}
	if len(pos) == 0 {
		return runNextAll(env, *dbPath, *dryRun, *planStatus, env.repoNames(*allRepos))
	}
	if flagSet(fs, "plan-status") {
		return usageError(env, "tasks next: --plan-status is for picking across plans; drop it, or the <plan-id>")
	}
	if *allRepos {
		return usageError(env, "tasks next: --all-repos is for picking across plans; drop it, or the <plan-id>")
	}
	return refsCommand(env, *dbPath, *dryRun, "plan", pos[0], "to see the result: gad tasks next "+pos[0],
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			if _, err := tx.Unblock(ctx); err != nil {
				return nil, err
			}
			doc, err := txPlan(ctx, tx, pos[0])
			if err != nil {
				return nil, err
			}
			n, err := nextTask(ctx, tx, doc)
			if err != nil {
				return nil, err
			}
			return func(w io.Writer) error { return plan.EncodeNextTask(w, n) }, nil
		})
}

// runNextAll is `tasks next` with no <plan-id>: one pick per plan of repos with status planStatus (active
// by default), in `plans list` order, not one pick across them, since priority ranks tasks only
// within a plan. A plan with nothing picked and nothing passed over
// is left out. No database yet means no plans.
func runNextAll(env Env, dbPath string, dryRun bool, planStatus string, repos []string) int {
	if st, err := openExisting(env, dbPath); errors.Is(err, errNoDB) {
		return output(env, func(w io.Writer) error { return plan.EncodeNextAll(w, plan.NextAll{}) })
	} else if err != nil {
		return fail(env, "%v", err)
	} else {
		st.Close() //nolint:errcheck // only checked that it exists
	}
	return refsCommand(env, dbPath, dryRun, "database", dbPath, "to see the result: gad tasks next",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			if _, err := tx.Unblock(ctx); err != nil {
				return nil, err
			}
			docs, err := txPlans(ctx, tx, nil, planStatus, repos)
			if err != nil {
				return nil, err
			}
			var all plan.NextAll
			for _, doc := range docs {
				n, err := nextTask(ctx, tx, doc)
				if err != nil {
					return nil, err
				}
				if n.Task != nil || len(n.Skipped) > 0 {
					all.Plans = append(all.Plans, plan.PlanNext{PlanID: doc.Plan.ID, Slug: doc.Plan.Slug, NextTask: n})
				}
			}
			return func(w io.Writer) error { return plan.EncodeNextAll(w, all) }, nil
		})
}

func nextTask(ctx context.Context, tx *store.Tx, doc plan.Document) (plan.NextTask, error) {
	stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
	if err != nil {
		return plan.NextTask{}, err
	}
	blockers, err := storedBlockers(ctx, tx, doc)
	if err != nil {
		return plan.NextTask{}, err
	}
	openBy := map[string][]plan.StoredBlocker{}
	for _, b := range blockers {
		if b.Open {
			openBy[b.TaskID] = append(openBy[b.TaskID], b)
		}
	}
	if err := flagSkippedBlockers(ctx, tx, doc, blockers); err != nil {
		return plan.NextTask{}, err
	}

	var out plan.NextTask
	var pick *plan.Task
	for i := range doc.Tasks {
		t := &doc.Tasks[i]
		if !t.Kind.InTaskList() {
			continue
		}
		switch {
		case t.SentBack() && t.Status != plan.StatusInProgress: // also while it waits: only its answer needs what it waits on
			if pick == nil || (pick.Status != plan.StatusInProgress && priorityRank[t.Priority] < priorityRank[pick.Priority]) {
				pick = t
			}
		case t.Status == plan.StatusPaused:
			out.Skipped = append(out.Skipped, plan.SkippedTask{Task: stored(withoutFields(*t), stamps), Reason: "paused", Blockers: openBy[t.ID]})
		case t.Status == plan.StatusBlocked || (len(openBy[t.ID]) > 0 && (t.Status == plan.StatusTodo || t.Status == plan.StatusInProgress)):
			if len(openBy[t.ID]) == 0 {
				tx.Warn("%s %s: %s", doc.Plan.Slug, t.Slug, store.InvalidBlockedMsg)
			}
			out.Skipped = append(out.Skipped, plan.SkippedTask{Task: stored(withoutFields(*t), stamps), Reason: "blocked", Blockers: openBy[t.ID]})
		case t.Kind == plan.KindDecision && !t.SentBack() && (t.Status == plan.StatusTodo || t.Status == plan.StatusInProgress):
			out.Skipped = append(out.Skipped, plan.SkippedTask{Task: stored(withoutFields(*t), stamps), Reason: "decision", Blockers: openBy[t.ID]})
		case t.Status == plan.StatusInProgress:
			if pick == nil || pick.Status != plan.StatusInProgress {
				pick = t
			}
		case t.Status == plan.StatusTodo:
			if pick == nil || (pick.Status != plan.StatusInProgress && priorityRank[t.Priority] < priorityRank[pick.Priority]) {
				pick = t
			}
		}
	}
	if pick != nil {
		if pick.SentBack() {
			tx.Warn("%s %s: the user sent this question back, and its comments say why. Rewrite its design so that it answers them, "+
				"or make the changes they ask for, then empty its comments, which asks it again. Don't answer it yourself.", doc.Plan.Slug, pick.Slug)
			if pick.Status != plan.StatusTodo && pick.Status != plan.StatusInProgress {
				tx.Warn("%s %s: it still waits on something else, so leave its status as it is (%s)", doc.Plan.Slug, pick.Slug, pick.Status.Symbol())
			}
		}
		st := stored(*pick, stamps)
		out.Task = &st
	}
	return out, nil
}

// flagSkippedBlockers warns about task blockers that no longer hold their task only because the
// task they wait on was ⏩ skipped: the work it stood for may not have happened.
func flagSkippedBlockers(ctx context.Context, tx *store.Tx, doc plan.Document, blockers []plan.StoredBlocker) error {
	others := map[string]*plan.Document{}
	for _, b := range blockers {
		if b.Kind != plan.BlockerTask || b.ClearedAt != nil || b.BlockingTaskID == "" {
			continue
		}
		held, ok := findTask(doc, b.TaskID)
		if !ok || held.Status == plan.StatusCompleted || held.Status == plan.StatusSkipped {
			continue
		}
		on, ok := findTask(doc, string(b.BlockingTaskID))
		name := ""
		if ok {
			name = on.Slug
		} else {
			pid, err := tx.TaskPlanID(ctx, string(b.BlockingTaskID))
			if err != nil {
				continue
			}
			od, ok := others[pid]
			if !ok {
				d, err := txPlan(ctx, tx, pid)
				if err != nil {
					return err
				}
				od, others[pid] = &d, &d
			}
			if on, ok = findTask(*od, string(b.BlockingTaskID)); !ok {
				continue
			}
			name = od.Plan.Slug + " " + on.Slug
		}
		if on.Status == plan.StatusSkipped {
			tx.Warn("%s %s: %s waits on %s, which was skipped (⏩), so it no longer holds %s; check the work it stood for",
				doc.Plan.Slug, held.Slug, b.Slug, strings.TrimSpace(name), held.Slug)
		}
	}
	return nil
}

func findTask(d plan.Document, id string) (plan.Task, bool) {
	for _, t := range d.Tasks {
		if t.ID == id {
			return t, true
		}
	}
	return plan.Task{}, false
}

// withoutFields returns t without its Task Breakdown fields: next prints them for the task it
// picks, and leaves them out of the tasks it passed over, as tasks list does.
func withoutFields(t plan.Task) plan.Task {
	t.Design, t.RelevantFiles, t.Unknowns, t.Verification = nil, nil, nil, nil
	return t
}
