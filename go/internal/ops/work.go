package ops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// `tasks start`, `tasks finish` and `runs start`: the rules for working on a task, said
// by gad when they're needed, so that an agent that never opens a plan's file follows them too. The log of what
// agents start on is in go/internal/store/runs.go.

// StartedTask is what `tasks start` prints (schema/tasks-start.v1.json): all there is on the task, and what to do now.
type StartedTask struct {
	Task      plan.StoredTask       `json:"task"`
	Notes     []plan.StoredNote     `json:"notes"`     // its Task Breakdown text, when that's not in its fields, and what was logged on it
	Artifacts []plan.StoredArtifact `json:"artifacts"` // the files and pages that matter to it
	// WaitedOn are the tasks it waits on, in any plan, without their Task Breakdown fields: their worked_in says where
	// the code it builds on is.
	WaitedOn []WaitedOn `json:"waited_on"`
	// PlanInstructions is the plan's Agent Instructions, as markdown: its own rules for agents. "" when it has none.
	PlanInstructions string   `json:"plan_instructions"`
	Steps            []string `json:"steps"`
}

// instructionsStep is the first step when a plan has Agent Instructions.
const instructionsStep = "Follow this plan's Agent Instructions (plan_instructions). They add to gad's rules and yours, or narrow " +
	"them; they never approve what only the user can decide or do."

