package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The tasks and runs commands through a server. Each resolves what the call
// names in its transaction, as the CLI does before a command runs, then runs the command's ops function.

// v1TaskRoutes adds the tasks and runs endpoints to mux.
func (c Config) v1TaskRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/tasks", c.v1ListTasks)
	mux.HandleFunc("GET /api/v1/plans/{plan}/tasks", c.v1ListTasks)
	mux.HandleFunc("GET /api/v1/tasks/{tasks}", c.v1GetTasks)
	mux.HandleFunc("GET /api/v1/tasks/{task}/worked_in", c.v1TaskWorkedIn)
	mux.HandleFunc("POST /api/v1/next", c.v1Next)
	mux.HandleFunc("POST /api/v1/plans/{plan}/next", c.v1Next)
	mux.HandleFunc("POST /api/v1/tasks/{task}/start", c.v1StartTask)
	mux.HandleFunc("POST /api/v1/tasks/{task}/finish", c.v1FinishTask)
	mux.HandleFunc("POST /api/v1/tasks", c.v1CreateTasks)
	mux.HandleFunc("POST /api/v1/phases/{phase}/tasks", c.v1CreateTaskParts)
	mux.HandleFunc("PATCH /api/v1/tasks", c.v1UpdateTasks)
	mux.HandleFunc("PATCH /api/v1/tasks/{task}", c.v1UpdateTasks)
	mux.HandleFunc("DELETE /api/v1/tasks", c.v1DeleteTasks)
	mux.HandleFunc("DELETE /api/v1/tasks/{tasks}", c.v1DeleteTasks)
	mux.HandleFunc("POST /api/v1/tasks/move", c.v1MoveTasks)
	mux.HandleFunc("POST /api/v1/tasks/{task}/move", c.v1MoveTasks)
	mux.HandleFunc("POST /api/v1/runs", c.v1StartRun)
	mux.HandleFunc("GET /api/v1/runs", c.v1ListRuns)
}

// refList splits the {tasks} of a path: one or more references, joined with commas.
func refList(r *http.Request, name string) []string {
	v := r.PathValue(name)
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

// resolveAll resolves each reference to a row of table, as Lookup.Ref does. Two that name one row, such as its ID and
// plan:number, are refused as the command refuses them on a database of its own, after it resolves them.
func resolveAll(lk *ops.Lookup, table string, refs []string) ([]string, error) {
	ids := make([]string, len(refs))
	seen := map[string]bool{}
	for i, ref := range refs {
		id, err := lk.Ref(table, ref)
		if err != nil {
			return nil, err
		}
		if seen[id] {
			return nil, fmt.Errorf("%s %s given twice", table, id)
		}
		seen[id] = true
		ids[i] = id
	}
	return ids, nil
}

// GET /api/v1/tasks/{tasks}: gad tasks get, for one task or several joined with commas. ?markdown=1 is --markdown.
// One task is a task document; several, or ?list=1, a task list.
func (c Config) v1GetTasks(w http.ResponseWriter, r *http.Request) {
	refs := refList(r, "tasks")
	markdown := r.FormValue("markdown") == "1"
	list := len(refs) > 1 || r.FormValue("list") == "1"
	if markdown {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	}
	viewV1(c, w, r, func(lk *ops.Lookup) (ops.TasksGetInput, error) {
		ids, err := resolveAll(lk, "task", refs)
		return ops.TasksGetInput{IDs: ids, Markdown: markdown}, err
	}, ops.GetTasks, func(w io.Writer, out ops.TasksGetOutput) error {
		if markdown {
			_, err := w.Write(out.Markdown)
			return err
		}
		return ops.EncodeTasks(w, list, out.Tasks)
	})
}

// GET /api/v1/plans/{plan}/tasks, or /api/v1/tasks across plans: gad tasks list. The query has its flags (phase,
// status, kind, ready, fields, plan_status) and, across plans, the client's repos (repo, one or more).
func (c Config) v1ListTasks(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 2})
		return
	}
	viewV1(c, w, r, func(lk *ops.Lookup) (ops.TasksListInput, error) {
		in := ops.TasksListInput{
			PlanStatus: r.Form.Get("plan_status"), Status: r.Form.Get("status"), Kind: r.Form.Get("kind"),
			Ready: r.Form.Get("ready") == "1", Fields: r.Form.Get("fields") == "1", Repos: r.Form["repo"],
		}
		var err error
		if ref := r.PathValue("plan"); ref != "" {
			if in.PlanID, err = lk.Ref("plan", ref); err != nil {
				return in, err
			}
		}
		if phase := r.Form.Get("phase"); phase != "" {
			in.Phase, err = lk.FlagRef("phase", "phase", phase, in.PlanID)
		}
		return in, err
	}, ops.ListTasks, plan.EncodeTaskList)
}

