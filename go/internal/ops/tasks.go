package ops

import (
	"bytes"
	"context"
	"io"
	"slices"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// TasksGetInput names the tasks `gad tasks get` prints, in order. They may be in several plans.
type TasksGetInput struct {
	IDs      []string
	Markdown bool // render each task as markdown (gad help markdown) instead
}

// TasksGetOutput is the tasks, or with Markdown, their markdown, one after another.
type TasksGetOutput struct {
	Tasks    []plan.StoredTask
	Markdown []byte
}

// GetTasks returns the tasks with the given IDs. Every one must exist.
func GetTasks(ctx context.Context, tx *store.Tx, _ Deps, in TasksGetInput) (TasksGetOutput, error) {
	var out TasksGetOutput
	var parts [][]byte
	for _, id := range in.IDs {
		doc, i, err := Task(ctx, tx, id)
		if err != nil {
			return TasksGetOutput{}, err
		}
		if in.Markdown {
			version, err := tx.PlanVersion(ctx, doc.Plan.ID)
			if err != nil {
				return TasksGetOutput{}, err
			}
			parts = append(parts, mdplan.RenderTask(doc.Tasks[i], doc, version))
			continue
		}
		stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
		if err != nil {
			return TasksGetOutput{}, err
		}
		out.Tasks = append(out.Tasks, Stored(doc.Tasks[i], stamps))
	}
	if in.Markdown {
		out.Markdown = bytes.Join(parts, []byte("\n"))
	}
	return out, nil
}

// TasksListInput picks the tasks `gad tasks list` prints: of one plan, or of every plan of Repos
// with status PlanStatus.
type TasksListInput struct {
	PlanID     string   // the plan; "" for every plan PlanStatus and Repos pick
	PlanStatus string   // with no PlanID: only plans with this status, or "all"
	Repos      []string // with no PlanID: only plans of these repos; none for every repo
	Phase      string   // only tasks in the phase with this ID
	Status     string   // only tasks with this status
	Kind       string   // only this kind, or "all"; "" for the Task List (tasks and decisions)
	Ready      bool     // only ⬜ and ⌛ tasks
	Fields     bool     // with their Task Breakdown fields
}

// ListTasks returns the tasks in picks, in plan order, with to-dos last.
func ListTasks(ctx context.Context, tx *store.Tx, _ Deps, in TasksListInput) (plan.TaskList, error) {
	list := plan.TaskList{}
	if in.Phase != "" && in.PlanID == "" {
		return list, errorOf(ErrUsage, "tasks list: --phase needs the phase's <plan-id>")
	}
	var ids []string
	if in.PlanID != "" {
		ids = []string{in.PlanID}
	}
	docs, err := Plans(ctx, tx, ids, in.PlanStatus, in.Repos)
	if err != nil {
		return list, err
	}
	if in.Phase != "" && !slices.ContainsFunc(docs[0].Phases, func(ph plan.Phase) bool { return ph.ID == in.Phase }) {
		return list, notFound("phase not found in plan %s: %s", docs[0].Plan.ID, in.Phase)
	}
	for _, doc := range docs {
		stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
		if err != nil {
			return list, err
		}
		for _, t := range doc.Tasks {
			if (in.Phase == "" || string(t.PhaseID) == in.Phase) && (in.Status == "" || string(t.Status) == in.Status) &&
				(in.Kind == "all" || string(t.Kind) == in.Kind || (in.Kind == "" && t.Kind.InTaskList())) &&
				(!in.Ready || t.Status == plan.StatusTodo || t.Status == plan.StatusInProgress) {
				if !in.Fields {
					// About 1 KB a task: left out of lists unless asked for (get, next, create and
					// update always print them).
					t = WithoutFields(t)
				}
				list.Tasks = append(list.Tasks, Stored(t, stamps))
			}
		}
	}
	return list, nil
}

// Plans loads the plan named by ids (one ID), or with no ID every plan of repos (all with none)
// with status planStatus ("all" for every plan), in `plans list` order.
func Plans(ctx context.Context, tx *store.Tx, ids []string, planStatus string, repos []string) ([]plan.Document, error) {
	if len(ids) == 1 {
		doc, err := LoadPlan(ctx, tx, ids[0])
		if err != nil {
			return nil, err
		}
		return []plan.Document{doc}, nil
	}
	all, err := tx.PlanIDs(ctx, repos...)
	if err != nil {
		return nil, err
	}
	var docs []plan.Document
	for _, id := range all {
		doc, err := tx.LoadByID(ctx, id)
		if err != nil {
			return nil, err
		}
		if planStatus == "all" || string(doc.Plan.Status) == planStatus {
			docs = append(docs, doc)
		}
	}
	return docs, nil
}

// Task loads the plan holding the task with the given ID, and the task's index in it.
func Task(ctx context.Context, tx *store.Tx, id string) (plan.Document, int, error) {
	planID, err := tx.TaskPlanID(ctx, id)
	if err == nil {
		var doc plan.Document
		if doc, err = tx.LoadByID(ctx, planID); err == nil {
			for i, t := range doc.Tasks {
				if t.ID == id {
					return doc, i, nil
				}
			}
			err = store.ErrNotFound
		}
	}
	if IsNotFound(err) {
		return plan.Document{}, -1, notFound("task not found: %s", id)
	}
	return plan.Document{}, -1, err
}

// Stored pairs a task with its row's timestamps.
func Stored(t plan.Task, stamps map[string]store.Stamps) plan.StoredTask {
	st := stamps[t.ID]
	return plan.StoredTask{Task: t, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt, WorkedIn: st.WorkedIn}
}

// EncodeTasks writes tasks as `gad tasks get` and the task commands print them: one task as a task document
// (task.v1.json), unless list is set; otherwise a task list (tasks.v1.json).
func EncodeTasks(w io.Writer, list bool, tasks []plan.StoredTask) error {
	if !list && len(tasks) == 1 {
		return plan.EncodeTask(w, plan.TaskDocument{Task: tasks[0]})
	}
	l := plan.TaskList{Tasks: tasks}
	if l.Tasks == nil {
		l.Tasks = []plan.StoredTask{}
	}
	return plan.EncodeTaskList(w, l)
}
