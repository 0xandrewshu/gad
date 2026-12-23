package ops_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The operations are run here straight against a store, as a server would; the CLI's tests check
// what each command prints.

const (
	basicPlan = "00000000-0000-7000-8000-000000000001"
	basicTask = "00000000-0000-7000-8000-000000000004" // 1.2, in progress
	missingID = "00000000-0000-7000-8000-0000000000ff"
)

// basic returns a store in memory holding testdata/plans/basic.json.
func basic(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	st, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() }) //nolint:errcheck // in memory: nothing to lose
	data, err := os.ReadFile("../../testdata/plans/basic.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := plan.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Save(ctx, doc); err != nil {
		t.Fatal(err)
	}
	return st
}

// view runs op on in, in a read transaction.
func view[I, O any](t *testing.T, st *store.Store, d ops.Deps, op func(context.Context, *store.Tx, ops.Deps, I) (O, error), in I) (O, error) {
	t.Helper()
	ctx := context.Background()
	var out O
	err := st.View(ctx, func(tx *store.Tx) (err error) {
		out, err = op(ctx, tx, d, in)
		return err
	})
	return out, err
}

func TestGetPlan(t *testing.T) {
	st := basic(t)
	doc, err := view(t, st, ops.Deps{}, ops.GetPlan, ops.PlanGetInput{ID: basicPlan})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Plan.Slug != "basic" || len(doc.Tasks) == 0 {
		t.Errorf("got plan %q with %d tasks; want basic, with its tasks", doc.Plan.Slug, len(doc.Tasks))
	}

	_, err = view(t, st, ops.Deps{}, ops.GetPlan, ops.PlanGetInput{ID: missingID})
	if !errors.Is(err, ops.ErrNotFound) || err.Error() != "plan not found: "+missingID {
		t.Errorf("missing plan: %v; want ErrNotFound, plan not found: %s", err, missingID)
	}
	_, err = view(t, st, ops.Deps{}, ops.GetPlan, ops.PlanGetInput{ID: basicPlan, AsOf: missingID})
	if !errors.Is(err, ops.ErrNotFound) {
		t.Errorf("as of a missing change: %v; want ErrNotFound", err)
	}
}