// GET /api/v1/tasks/{task}/worked_in: where a finished task's work was done, for `gad tasks check` to look for in its
// checkout. The answer is ops.TaskWork as JSON, not a command's output.
func (c Config) v1TaskWorkedIn(w http.ResponseWriter, r *http.Request) {
	viewV1(c, w, r, func(lk *ops.Lookup) (ops.TaskWorkInput, error) {
		id, err := lk.Ref("task", r.PathValue("task"))
		return ops.TaskWorkInput{ID: id}, err
	}, ops.TaskWorkedIn, func(w io.Writer, out ops.TaskWork) error { return encodeJSON(w, out) })
}

// POST /api/v1/plans/{plan}/next, or /api/v1/next across plans with plan_status and repo: gad tasks next.
func (c Config) v1Next(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 2})
		return
	}
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, _ []byte, out *bytes.Buffer) ([]string, error) {
		ref := r.PathValue("plan")
		if ref == "" {
			next, err := ops.NextAll(ctx, tx, c.deps(), ops.NextAllInput{PlanStatus: r.Form.Get("plan_status"), Repos: r.Form["repo"]})
			if err != nil {
				return nil, err
			}
			return nil, plan.EncodeNextAll(out, next)
		}
		id, err := lk.Ref("plan", ref)
		if err != nil {
			return nil, err
		}
		next, err := ops.Next(ctx, tx, c.deps(), ops.NextInput{PlanID: id})
		if err != nil {
			return nil, err
		}
		return nil, plan.EncodeNextTask(out, next)
	})
}

// POST /api/v1/tasks/{task}/start?take_over=1: gad tasks start.
func (c Config) v1StartTask(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, _ []byte, out *bytes.Buffer) ([]string, error) {
		id, err := lk.Ref("task", r.PathValue("task"))
		if err != nil {
			return nil, err
		}
		started, err := ops.StartTask(ctx, tx, c.deps(), ops.TaskStartInput{ID: id, TakeOver: r.FormValue("take_over") == "1"})
		if err != nil {
			return nil, err
		}
		return nil, encodeJSON(out, started)
	})
}

// POST /api/v1/tasks/{task}/finish?take_over=1, with the Work Log entry as the body: gad tasks finish. What it says
// about the next task comes back as a stderr line.
func (c Config) v1FinishTask(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
		id, err := lk.Ref("task", r.PathValue("task"))
		if err != nil {
			return nil, err
		}
		log := strings.TrimSpace(string(body))
		if log == "" {
			return nil, ops.Usage(`tasks finish: needs --log "…", the task's Work Log entry: what changed, how you checked it, and what the next agent has to know`)
		}
		done, err := ops.FinishTask(ctx, tx, c.deps(), ops.TaskFinishInput{ID: id, Log: log, TakeOver: r.FormValue("take_over") == "1"})
		if err != nil {
			return nil, err
		}
		return []string{done.Say}, encodeJSON(out, done.Finished)
	})
}

// taskItems parses a tasks body, JSON or markdown, and resolves the references in its items. item is the task the call
// names in its path, if any.
func taskItems(r *http.Request, lk *ops.Lookup, body []byte, item string) (ops.BulkInput, error) {
	if isMarkdown(r) {
		return ops.ParseTaskParts(body)
	}
	in, err := ops.ParseItems(body, inputName(r), "tasks", "task")
	if err != nil {
		return in, err
	}
	return in, ops.ResolveItems(&in, item, func() (*ops.Lookup, error) { return lk, nil })
}

// batchV1 runs fn on a task batch of in, and writes the tasks it returns as the command prints them.
func batchV1(ctx context.Context, tx *store.Tx, in ops.BulkInput, takeOver bool, out *bytes.Buffer, fn func(*ops.TaskBatch) ([]plan.StoredTask, error)) ([]string, error) {
	b := ops.NewTaskBatch(ctx, tx, in, plan.NewID)
	b.TakeOver = takeOver
	tasks, err := fn(b)
	if err != nil {
		return nil, err
	}
	if err := ops.EncodeTasks(out, in.List, tasks); err != nil {
		return nil, err
	}
	return b.SaidLines(), nil
}

// POST /api/v1/tasks, with one task or a {"tasks": [...]} body: gad tasks create with JSON.
func (c Config) v1CreateTasks(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
		in, err := taskItems(r, lk, body, "")
		if err != nil {
			return nil, err
		}
		if err := ops.CheckCreateOne(in); err != nil {
			return nil, err
		}
		return batchV1(ctx, tx, in, false, out, ops.CreateTasks)
	})
}