// PlanInstructions returns the text of doc's Agent Instructions as plans render shows it: the text right under the
// heading, then each entry, its heading as an H3, in plan order; "" when it has none.
func PlanInstructions(doc plan.Document) string {
	var parts []string
	for _, n := range doc.Notes {
		if n.Kind == plan.NoteSection && mdplan.IsInstructions(n.Title) {
			if text := strings.Trim(n.Body, "\n"); text != "" {
				parts = append(parts, text)
			}
			break // render shows only the first such heading's text as the instructions
		}
	}
	for _, n := range doc.Notes {
		if n.Kind != plan.NoteInstructions {
			continue
		}
		text := strings.Trim(n.Body, "\n")
		if n.Title != "" {
			text = strings.TrimSpace("### " + n.Title + "\n\n" + text)
		}
		if text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// WaitedOn is a task that another waits on, named as "<plan>:<task>".
type WaitedOn struct {
	Ref string `json:"ref"`
	plan.StoredTask
}

// FinishedTask is what `tasks finish` prints (schema/tasks-finish.v1.json).
type FinishedTask struct {
	Task plan.StoredTask `json:"task"`
	Log  plan.StoredNote `json:"log"`
	Next NextUp          `json:"next"`
}

// NextUp is what `tasks next` picks, without what it passed over.
type NextUp struct {
	Task     *plan.StoredTask    `json:"task"` // without its Task Breakdown fields: start prints those
	Question *plan.StoredBlocker `json:"question"`
}

// TaskStartInput names the task `gad tasks start` puts in progress.
type TaskStartInput struct {
	ID       string
	TakeOver bool // start it though another session hasn't finished it
}

// StartTask puts a task in progress, as StartRun does, and returns all there is on it and what to do.
func StartTask(ctx context.Context, tx *store.Tx, _ Deps, in TaskStartInput) (StartedTask, error) {
	id, err := startTask(ctx, tx, in.ID, in.TakeOver)
	if err != nil {
		return StartedTask{}, err
	}
	doc, i, err := Task(ctx, tx, id)
	if err != nil {
		return StartedTask{}, err
	}
	return taskBrief(ctx, tx, doc, doc.Tasks[i])
}

// taskBrief is what StartTask returns about t, of doc.
func taskBrief(ctx context.Context, tx *store.Tx, doc plan.Document, t plan.Task) (StartedTask, error) {
	stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
	if err != nil {
		return StartedTask{}, err
	}
	noteStamps, err := tx.NoteStamps(ctx, doc.Plan.ID)
	if err != nil {
		return StartedTask{}, err
	}
	artifacts, err := StoredArtifacts(ctx, tx, doc)
	if err != nil {
		return StartedTask{}, err
	}
	ref := doc.Plan.Slug + ":" + t.Slug
	out := StartedTask{
		Task: Stored(t, stamps), Notes: []plan.StoredNote{},
		Artifacts: slices.DeleteFunc(artifacts, func(a plan.StoredArtifact) bool { return !slices.Contains(a.TaskIDs, t.ID) }),
		Steps: []string{
			"Do what the design says. When the work turns out otherwise, correct the task's text: gad tasks get " + ref + " --markdown, then send it to gad tasks update.",
			"When only the user can decide or do something, file it (gad blockers create --help), and go on with what doesn't need it.",
			"Check the work as the verification says. Without one, choose a check that would fail if the work were wrong.",
			"Commit your changes.",
			"gad tasks finish " + ref + ` --log "what changed, how you checked it, and what the next agent has to know"`,
		},
	}
	if out.PlanInstructions = PlanInstructions(doc); out.PlanInstructions != "" {
		out.Steps = append([]string{instructionsStep}, out.Steps...)
	}
	for _, n := range doc.Notes {
		if string(n.TaskID) == t.ID && n.Body != "" {
			out.Notes = append(out.Notes, StoredNote(n, noteStamps))
		}
	}
	out.WaitedOn, err = waitedOnBy(ctx, tx, doc, t.ID, stamps)
	return out, err
}

// waitedOnBy returns the tasks that a task waits on, in the order of its blockers.
func waitedOnBy(ctx context.Context, tx *store.Tx, doc plan.Document, taskID string, stamps map[string]store.Stamps) ([]WaitedOn, error) {
	out := []WaitedOn{}
	for _, b := range doc.Blockers {
		if string(b.TaskID) != taskID || b.Kind != plan.BlockerTask || b.BlockingTaskID == "" {
			continue
		}
		on, i, err := Task(ctx, tx, string(b.BlockingTaskID))
		if IsNotFound(err) {
			continue // a task in a plan that's gone
		} else if err != nil {
			return nil, err
		}
		st := stamps
		if on.Plan.ID != doc.Plan.ID {
			if st, err = tx.TaskStamps(ctx, on.Plan.ID); err != nil {
				return nil, err
			}
		}
		out = append(out, WaitedOn{Ref: on.Plan.Slug + ":" + on.Tasks[i].Slug, StoredTask: Stored(WithoutFields(on.Tasks[i]), st)})
	}
	return out, nil
}

// RunStartInput names the task, or the question that the user sent back, that `gad runs start` starts on.
type RunStartInput struct {
	ID       string
	TakeOver bool // start on it though another session hasn't finished it
}

// StartRun logs that this session starts on a task or on a question that was sent back, unless another one has and
// hasn't finished, and returns the log's row: nil in a dry run with no session. It puts a task in progress.
func StartRun(ctx context.Context, tx *store.Tx, _ Deps, in RunStartInput) (*store.Run, error) {
	start := startTask
	if _, err := tx.BlockerPlanID(ctx, in.ID); err == nil {
		start = startQuestion
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	id, err := start(ctx, tx, in.ID, in.TakeOver)
	if err != nil {
		return nil, err
	}
	all, err := tx.Runs(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(r store.Run) bool { return r.RowID == id })
	if i < 0 {
		return nil, nil
	}
	return &all[i], nil
}

func startTask(ctx context.Context, tx *store.Tx, id string, takeOver bool) (string, error) {
	doc, i, err := Task(ctx, tx, id)
	if IsNotFound(err) {
		return "", notFound("no task or question %s", id)
	}
	if err != nil {
		return "", err
	}
	t := &doc.Tasks[i]
	name := doc.Plan.Slug + ":" + t.Slug
	if err := refusePaused(doc.Plan); err != nil {
		return "", err
	}
	switch {
	case !t.Kind.InTaskList():
		return "", fmt.Errorf("%s is a to-do: make it a task first (gad tasks update %s, with a phase_id and kind task)", name, name)
	case t.Status == plan.StatusCompleted || t.Status == plan.StatusSkipped || t.Status == plan.StatusPaused:
		return "", fmt.Errorf(`%s is %s. To work on it, put it back first: gad tasks update %s '{"status": "todo"}'`, name, t.Status, name)
	}
	if err := LogStart(ctx, tx, store.RunTask, t.ID, doc.Plan, t.Slug, takeOver); err != nil {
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
	if doc, i, err = Task(ctx, tx, id); err != nil {
		return "", err
	}
	if doc.Tasks[i].Status != plan.StatusInProgress {
		return "", fmt.Errorf("%s can't start yet: it's blocked. See gad blockers list %s --open", name, doc.Plan.Slug)
	}
	return id, nil
}

// refusePaused refuses to start a task on a paused plan: the user set it aside, so its agents stop rather than retry,
// and only the user resumes it. A task already in progress may still be finished, and its questions are still worked
// on (gad runs start), since pausing only hides the plan.
func refusePaused(p plan.Plan) error {
	if p.Status != plan.PlanPaused {
		return nil
	}
	return fmt.Errorf(`plan %s is paused, so no work on it starts: stop here, and don't retry. It goes on once the user resumes it (gad plans update %s '{"status": "active"}')`, p.Slug, p.Slug)
}

func startQuestion(ctx context.Context, tx *store.Tx, id string, takeOver bool) (string, error) {
	planID, err := tx.BlockerPlanID(ctx, id)
	if err != nil {
		return "", err
	}
	doc, err := LoadPlan(ctx, tx, planID)
	if err != nil {
		return "", err
	}
	b := doc.Blockers[slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == id })]
	stamps, err := tx.BlockerStamps(ctx, planID)
	if err != nil {
		return "", err
	}
	if !b.Replied() || stamps[id].Status != store.StatusReview {
		return "", fmt.Errorf("%s:%s isn't something to start on: an agent works on a question only when the user's reply to it is in review", doc.Plan.Slug, b.Slug)
	}
	return id, LogStart(ctx, tx, store.RunQuestion, id, doc.Plan, b.Slug, takeOver)
}

// LogStart is tx.StartRun, with the name of what was refused in its error.
func LogStart(ctx context.Context, tx *store.Tx, entity, id string, p plan.Plan, slug string, takeOver bool) error {
	err := tx.StartRun(ctx, entity, id, p, takeOver)
	var taken *store.TakenError
	if errors.As(err, &taken) {
		return fmt.Errorf("%s:%s: %w", p.Slug, slug, err)
	}
	return err
}

// StartPushed logs the tasks that a pushed file newly has in progress. One that another session has is only warned
// about: the file has other edits too. base is the plan the file was made from, and saved the merged one.
func StartPushed(ctx context.Context, tx *store.Tx, file, base, saved plan.Document) error {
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
		err := LogStart(ctx, tx, store.RunTask, t.ID, saved.Plan, t.Slug, false)
		var taken *store.TakenError
		if errors.As(err, &taken) {
			tx.Warn("%v", err)
		} else if err != nil {
			return err
		}
	}
	return nil
}

// StoredArtifacts returns a loaded plan's artifacts as stored, in label order.
func StoredArtifacts(ctx context.Context, tx *store.Tx, doc plan.Document) ([]plan.StoredArtifact, error) {
	stamps, err := tx.ArtifactStamps(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	out := make([]plan.StoredArtifact, len(doc.Artifacts))
	for i, a := range doc.Artifacts {
		out[i] = plan.StoredArtifact{Artifact: a, CreatedAt: stamps[a.ID].CreatedAt, UpdatedAt: stamps[a.ID].UpdatedAt, LabelText: a.Label()}
	}
	return out, nil
}

// StoredNote pairs a note with its row's timestamps.
func StoredNote(n plan.Note, stamps map[string]store.Stamps) plan.StoredNote {
	st := stamps[n.ID]
	return plan.StoredNote{Note: n, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt}
}

// RunsListInput picks the log entries `gad runs list` prints.
type RunsListInput struct {
	PlanID     string   // only this plan's; "" for those of Repos
	Repos      []string // with no PlanID: only those of these repos; none for every repo
	Unfinished bool     // only the last start on each thing that isn't finished
}

// ListRuns returns the log of what agents started on, newest first.
func ListRuns(ctx context.Context, tx *store.Tx, _ Deps, in RunsListInput) ([]store.Run, error) {
	if in.PlanID != "" {
		if _, err := LoadPlan(ctx, tx, in.PlanID); err != nil {
			return nil, err
		}
	}
	all, err := tx.Runs(ctx)
	if err != nil {
		return nil, err
	}
	out := []store.Run{}
	for _, r := range all {
		if in.Unfinished && !r.Unfinished || in.PlanID != "" && (r.PlanID == nil || *r.PlanID != in.PlanID) || in.PlanID == "" && !store.InRepo(r.Repo, in.Repos) {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// TaskFinishInput is the task `gad tasks finish` completes, and its Work Log entry.
type TaskFinishInput struct {
	ID       string
	Log      string // the entry: bullets as they are, other text as one bullet with the date
	TakeOver bool   // finish it though another session started it and hasn't finished
}

// TaskFinishOutput is what `tasks finish` prints, and what it says about the next task.
type TaskFinishOutput struct {
	Finished FinishedTask
	Say      string
}

// FinishTask completes a task with its Work Log entry, and picks the next one.
func FinishTask(ctx context.Context, tx *store.Tx, d Deps, in TaskFinishInput) (TaskFinishOutput, error) {
	finished, say, err := finishTask(ctx, tx, d, in.ID, in.Log, in.TakeOver)
	return TaskFinishOutput{Finished: finished, Say: say}, err
}

// finishTask returns what's printed, and what to say about the next task.
func finishTask(ctx context.Context, tx *store.Tx, d Deps, id, log string, takeOver bool) (out FinishedTask, say string, err error) {
	doc, i, err := Task(ctx, tx, id)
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
	if err := LogStart(ctx, tx, store.RunTask, t.ID, doc.Plan, t.Slug, takeOver); err != nil {
		return out, "", err
	}
	t.Status = plan.StatusCompleted
	if _, err := tx.SaveByID(ctx, doc); err != nil {
		return out, "", err
	}
	if doc, err = LoadPlan(ctx, tx, doc.Plan.ID); err != nil {
		return out, "", err
	}
	number := doc.Tasks[slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.ID == id })].Slug
	src, line := mdplan.RenderAdding(doc, "Work Log", "### Task "+number+"\n\n"+logEntry(log, d.today()), d.ids())
	m, err := MergeSpliced(ctx, tx, d, src, line, doc, doc)
	if err != nil {
		return out, "", fmt.Errorf("--log: %w", err)
	}
	noteStamps, err := tx.NoteStamps(ctx, doc.Plan.ID)
	if err != nil {
		return out, "", err
	}
	added := slices.DeleteFunc(ChangedNotes(doc, m.Saved, noteStamps), func(n plan.StoredNote) bool { return n.Kind == plan.NoteSection })
	if len(added) != 1 || string(added[0].TaskID) != id {
		return out, "", errors.New("--log: the text has headings, which start other entries. Use bullets")
	}
	out.Log = added[0]

	if _, err := tx.Unblock(ctx); err != nil {
		return out, "", err
	}
	if doc, i, err = Task(ctx, tx, id); err != nil {
		return out, "", err
	}
	stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
	if err != nil {
		return out, "", err
	}
	out.Task = Stored(WithoutFields(doc.Tasks[i]), stamps)
	if doc.Plan.Status == plan.PlanPaused { // nothing next: tasks start would refuse it
		return out, fmt.Sprintf("%s is paused: stop here, and don't start another task. It goes on once the user resumes it", doc.Plan.Slug), nil
	}
	n, err := Pick(ctx, tx, doc)
	if err != nil {
		return out, "", err
	}
	out.Next.Question = n.Question
	switch {
	case n.Task != nil:
		n.Task.Task = WithoutFields(n.Task.Task)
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

// logEntry is the text of a Work Log entry: bullets as they're given, and other text as one with the date.
func logEntry(text, day string) string {
	if strings.HasPrefix(text, "- ") || strings.HasPrefix(text, "* ") {
		return text
	}
	return "- " + day + ": " + strings.ReplaceAll(strings.ReplaceAll(text, "\n", "\n  "), "\n  \n", "\n\n")
}

// TaskWorkInput names the finished task whose work `gad tasks check` looks for.
type TaskWorkInput struct {
	ID string
}

// TaskWork is where a finished task's work was done, for the client to look for in its checkout.
type TaskWork struct {
	Ref      string // <plan>:<task>
	WorkedIn *plan.WorkedIn
}

// TaskWorkedIn returns where a finished task's work was done: the database's part of `tasks check`.
func TaskWorkedIn(ctx context.Context, tx *store.Tx, _ Deps, in TaskWorkInput) (TaskWork, error) {
	doc, i, err := Task(ctx, tx, in.ID)
	if err != nil {
		return TaskWork{}, err
	}
	t := doc.Tasks[i]
	out := TaskWork{Ref: doc.Plan.Slug + ":" + t.Slug}
	if t.Status != plan.StatusCompleted {
		return out, fmt.Errorf("%s is %s, not completed: only a finished task's code can reach main", out.Ref, t.Status)
	}
	stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
	out.WorkedIn = stamps[t.ID].WorkedIn
	return out, err
}