func TestGetTasks(t *testing.T) {
	st := basic(t)
	out, err := view(t, st, ops.Deps{}, ops.GetTasks, ops.TasksGetInput{IDs: []string{basicTask}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Tasks) != 1 || out.Tasks[0].Slug != "1.2" || out.Tasks[0].CreatedAt == "" || out.Markdown != nil {
		t.Errorf("got %+v; want task 1.2 with its timestamps, and no markdown", out)
	}

	out, err = view(t, st, ops.Deps{}, ops.GetTasks, ops.TasksGetInput{IDs: []string{basicTask}, Markdown: true})
	if err != nil {
		t.Fatal(err)
	}
	if out.Tasks != nil || !bytes.Contains(out.Markdown, []byte("Review it")) {
		t.Errorf("markdown: got tasks %v and %q; want only markdown, with the task's title", out.Tasks, out.Markdown)
	}

	_, err = view(t, st, ops.Deps{}, ops.GetTasks, ops.TasksGetInput{IDs: []string{basicTask, missingID}})
	if !ops.IsNotFound(err) || err.Error() != "task not found: "+missingID {
		t.Errorf("missing task: %v; want task not found: %s", err, missingID)
	}
}

// update runs op on in, in a read-write transaction.
func update[I, O any](t *testing.T, st *store.Store, d ops.Deps, op func(context.Context, *store.Tx, ops.Deps, I) (O, error), in I) (O, error) {
	t.Helper()
	ctx := context.Background()
	var out O
	err := st.Update(ctx, func(tx *store.Tx) (err error) {
		out, err = op(ctx, tx, d, in)
		return err
	})
	return out, err
}

func TestListTasks(t *testing.T) {
	st := basic(t)
	all, err := view(t, st, ops.Deps{}, ops.ListTasks, ops.TasksListInput{PlanID: basicPlan})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Tasks) < 2 || all.Tasks[0].Slug != "1.1" {
		t.Fatalf("got %d tasks, first %+v; want the Task List from 1.1", len(all.Tasks), all.Tasks)
	}
	for _, tk := range all.Tasks {
		if tk.Design != nil || tk.Verification != nil {
			t.Errorf("%s: has its Task Breakdown fields without Fields", tk.Slug)
		}
	}
	ready, err := view(t, st, ops.Deps{}, ops.ListTasks, ops.TasksListInput{PlanID: basicPlan, Ready: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range ready.Tasks {
		if tk.Status != plan.StatusTodo && tk.Status != plan.StatusInProgress {
			t.Errorf("Ready: got %s, %s", tk.Slug, tk.Status)
		}
	}
	if len(ready.Tasks) == 0 || len(ready.Tasks) >= len(all.Tasks) {
		t.Errorf("Ready: got %d of %d tasks; want some, not all", len(ready.Tasks), len(all.Tasks))
	}
	across, err := view(t, st, ops.Deps{}, ops.ListTasks, ops.TasksListInput{PlanStatus: "all"})
	if err != nil || len(across.Tasks) != len(all.Tasks) {
		t.Errorf("across plans: got %d tasks, %v; want the one plan's %d", len(across.Tasks), err, len(all.Tasks))
	}

	_, err = view(t, st, ops.Deps{}, ops.ListTasks, ops.TasksListInput{PlanID: basicPlan, Phase: missingID})
	if !errors.Is(err, ops.ErrNotFound) {
		t.Errorf("missing phase: %v; want ErrNotFound", err)
	}
	_, err = view(t, st, ops.Deps{}, ops.ListTasks, ops.TasksListInput{PlanStatus: "all", Phase: missingID})
	if !errors.Is(err, ops.ErrUsage) {
		t.Errorf("phase with no plan: %v; want ErrUsage", err)
	}
}

func TestNext(t *testing.T) {
	st := basic(t)
	n, err := update(t, st, ops.Deps{}, ops.Next, ops.NextInput{PlanID: basicPlan})
	if err != nil {
		t.Fatal(err)
	}
	if n.Task == nil || n.Task.ID != basicTask {
		t.Errorf("got %+v; want the ⌛ task 1.2", n.Task)
	}
	all, err := update(t, st, ops.Deps{}, ops.NextAll, ops.NextAllInput{PlanStatus: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Plans) != 1 || all.Plans[0].Task == nil || all.Plans[0].Task.ID != basicTask {
		t.Errorf("across plans: got %+v; want basic's 1.2", all.Plans)
	}
	if _, err := update(t, st, ops.Deps{}, ops.Next, ops.NextInput{PlanID: missingID}); !ops.IsNotFound(err) {
		t.Errorf("missing plan: %v; want not found", err)
	}
}

func TestStartTask(t *testing.T) {
	st := basic(t)
	st.SetChange(store.Change{Actor: "test", Command: "tasks start", Session: "s1"})
	const todo = "00000000-0000-7000-8000-000000000006" // 2B.1
	got, err := update(t, st, ops.Deps{}, ops.StartTask, ops.TaskStartInput{ID: todo})
	if err != nil {
		t.Fatal(err)
	}
	if got.Task.Status != plan.StatusInProgress || len(got.Steps) == 0 || got.WaitedOn == nil || got.Notes == nil {
		t.Errorf("got %+v; want 2B.1 in progress, with its steps, and empty lists", got)
	}
	runs, err := view(t, st, ops.Deps{}, ops.ListRuns, ops.RunsListInput{PlanID: basicPlan, Unfinished: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Session != "s1" {
		t.Errorf("runs: got %+v; want session s1's start", runs)
	}

	const done = "00000000-0000-7000-8000-000000000003" // 1.1, completed
	if _, err := update(t, st, ops.Deps{}, ops.StartTask, ops.TaskStartInput{ID: done}); err == nil || !strings.Contains(err.Error(), "is completed") {
		t.Errorf("a completed task: %v; want it refused", err)
	}
	if _, err := update(t, st, ops.Deps{}, ops.StartRun, ops.RunStartInput{ID: missingID}); !ops.IsNotFound(err) {
		t.Errorf("runs start on nothing: %v; want not found", err)
	}
	st.SetChange(store.Change{Actor: "test", Command: "tasks start", Session: "s2"})
	if _, err := update(t, st, ops.Deps{}, ops.StartRun, ops.RunStartInput{ID: todo}); err == nil {
		t.Error("another session's start: no error; want it refused without TakeOver")
	}
	run, err := update(t, st, ops.Deps{}, ops.StartRun, ops.RunStartInput{ID: todo, TakeOver: true})
	if err != nil || run == nil || run.Session != "s2" {
		t.Errorf("take over: got %+v, %v; want s2's start", run, err)
	}
}

func TestFinishTask(t *testing.T) {
	st := basic(t)
	st.SetChange(store.Change{Actor: "test", Command: "tasks finish", Session: "s1"})
	d := ops.Deps{Now: func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) }}
	out, err := update(t, st, d, ops.FinishTask, ops.TaskFinishInput{ID: basicTask, Log: "Reviewed the schema."})
	if err != nil {
		t.Fatal(err)
	}
	f := out.Finished
	if f.Task.Status != plan.StatusCompleted || f.Log.Body != "- 2026-12-06: Reviewed the schema." || string(f.Log.TaskID) != basicTask {
		t.Errorf("got task %s and log %q; want 1.2 completed, with the dated entry", f.Task.Status, f.Log.Body)
	}
	if f.Next.Task == nil || f.Next.Task.Slug != "2B.1" || !strings.Contains(out.Say, "gad tasks start basic:2B.1") {
		t.Errorf("next: got %+v, %q; want 2B.1", f.Next.Task, out.Say)
	}
	if _, err := update(t, st, d, ops.FinishTask, ops.TaskFinishInput{ID: basicTask, Log: "Again."}); err == nil || !strings.Contains(err.Error(), "is completed already") {
		t.Errorf("finished twice: %v; want it refused", err)
	}
}

// TestFinishTaskBesideNotesMarkdownChanges: tasks finish adds its entry through the plan's markdown, so it mustn't trip
// on, or change, stored notes that don't read back from markdown as they are: a body ending in a newline, and an
// untitled Work Log note of two paragraphs, which markdown reads as two notes.
func TestFinishTaskBesideNotesMarkdownChanges(t *testing.T) {
	st := basic(t)
	ctx := context.Background()
	const (
		para     = "00000000-0000-7000-8000-000000000101"
		trailing = "00000000-0000-7000-8000-000000000102"
	)
	odd := []plan.Note{
		{ID: para, PlanID: basicPlan, Kind: plan.NoteLog, Body: "2026-12-01 — An answer came back.\n\nTask 1.2 before spend:\n- Estimate: $5."},
		{ID: trailing, PlanID: basicPlan, Kind: plan.NoteLog, Title: "Backup: the old text", Body: "1. First.\n2. Second.\n"},
	}
	if err := st.Update(ctx, func(tx *store.Tx) error {
		doc, err := ops.LoadPlan(ctx, tx, basicPlan)
		if err != nil {
			return err
		}
		doc.Notes = append(doc.Notes, odd...)
		doc.SortNotes()
		_, err = tx.SaveByID(ctx, doc)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	st.SetChange(store.Change{Actor: "test", Command: "tasks finish", Session: "s1"})
	d := ops.Deps{Now: func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) }}
	out, err := update(t, st, d, ops.FinishTask, ops.TaskFinishInput{ID: basicTask, Log: "- Reviewed the schema."})
	if err != nil {
		t.Fatal(err)
	}
	if f := out.Finished; f.Log.Body != "- Reviewed the schema." || string(f.Log.TaskID) != basicTask {
		t.Errorf("got log %q for task %s; want the entry, for 1.2", f.Log.Body, f.Log.TaskID)
	}
	doc, err := view(t, st, d, func(ctx context.Context, tx *store.Tx, _ ops.Deps, id string) (plan.Document, error) {
		return ops.LoadPlan(ctx, tx, id)
	}, basicPlan)
	if err != nil {
		t.Fatal(err)
	}
	logs := 0
	for _, n := range doc.Notes {
		if n.Kind == plan.NoteLog {
			logs++
		}
		for _, o := range odd {
			if n.ID == o.ID && (n.Body != o.Body || n.Title != o.Title || n.Kind != o.Kind) {
				t.Errorf("note %s became %q; want it left as %q", n.ID, n.Body, o.Body)
			}
		}
	}
	if logs != 3 { // the two-paragraph note, the one ending in a newline, and the new entry
		t.Errorf("%d Work Log notes; want 3", logs)
	}
}

// TestPausedPlan: on a paused plan, tasks next, tasks start and runs start on a
// task are refused with how it's resumed (a question's run still starts: Task 2.9), and a task in progress may still be finished, which then says to stop rather than
// naming a next task.
func TestPausedPlan(t *testing.T) {
	st := basic(t)
	ctx := context.Background()
	if err := st.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.SetPlanStatus(ctx, basicPlan, plan.PlanPaused)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	st.SetChange(store.Change{Actor: "test", Command: "tasks start", Session: "s1"})
	const todo = "00000000-0000-7000-8000-000000000006" // 2B.1
	resume := `plan basic is paused, so no work on it starts: stop here, and don't retry. It goes on once the user resumes it (gad plans update basic '{"status": "active"}')`
	if _, err := update(t, st, ops.Deps{}, ops.Next, ops.NextInput{PlanID: basicPlan}); err == nil || err.Error() != resume {
		t.Errorf("tasks next: %v; want %q", err, resume)
	}
	if _, err := update(t, st, ops.Deps{}, ops.StartTask, ops.TaskStartInput{ID: todo}); err == nil || err.Error() != resume {
		t.Errorf("tasks start: %v; want %q", err, resume)
	}
	if _, err := update(t, st, ops.Deps{}, ops.StartRun, ops.RunStartInput{ID: todo}); err == nil || err.Error() != resume {
		t.Errorf("runs start: %v; want %q", err, resume)
	}
	st.SetChange(store.Change{Actor: "test", Command: "tasks finish", Session: "s1"})
	out, err := update(t, st, ops.Deps{}, ops.FinishTask, ops.TaskFinishInput{ID: basicTask, Log: "Done before the pause."})
	if err != nil || out.Finished.Task.Status != plan.StatusCompleted {
		t.Fatalf("tasks finish on a paused plan: %+v, %v; want 1.2 completed", out.Finished.Task, err)
	}
	if out.Finished.Next.Task != nil || out.Say != "basic is paused: stop here, and don't start another task. It goes on once the user resumes it" {
		t.Errorf("finish's next: %+v, %q; want none, and to stop", out.Finished.Next.Task, out.Say)
	}
}

func TestTaskWorkedIn(t *testing.T) {
	st := basic(t)
	const done = "00000000-0000-7000-8000-000000000003" // 1.1, completed
	work, err := view(t, st, ops.Deps{}, ops.TaskWorkedIn, ops.TaskWorkInput{ID: done})
	if err != nil || work.Ref != "basic:1.1" {
		t.Errorf("got %+v, %v; want basic:1.1", work, err)
	}
	if _, err := view(t, st, ops.Deps{}, ops.TaskWorkedIn, ops.TaskWorkInput{ID: basicTask}); err == nil || !strings.Contains(err.Error(), "not completed") {
		t.Errorf("a task in progress: %v; want it refused", err)
	}
}

// TestSeePlanOf: a hint names the plan by its slug, or by its ID when it has none or its slug starts with "{", which
// gad plans render would read as a plan document.
func TestSeePlanOf(t *testing.T) {
	const id = "01980000-0000-7000-8000-000000000001"
	for slug, want := range map[string]string{"shop": "shop", "": id, "{shop": id} {
		if got := ops.SeePlanOf(slug, id); got != "to see the result: gad plans render "+want {
			t.Errorf("slug %q: %q; want it to name %s", slug, got, want)
		}
	}
}