// POST /api/v1/phases/{phase}/tasks, with tasks as markdown: gad tasks create <plan>:<phase>.
func (c Config) v1CreateTaskParts(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
		ref := r.PathValue("phase")
		phase, err := lk.Ref("phase", ref)
		if err != nil {
			return nil, err
		}
		if !plan.ValidID(phase) {
			return nil, fmt.Errorf("which phase? gad tasks create <plan>:<phase> < task.md (phase %q not found)", ref)
		}
		in, err := ops.ParseTaskParts(body)
		if err != nil {
			return nil, err
		}
		return batchV1(ctx, tx, in, false, out, func(b *ops.TaskBatch) ([]plan.StoredTask, error) { return ops.CreateTaskParts(b, phase) })
	})
}

// PATCH /api/v1/tasks/{task} with one object or task as markdown, or /api/v1/tasks with a body that names each task:
// gad tasks update. ?take_over=1 is --take-over.
func (c Config) v1UpdateTasks(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
		var id string
		if ref := r.PathValue("task"); ref != "" {
			var err error
			if id, err = lk.Ref("task", ref); err != nil {
				return nil, err
			}
		}
		in, err := taskItems(r, lk, body, id) // the task's plan, for a bare phase or task number in the body
		if err != nil {
			return nil, err
		}
		if _, err := ops.UpdateTarget(&in, id); err != nil {
			return nil, err
		}
		return batchV1(ctx, tx, in, r.FormValue("take_over") == "1", out, ops.UpdateTasks)
	})
}

// DELETE /api/v1/tasks/{tasks}, one or more joined with commas, or /api/v1/tasks with a {"tasks": [...]} body: gad
// tasks delete. The answer is the tasks as they were.
func (c Config) v1DeleteTasks(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
		var in ops.BulkInput
		if refs := refList(r, "tasks"); refs != nil {
			ids, err := resolveAll(lk, "task", refs)
			if err != nil {
				return nil, err
			}
			if in, err = ops.IDsInput(ids, "tasks", "task"); err != nil {
				return nil, err
			}
		} else {
			var err error
			if in, err = taskItems(r, lk, body, ""); err != nil {
				return nil, err
			}
			if !in.Wrapped {
				return nil, ops.Usage("tasks delete: want <task-id>…, or a body with a tasks list on stdin")
			}
		}
		return batchV1(ctx, tx, in, false, out, ops.DeleteTasks)
	})
}

// POST /api/v1/tasks/{task}/move with {"phase_id", "slug"}, or /api/v1/tasks/move with a {"tasks": [...]} body: gad
// tasks move. What each move did comes back as stderr lines.
func (c Config) v1MoveTasks(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
		var id string
		if ref := r.PathValue("task"); ref != "" {
			var err error
			if id, err = lk.Ref("task", ref); err != nil {
				return nil, err
			}
		}
		in, err := taskItems(r, lk, body, "")
		if err != nil {
			return nil, err
		}
		switch {
		case in.Wrapped && id != "":
			return nil, ops.Usage("tasks move: a body with several tasks takes no <task-id>; each item has its id")
		case !in.Wrapped && id == "":
			return nil, ops.Usage(`tasks move: want <task-id> [json], with {"phase_id": <a phase of another plan>}, or a body with several tasks`)
		}
		moves, err := ops.MoveInput(&in, id)
		if err != nil {
			return nil, err
		}
		tasks, notes, err := ops.MoveTasks(ctx, tx, in, plan.NewID, moves)
		if err != nil {
			return nil, err
		}
		return notes, ops.EncodeTasks(out, true, tasks)
	})
}

// POST /api/v1/runs?ref=<task or question>&take_over=1: gad runs start.
func (c Config) v1StartRun(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, _ []byte, out *bytes.Buffer) ([]string, error) {
		id, err := lk.RunRef(r.FormValue("ref"))
		if err != nil {
			return nil, err
		}
		run, err := ops.StartRun(ctx, tx, c.deps(), ops.RunStartInput{ID: id, TakeOver: r.FormValue("take_over") == "1"})
		if err != nil {
			return nil, err
		}
		return nil, encodeJSON(out, map[string]any{"run": run})
	})
}

// GET /api/v1/runs?plan=<plan>&unfinished=1, or across plans with repo: gad runs list.
func (c Config) v1ListRuns(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 2})
		return
	}
	viewV1(c, w, r, func(lk *ops.Lookup) (ops.RunsListInput, error) {
		in := ops.RunsListInput{Unfinished: r.Form.Get("unfinished") == "1", Repos: r.Form["repo"]}
		var err error
		if ref := r.Form.Get("plan"); ref != "" {
			in.PlanID, err = lk.Ref("plan", ref)
		}
		return in, err
	}, ops.ListRuns, func(w io.Writer, runs []store.Run) error { return encodeJSON(w, map[string]any{"runs": runs}) })
}
