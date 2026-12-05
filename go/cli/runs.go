package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// The log of what agents start on. Its rules are in
// go/internal/store/runs.go.

// takeOverFlag adds --take-over to a command that starts on something.
func takeOverFlag(fs *flag.FlagSet) *bool {
	return fs.Bool("take-over", false, "start on it though another session hasn't finished it; only when the user said so")
}

// runStartRun logs that this session starts on a task or on a question that was sent back, unless another one has and
// hasn't finished. It puts a task in progress.
func runStartRun(env Env, args []string) int {
	fs := newFlagSet(env, "gad runs start")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	takeOver := takeOverFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "runs start: want one <task> or <question>, such as 2026-12-01-demo:1.2")
	}
	ref := pos[0]
	return refsCommand(env, *dbPath, *dryRun, "task or question", ref, "to see it: gad runs list",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			start := startTask
			if _, err := tx.BlockerPlanID(ctx, ref); err == nil {
				start = startQuestion
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			id, err := start(ctx, tx, ref, *takeOver)
			if err != nil {
				return nil, err
			}
			all, err := tx.Runs(ctx)
			if err != nil {
				return nil, err
			}
			i := slices.IndexFunc(all, func(r store.Run) bool { return r.RowID == id })
			if i < 0 { // a dry run with no session
				return encodeIndented(map[string]any{"run": nil}), nil
			}
			return encodeIndented(map[string]any{"run": all[i]}), nil
		})
}

func startTask(ctx context.Context, tx *store.Tx, id string, takeOver bool) (string, error) {
	doc, i, err := txTask(ctx, tx, id)
	if err != nil {
		if strings.HasPrefix(err.Error(), "task not found") {
			return "", fmt.Errorf("no task or question %s", id)
		}
		return "", err
	}
	t := &doc.Tasks[i]
	name := doc.Plan.Slug + ":" + t.Slug
	switch {
	case !t.Kind.InTaskList():
		return "", fmt.Errorf("%s is a to-do: make it a task first (gad tasks update %s, with a phase_id and kind task)", name, name)
	case t.Status == plan.StatusCompleted || t.Status == plan.StatusSkipped || t.Status == plan.StatusPaused:
		return "", fmt.Errorf(`%s is %s. To work on it, put it back first: gad tasks update %s '{"status": "todo"}'`, name, t.Status, name)
	}
	if err := startRun(ctx, tx, store.RunTask, t.ID, doc.Plan, t.Slug, takeOver); err != nil {
		return "", err
	}
	if t.Status == plan.StatusInProgress {
		return t.ID, nil
	}
	t.Status = plan.StatusInProgress
	_, err = tx.SaveByID(ctx, doc)
	var se *store.StatusError
	if errors.As(err, &se) {
		return "", fmt.Errorf("%s can't start yet: %s", name, se.Msg)
	}
	if err != nil {
		return "", err
	}
	if doc, i, err = txTask(ctx, tx, id); err != nil {
		return "", err
	}
	if doc.Tasks[i].Status != plan.StatusInProgress {
		return "", fmt.Errorf("%s can't start yet: it's blocked. See gad blockers list %s --open", name, doc.Plan.Slug)
	}
	return id, nil
}

func startQuestion(ctx context.Context, tx *store.Tx, id string, takeOver bool) (string, error) {
	planID, err := tx.BlockerPlanID(ctx, id)
	if err != nil {
		return "", err
	}
	doc, err := txPlan(ctx, tx, planID)
	if err != nil {
		return "", err
	}
	b := doc.Blockers[slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == id })]
	if !b.SentBack() {
		return "", fmt.Errorf("%s:%s isn't something to start on: an agent works on a question only when the user sent it back", doc.Plan.Slug, b.Slug)
	}
	return id, startRun(ctx, tx, store.RunQuestion, id, doc.Plan, b.Slug, takeOver)
}

// startRun is tx.StartRun, with the name of what was refused in its error.
func startRun(ctx context.Context, tx *store.Tx, entity, id string, p plan.Plan, slug string, takeOver bool) error {
	err := tx.StartRun(ctx, entity, id, p, takeOver)
	var taken *store.TakenError
	if errors.As(err, &taken) {
		return fmt.Errorf("%s:%s: %w", p.Slug, slug, err)
	}
	return err
}

// startPushed logs the tasks that a pushed file newly has in progress. One that another session has is only warned
// about: the file has other edits too. base is the plan the file was made from, and saved the merged one.
func startPushed(ctx context.Context, tx *store.Tx, file, base, saved plan.Document) error {
	inProgress := func(d plan.Document) map[string]bool {
		out := map[string]bool{}
		for _, t := range d.Tasks {
			out[t.ID] = t.Status == plan.StatusInProgress
		}
		return out
	}
	was, is := inProgress(base), inProgress(saved)
	for _, t := range file.Tasks {
		if t.Status != plan.StatusInProgress || was[t.ID] || !is[t.ID] {
			continue
		}
		err := startRun(ctx, tx, store.RunTask, t.ID, saved.Plan, t.Slug, false)
		var taken *store.TakenError
		if errors.As(err, &taken) {
			tx.Warn("%v", err)
		} else if err != nil {
			return err
		}
	}
	return nil
}

// runListRuns prints the log, newest first: a plan's, or that of every plan of the repo.
func runListRuns(env Env, args []string) int {
	fs := newFlagSet(env, "gad runs list")
	dbPath := dbFlag(env, fs)
	unfinished := fs.Bool("unfinished", false, "only the last start on each thing that isn't finished")
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "runs list: want at most one <plan-id>")
	}
	var all []store.Run
	st, err := openExisting(env, *dbPath)
	switch {
	case errors.Is(err, errNoDB) && len(pos) == 0: // no database yet means no runs
	case errors.Is(err, errNoDB):
		return fail(env, "plan not found: %s (no database at %s)", pos[0], *dbPath)
	case err != nil:
		return fail(env, "%v", err)
	default:
		defer st.Close() //nolint:errcheck // read-only
		ctx := context.Background()
		err = st.View(ctx, func(tx *store.Tx) error {
			if len(pos) == 1 {
				if _, err := txPlan(ctx, tx, pos[0]); err != nil {
					return err
				}
			}
			var err error
			all, err = tx.Runs(ctx)
			return err
		})
		if err != nil {
			return fail(env, "%v", err)
		}
	}
	repos := env.repoNames(*allRepos)
	out := []store.Run{}
	for _, r := range all {
		if *unfinished && !r.Unfinished || len(pos) == 1 && (r.PlanID == nil || *r.PlanID != pos[0]) || len(pos) == 0 && !store.InRepo(r.Repo, repos) {
			continue
		}
		out = append(out, r)
	}
	return output(env, encodeIndented(map[string]any{"runs": out}))
}
