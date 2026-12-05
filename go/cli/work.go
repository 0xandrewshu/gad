package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"gad/internal/gitrepo"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// `tasks start` and `tasks finish`: the rules for working on a task, said by gad when they're
// needed, so that an agent that never opens a plan's file follows them too.

// startedTask is what `tasks start` prints (schema/tasks-start.v1.json): all there is on the task, and what to do now.
type startedTask struct {
	Task      plan.StoredTask       `json:"task"`
	Notes     []plan.StoredNote     `json:"notes"`     // its Task Breakdown text, when that's not in its fields, and what was logged on it
	Artifacts []plan.StoredArtifact `json:"artifacts"` // the files and pages that matter to it
	// WaitedOn are the tasks it waits on, in any plan, without their Task Breakdown fields: their worked_in says where
	// the code it builds on is.
	WaitedOn []waitedOn `json:"waited_on"`
	Steps    []string   `json:"steps"`
}

// waitedOn is a task that another waits on, named as "<plan>:<task>".
type waitedOn struct {
	Ref string `json:"ref"`
	plan.StoredTask
}

// finishedTask is what `tasks finish` prints (schema/tasks-finish.v1.json).
type finishedTask struct {
	Task plan.StoredTask `json:"task"`
	Log  plan.StoredNote `json:"log"`
	Next nextUp          `json:"next"`
}

// nextUp is what `tasks next` picks, without what it passed over.
type nextUp struct {
	Task     *plan.StoredTask    `json:"task"` // without its Task Breakdown fields: start prints those
	Question *plan.StoredBlocker `json:"question"`
}

// runStartTask puts a task in progress, as `runs start` does, and prints what to do.
func runStartTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks start")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	takeOver := takeOverFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "tasks start: want one <task>, such as 2026-12-01-demo:1.2")
	}
	if code := notQuestion(env, pos[0]); code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "task", pos[0], "to see it: gad tasks get "+pos[0],
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			id, err := startTask(ctx, tx, pos[0], *takeOver)
			if err != nil {
				return nil, err
			}
			doc, i, err := txTask(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			out, err := taskBrief(ctx, tx, doc, doc.Tasks[i])
			return encodeIndented(out), err
		})
}

// notQuestion refuses a question or an action (p:B1), which isn't started and finished as a task.
func notQuestion(env Env, ref string) int {
	if _, slug, _ := strings.Cut(ref, ":"); plan.ValidBlockerNumber(slug) {
		return fail(env, "%s isn't a task. For a question that the user sent back: gad runs start %s", ref, ref)
	}
	return ExitOK
}

func taskBrief(ctx context.Context, tx *store.Tx, doc plan.Document, t plan.Task) (startedTask, error) {
	stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
	if err != nil {
		return startedTask{}, err
	}
	noteStamps, err := tx.NoteStamps(ctx, doc.Plan.ID)
	if err != nil {
		return startedTask{}, err
	}
	artifacts, err := storedArtifacts(ctx, tx, doc)
	if err != nil {
		return startedTask{}, err
	}
	ref := doc.Plan.Slug + ":" + t.Slug
	out := startedTask{
		Task: stored(t, stamps), Notes: []plan.StoredNote{},
		Artifacts: slices.DeleteFunc(artifacts, func(a plan.StoredArtifact) bool { return !slices.Contains(a.TaskIDs, t.ID) }),
		Steps: []string{
			"Do what the design says. When the work turns out otherwise, correct the task's text: gad tasks get " + ref + " --markdown, then send it to gad tasks update.",
			"When only the user can decide or do something, file it (gad blockers create --help), and go on with what doesn't need it.",
			"Check the work as the verification says. Without one, choose a check that would fail if the work were wrong.",
			"Commit your changes.",
			"gad tasks finish " + ref + ` --log "what changed, how you checked it, and what the next agent has to know"`,
		},
	}
	for _, n := range doc.Notes {
		if string(n.TaskID) == t.ID && n.Body != "" {
			out.Notes = append(out.Notes, storedNote(n, noteStamps))
		}
	}
	out.WaitedOn, err = waitedOnBy(ctx, tx, doc, t.ID, stamps)
	return out, err
}

