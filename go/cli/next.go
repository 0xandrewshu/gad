package cli

import (
	"context"
	"errors"
	"io"
	"slices"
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
// pick the next task"): the first ⌛ task, else the first ⬜ by priority, in Task List order. A
// question that the user sent back comes before a ⬜ task. It passes over ⏸️ and 🚫 tasks, any task with an open
// blocker, and what another session started and hasn't finished (runs.go), and lists them. It's a write: it first brings 🚫 statuses up to date in every plan, and says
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
				if n.Task != nil || n.Question != nil || len(n.Skipped) > 0 {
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
			for _, id := range append(slices.Clone(b.Holds), string(b.TaskID)) {
				openBy[id] = append(openBy[id], b)
			}
		}
	}
	if err := openElsewhere(ctx, tx, doc, openBy); err != nil {
		return plan.NextTask{}, err
	}
	if err := flagSkippedBlockers(ctx, tx, doc, blockers); err != nil {
		return plan.NextTask{}, err
	}

	runs, err := tx.UnfinishedRuns(ctx, doc.Plan.ID)
	if err != nil {
		return plan.NextTask{}, err
	}
	others := func(id string) *plan.OthersRun { // another session's start on it, if that isn't finished
		u, ok := runs[id]
		if !ok || !tx.OthersRun(u) {
			return nil
		}
		return &plan.OthersRun{
			Session: u.Session, Directory: u.Directory, Branch: u.Branch, StartedAt: u.StartedAt, LastWriteAt: u.LastWrite,
		}
	}

	var out plan.NextTask
	var pick *plan.Task
	taken := false
	for i := range doc.Tasks {
		t := &doc.Tasks[i]
		if !t.Kind.InTaskList() {
			continue
		}
		switch {
		case t.Status == plan.StatusPaused:
			out.Skipped = append(out.Skipped, plan.SkippedTask{Task: stored(withoutFields(*t), stamps), Reason: "paused", Blockers: openBy[t.ID]})
		case t.Status == plan.StatusBlocked || (len(openBy[t.ID]) > 0 && (t.Status == plan.StatusTodo || t.Status == plan.StatusInProgress)):
			if len(openBy[t.ID]) == 0 {
				tx.Warn("%s %s: %s", doc.Plan.Slug, t.Slug, store.InvalidBlockedMsg)
			}
			out.Skipped = append(out.Skipped, plan.SkippedTask{Task: stored(withoutFields(*t), stamps), Reason: "blocked", Blockers: openBy[t.ID]})
		case t.Status == plan.StatusInProgress && others(t.ID) != nil:
			taken = true
			out.Skipped = append(out.Skipped, plan.SkippedTask{Task: stored(withoutFields(*t), stamps), Reason: "started", Run: others(t.ID)})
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
	// Also one that waits on something: only its answer needs that.
	sentBack := func(b plan.StoredBlocker) bool {
		if !b.SentBack() {
			return false
		}
		u := others(b.ID)
		if u != nil {
			taken = true
			tx.Warn("%s %s: the user sent this question back, and another agent started on it at %s, so it's passed over", doc.Plan.Slug, b.Slug, u.StartedAt)
		}
		return u == nil
	}
	if i := slices.IndexFunc(blockers, sentBack); i >= 0 && (pick == nil || pick.Status != plan.StatusInProgress) {
		out.Question = &blockers[i]
		tx.Warn("%s %s: the user sent this question back, and its outcome says why. Rewrite its body so that it answers them, "+
			"or make the changes they ask for, then set its outcome to null, which asks it again. Don't answer it yourself. "+
			"First say that you start on it, so that no other agent does: gad runs start %s:%s", doc.Plan.Slug, blockers[i].Slug, doc.Plan.Slug, blockers[i].Slug)
		return out, nil
	}
	if pick != nil {
		st := stored(*pick, stamps)
		out.Task = &st
	} else if taken {
		tx.Warn("%s: other agents have started on all that's left to do, and haven't finished. If the last start was over %d minutes ago, ask the user if you should take one over.",
			doc.Plan.Slug, int(store.RunRecent.Minutes()))
	}
	return out, nil
}

// openElsewhere adds the open questions and actions of other plans that hold up doc's tasks.
func openElsewhere(ctx context.Context, tx *store.Tx, doc plan.Document, openBy map[string][]plan.StoredBlocker) error {
	for _, w := range doc.Waits {
		if w.TaskID == "" || w.BlockingOpen == nil || !*w.BlockingOpen {
			continue
		}
		pid, err := tx.BlockerPlanID(ctx, w.On())
		if err != nil {
			return err
		}
		other, err := txPlan(ctx, tx, pid)
		if err != nil {
			return err
		}
		bs, err := storedBlockers(ctx, tx, other)
		if err != nil {
			return err
		}
		for _, b := range bs {
			if b.ID == w.On() {
				openBy[string(w.TaskID)] = append(openBy[string(w.TaskID)], b)
			}
		}
	}
	return nil
}

// flagSkippedBlockers warns about task blockers that no longer hold their task only because the
// task they wait on was ⏩ skipped: the work it stood for may not have happened.
func flagSkippedBlockers(ctx context.Context, tx *store.Tx, doc plan.Document, blockers []plan.StoredBlocker) error {
	others := map[string]*plan.Document{}
	for _, b := range blockers {
		if b.Kind != plan.BlockerTask || b.ResolvedAt != nil || b.BlockingTaskID == "" {
			continue
		}
		held, ok := findTask(doc, string(b.TaskID))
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