// waitedOnBy returns the tasks that a task waits on, in the order of its blockers.
func waitedOnBy(ctx context.Context, tx *store.Tx, doc plan.Document, taskID string, stamps map[string]store.Stamps) ([]waitedOn, error) {
	out := []waitedOn{}
	for _, b := range doc.Blockers {
		if string(b.TaskID) != taskID || b.Kind != plan.BlockerTask || b.BlockingTaskID == "" {
			continue
		}
		on, i, err := txTask(ctx, tx, string(b.BlockingTaskID))
		if err != nil {
			continue // a task in a plan that's gone
		}
		st := stamps
		if on.Plan.ID != doc.Plan.ID {
			if st, err = tx.TaskStamps(ctx, on.Plan.ID); err != nil {
				return nil, err
			}
		}
		out = append(out, waitedOn{Ref: on.Plan.Slug + ":" + on.Tasks[i].Slug, StoredTask: stored(withoutFields(on.Tasks[i]), st)})
	}
	return out, nil
}

// runFinishTask completes a task with its Work Log entry, and prints the next one.
func runFinishTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks finish")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	takeOver := takeOverFlag(fs)
	log := fs.String("log", "", "the Work Log entry: what changed, and how it was checked; - reads it from stdin")
	commit := fs.String("commit", "", "the commit that has the work, when it isn't the one checked out")
	noCode := fs.Bool("no-code", false, "the work isn't in this repo's code")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "tasks finish: want one <task>, such as 2026-12-01-demo:1.2")
	}
	if *noCode && flagSet(fs, "commit") {
		return usageError(env, "tasks finish: give --commit or --no-code, not both")
	}
	if code := notQuestion(env, pos[0]); code != ExitOK {
		return code
	}
	text := *log
	if text == "-" {
		data, err := io.ReadAll(env.Stdin)
		if err != nil {
			return fail(env, "%v", err)
		}
		text = string(data)
	}
	if text = strings.TrimSpace(text); text == "" {
		return usageError(env, `tasks finish: needs --log "…", the task's Work Log entry: what changed, how you checked it, and what the next agent has to know`)
	}
	if err := env.setWorkCommit(*commit, flagSet(fs, "commit"), *noCode); err != nil {
		return fail(env, "%v", err)
	}
	var after string
	code = refsCommand(env, *dbPath, *dryRun, "task", pos[0], "to see it: gad tasks get "+pos[0],
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			out, say, err := finishTask(ctx, tx, env, pos[0], text, *takeOver)
			after = say
			return encodeIndented(out), err
		})
	if code == ExitOK {
		fmt.Fprintln(env.Stderr, after) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return code
}

// setWorkCommit makes the command's change name the commit that has the work: the one checked out, the one given, or with
// noCode none. With uncommitted changes the one checked out is from before the work, so that's refused.
func (env Env) setWorkCommit(rev string, given, noCode bool) error {
	r := env.repoAt(".")
	commit := r.Commit
	switch {
	case given && r.Worktree == "":
		return errors.New("--commit: this isn't a git repo")
	case given:
		if commit = gitrepo.Commit(r.Worktree, rev); commit == "" {
			return fmt.Errorf("--commit: there's no commit %q in this repo", rev)
		}
	case noCode:
		commit = ""
	case r.Worktree != "":
		if files := gitrepo.Uncommitted(r.Worktree); len(files) > 0 {
			return fmt.Errorf("%s has uncommitted changes (%s), so the commit that has the work isn't there yet. Commit them, and run this again. "+
				"If they aren't this task's, name the commit that has its work (--commit HEAD, or a hash). If the task has no code, use --no-code",
				tildeHome(r.Worktree, env.Getenv("HOME")), someOf(files, 3))
		}
	}
	if env.change != nil && env.change.Place != nil {
		place := env.change.Place
		env.change.Place = func() store.Place { p := place(); p.Commit = commit; return p }
	}
	return nil
}

// someOf names the first n of items, and says how many more there are.
func someOf(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:n], ", "), len(items)-n)
}

// finishTask returns what's printed, and what to say about the next task.
func finishTask(ctx context.Context, tx *store.Tx, env Env, id, log string, takeOver bool) (out finishedTask, say string, err error) {
	doc, i, err := txTask(ctx, tx, id)
	if err != nil {
		return out, "", err
	}
	t := &doc.Tasks[i]
	id = t.ID // the stored ID from here on, whatever the caller named it by
	name := doc.Plan.Slug + ":" + t.Slug
	switch {
	case !t.Kind.InTaskList():
		return out, "", fmt.Errorf(`%s is a to-do. To mark it done: gad tasks update %s '{"status": "completed"}'`, name, name)
	case t.Status == plan.StatusCompleted:
		return out, "", fmt.Errorf("%s is completed already. To add to its Work Log: gad notes create --help", name)
	case t.Status == plan.StatusSkipped || t.Status == plan.StatusPaused:
		return out, "", fmt.Errorf(`%s is %s. If the work is done after all, put it back first: gad tasks update %s '{"status": "todo"}'`, name, t.Status, name)
	case t.Status == plan.StatusBlocked:
		return out, "", fmt.Errorf("%s is blocked, so it can't be finished. See gad blockers list %s --open", name, doc.Plan.Slug)
	}
	// Also for one that was never started: the log then says who did it.
	if err := startRun(ctx, tx, store.RunTask, t.ID, doc.Plan, t.Slug, takeOver); err != nil {
		return out, "", err
	}
	t.Status = plan.StatusCompleted
	if _, err := tx.SaveByID(ctx, doc); err != nil {
		return out, "", err
	}
	if doc, err = txPlan(ctx, tx, doc.Plan.ID); err != nil {
		return out, "", err
	}
	number := doc.Tasks[slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.ID == id })].Slug
	src, line := mdplan.RenderAdding(doc, "Work Log", "### Task "+number+"\n\n"+logEntry(log, env.today()), env.newID)
	m, err := mergeSpliced(ctx, tx, env, src, line, doc, doc)
	if err != nil {
		return out, "", fmt.Errorf("--log: %w", err)
	}
	noteStamps, err := tx.NoteStamps(ctx, doc.Plan.ID)
	if err != nil {
		return out, "", err
	}
	added := slices.DeleteFunc(changedNotes(doc, m.saved, noteStamps), func(n plan.StoredNote) bool { return n.Kind == plan.NoteSection })
	if len(added) != 1 || string(added[0].TaskID) != id {
		return out, "", errors.New("--log: the text has headings, which start other entries. Use bullets")
	}
	out.Log = added[0]

	if _, err := tx.Unblock(ctx); err != nil {
		return out, "", err
	}
	if doc, i, err = txTask(ctx, tx, id); err != nil {
		return out, "", err
	}
	stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
	if err != nil {
		return out, "", err
	}
	out.Task = stored(withoutFields(doc.Tasks[i]), stamps)
	n, err := nextTask(ctx, tx, doc)
	if err != nil {
		return out, "", err
	}
	out.Next.Question = n.Question
	switch {
	case n.Task != nil:
		n.Task.Task = withoutFields(n.Task.Task)
		out.Next.Task = n.Task
		say = fmt.Sprintf("next: gad tasks start %s:%s (%s)", doc.Plan.Slug, n.Task.Slug, n.Task.Title)
	case n.Question != nil: // nextTask says what to do
		say = fmt.Sprintf("next: the question %s:%s, which the user sent back", doc.Plan.Slug, n.Question.Slug)
	case len(n.Skipped) > 0:
		say = fmt.Sprintf("%s has nothing ready to work on. What's left, and what holds it: gad tasks next %s", doc.Plan.Slug, doc.Plan.Slug)
	default:
		say = fmt.Sprintf("%s has no tasks left to do. Tell the user, who decides if the plan is completed", doc.Plan.Slug)
	}
	return out, say, nil
}

// today is the day as a Work Log entry has it.
func (env Env) today() string {
	now := time.Now
	if env.Now != nil {
		now = env.Now
	}
	return now().Format("2006-01-02")
}

// logEntry is the text of a Work Log entry: bullets as they're given, and other text as one with the date.
func logEntry(text, day string) string {
	if strings.HasPrefix(text, "- ") || strings.HasPrefix(text, "* ") {
		return text
	}
	return "- " + day + ": " + strings.ReplaceAll(strings.ReplaceAll(text, "\n", "\n  "), "\n  \n", "\n\n")
}
