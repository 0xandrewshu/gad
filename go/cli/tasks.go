package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// Each tasks command that changes tasks loads each touched plan, edits the documents and saves
// them, all in one store.Update transaction (see batch in bulk.go), so tasks get the same validation and updated_at
// handling as `plans update`, and a concurrent edit to the same plan can't be lost.

// runListTasks prints a plan's tasks, in plan order
// with to-dos last, optionally filtered by phase and status.
func runListTasks(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks list")
	dbPath := dbFlag(env, fs)
	phase := fs.String("phase", "", "only tasks in the phase with this ID")
	status := fs.String("status", "", "only tasks with this status")
	kind := fs.String("kind", "", "only this kind: task, decision, todo (Future to-dos) or all (default: the Task List, so tasks and decisions)")
	blocked := fs.Bool("blocked", false, "only 🚫 tasks (status blocked)")
	ready := fs.Bool("ready", false, "only ⬜ and ⌛ tasks (todo, in_progress), without decisions, except one the user sent back")
	withFields := fs.Bool("fields", false, "include each task's Task Breakdown fields (design, relevant_files, unknowns, verification)")
	planStatus := planStatusFlag(fs)
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "tasks list: want at most one <plan-id>")
	}
	if len(pos) == 1 && flagSet(fs, "plan-status") {
		return usageError(env, "tasks list: --plan-status is for listing across plans; drop it, or the <plan-id>")
	}
	if len(pos) == 1 && *allRepos {
		return usageError(env, "tasks list: --all-repos is for listing across plans; drop it, or the <plan-id>")
	}
	if len(pos) == 0 && *phase != "" {
		return usageError(env, "tasks list: --phase needs the phase's <plan-id>")
	}
	if !validPlanStatus(*planStatus) {
		return usageError(env, "tasks list: --plan-status %q: want %s or all", *planStatus, joinStatuses())
	}
	if n := btoi(*blocked) + btoi(*ready) + btoi(*status != ""); n > 1 {
		return usageError(env, "tasks list: --status, --blocked and --ready don't combine; give one")
	}
	if *blocked {
		*status = string(plan.StatusBlocked)
	}
	if *kind != "" && *kind != "all" && !plan.TaskKind(*kind).Valid() {
		return usageError(env, "tasks list: unknown kind %q (want task, todo or all)", *kind)
	}
	if *status != "" && !plan.Status(*status).Valid() {
		return usageError(env, "tasks list: %s", ops.BadStatus(*status))
	}
	in := ops.TasksListInput{
		PlanStatus: *planStatus, Phase: *phase, Status: *status, Kind: *kind, Ready: *ready, Fields: *withFields,
	}
	if env.remoteFor(*dbPath) {
		q := url.Values{"plan_status": {*planStatus}, "status": {*status}, "kind": {*kind}, "phase": {*phase}}
		if *ready {
			q.Set("ready", "1")
		}
		if *withFields {
			q.Set("fields", "1")
		}
		path := "/api/v1/tasks"
		if len(pos) == 1 {
			path = "/api/v1/plans/" + url.PathEscape(pos[0]) + "/tasks"
		} else {
			q["repo"] = env.repoNames(*allRepos)
		}
		return env.callServer(call{method: http.MethodGet, path: path, query: q})
	}
	if len(pos) == 1 {
		in.PlanID = pos[0]
	} else if ok, code := hasDatabase(env, *dbPath); code != ExitOK {
		return code
	} else if !ok {
		// Across plans, no database yet means no tasks; don't create an empty one to say so.
		return output(env, func(w io.Writer) error { return plan.EncodeTaskList(w, plan.TaskList{}) })
	} else {
		in.Repos = env.repoNames(*allRepos)
	}
	list, code, ok := viewOp(env, *dbPath, "plan", argAt(pos, 0), ops.ListTasks, in)
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.EncodeTaskList(w, list) })
}

// planStatusFlag registers --plan-status, which picks the plans a command without a <plan-id>
// covers: active by default.
func planStatusFlag(fs *flag.FlagSet) *string {
	return fs.String("plan-status", string(plan.PlanActive),
		"with no <plan-id>: cover plans with this status ("+joinStatuses()+") or all")
}

func validPlanStatus(s string) bool { return s == "all" || plan.PlanStatus(s).Valid() }

// runGetTask prints one task, or several as a task list, in argument order. They may come from
// several plans; an unknown ID prints nothing.
func runGetTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks get")
	dbPath := dbFlag(env, fs)
	markdown := markdownFlag(fs, "gad tasks update")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "tasks get: want one or more <task-id>")
	}
	in, err := idsInput(pos)
	if err != nil {
		return fail(env, "%v", err)
	}
	if env.remoteFor(*dbPath) {
		q := url.Values{}
		if *markdown {
			q.Set("markdown", "1")
		}
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/tasks/" + joinRefs(pos), query: q})
	}
	out, code, ok := viewOp(env, *dbPath, "task", pos[0], ops.GetTasks, ops.TasksGetInput{IDs: pos, Markdown: *markdown})
	if !ok {
		return code
	}
	if *markdown {
		return writeSaved(env, bytes.NewBuffer(out.Markdown), false, "")
	}
	return printTasks(env, in, out.Tasks)
}

// markdownFlag adds --markdown to a get.
func markdownFlag(fs *flag.FlagSet, update string) *bool {
	return fs.Bool("markdown", false, "print markdown instead of JSON, to edit and send back to "+update)
}

// printTasks prints one task as task.v1.json, or a list as tasks.v1.json when in.list is set.
func printTasks(env Env, in ops.BulkInput, tasks []plan.StoredTask) int {
	return output(env, encodeTasks(in, tasks))
}

// encodeTasks encodes tasks as printTasks prints them (ops.EncodeTasks).
func encodeTasks(in ops.BulkInput, tasks []plan.StoredTask) func(io.Writer) error {
	return func(w io.Writer) error { return ops.EncodeTasks(w, in.List, tasks) }
}

// seeTasks is the hint after a saved create or update whose output couldn't be written: how to
// print the result again.
func seeTasks(tasks []plan.StoredTask) string {
	if len(tasks) <= 5 {
		ids := make([]string, len(tasks))
		for i, t := range tasks {
			ids[i] = t.ID
		}
		return "to see the result: gad tasks get " + strings.Join(ids, " ")
	}
	var plans []string
	for _, t := range tasks {
		if !slices.Contains(plans, t.PlanID) {
			plans = append(plans, t.PlanID)
		}
	}
	return "to see the result: gad tasks list <plan-id>, for plan " + strings.Join(plans, ", ")
}

// lostDeletes is the hint after a saved delete whose output couldn't be written.
const lostDeletes = "the deleted rows can't be printed again; to keep a copy, run with --dry-run first or redirect to a file"

func seeNothing([]plan.StoredTask) string { return lostDeletes }

// runCreateTask adds one task, or every task in a wrapper body, and prints them.
func runCreateTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks create")
	dbPath := dbFlag(env, fs)
	forceFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "tasks create: want at most one JSON object, or <plan>:<phase> and markdown on stdin")
	}
	remote := env.remoteFor(*dbPath)
	if phase := argAt(pos, 0); phase == "" || !looksLikeInput(phase) {
		md, err := markdownInput(&env, "")
		// Through a server, a reference isn't resolved here: the server resolves it.
		isPhase := plan.ValidID(phase) || remote && ops.IsRef("phase", phase)
		switch {
		case err != nil:
			return fail(env, "read stdin: %v", err)
		case md != nil && !isPhase:
			return fail(env, "which phase? gad tasks create <plan>:<phase> < task.md (phase %q not found)", phase)
		case md != nil:
			return createTaskParts(env, *dbPath, *dryRun, phase, md)
		case isPhase:
			return fail(env, "with <plan>:<phase>, gad tasks create wants markdown on stdin, starting with ### <title>; JSON has its own phase_id")
		}
	}
	if remote {
		body, argument, err := remoteInput(env, argAt(pos, 0))
		if err != nil {
			return failInput(env, err, wantJSON)
		}
		return env.callServer(call{
			method: http.MethodPost, path: "/api/v1/tasks", body: body, argument: argument, dryRun: *dryRun,
			hint: "to see the result: gad tasks list <plan-id>",
		})
	}
	in, err := readBulk(env, argAt(pos, 0), ops.OpCreate)
	if err != nil {
		return failInput(env, err, wantJSON)
	}
	what, id := "phase", ""
	if len(in.Items) > 0 {
		id, _, _ = in.Items[0].Str("phase_id")
		if k, _ := ops.ItemKind(in.Items[0]); k == plan.KindTodo {
			what = "plan"
			id, _, _ = in.Items[0].Str("plan_id")
		}
	}
	// The single form's checks come before opening the database, as they always have.
	if err := ops.CheckCreateOne(in); err != nil {
		return fail(env, "%v", err)
	}
	return runBatch(env, *dbPath, *dryRun, what, id, in, seeTasks, ops.CreateTasks)
}

// createTaskParts adds the tasks that were sent as markdown to a phase.
func createTaskParts(env Env, dbPath string, dryRun bool, phaseID string, md []byte) int {
	if env.remoteFor(dbPath) {
		return env.callServer(call{
			method: http.MethodPost, path: "/api/v1/phases/" + url.PathEscape(phaseID) + "/tasks", body: md, markdown: true,
			dryRun: dryRun, hint: "to see the result: gad tasks list <plan-id>",
		})
	}
	in, err := readTaskParts(md)
	if err != nil {
		return fail(env, "%v", err)
	}
	return runBatch(env, dbPath, dryRun, "phase", phaseID, in, seeTasks, func(b *ops.TaskBatch) ([]plan.StoredTask, error) {
		return ops.CreateTaskParts(b, phaseID)
	})
}

// runUpdateTask changes the fields given for one task (`tasks update <task-id> [json]`), or for
// every task in a wrapper body (`tasks update [body]`), and prints them.
func runUpdateTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks update")
	dbPath := dbFlag(env, fs)
	forceFlag(env, fs)
	dryRun := dryRunFlag(fs)
	takeOver := takeOverFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 2 {
		return usageError(env, "tasks update: want <task-id> [json], or a body with several tasks")
	}
	// One positional is the task ID, unless it's JSON or names a file: then it's a body.
	var id, arg string
	switch {
	case len(pos) == 2:
		id, arg = pos[0], pos[1]
	case len(pos) == 1 && (plan.ValidID(pos[0]) || env.remoteFor(*dbPath) && ops.IsRef("task", pos[0])):
		id = pos[0]
	case len(pos) == 1:
		arg = pos[0]
	}
	md, err := markdownInput(&env, arg)
	if err != nil {
		return fail(env, "read stdin: %v", err)
	}
	if env.remoteFor(*dbPath) {
		return remoteUpdate(env, id, arg, md, *dryRun, *takeOver)
	}
	var in ops.BulkInput
	if md != nil {
		in, err = readTaskParts(md)
	} else {
		in, err = readBulk(env, arg, ops.OpUpdate)
	}
	if errors.Is(err, errNoInput) && id == "" {
		return usageError(env, "tasks update: want <task-id> [json], or a body with several tasks on stdin")
	}
	if err != nil {
		return failInput(env, err, wantFields)
	}
	first, err := ops.UpdateTarget(&in, id)
	if err != nil {
		return failOp(env, err)
	}
	return runBatch(env, *dbPath, *dryRun, "task", first, in, seeTasks, func(b *ops.TaskBatch) ([]plan.StoredTask, error) {
		b.TakeOver = *takeOver
		return ops.UpdateTasks(b)
	})
}

// runDeleteTask deletes the tasks given as IDs, or in a body on stdin (`tasks list` output works),
// and prints them as they were, so the output can be given to `tasks create` to restore them.
func runDeleteTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	var in ops.BulkInput
	var err error
	if len(pos) == 0 && env.remoteFor(*dbPath) {
		body, _, err := remoteInput(env, "")
		if errors.Is(err, errNoInput) {
			return usageError(env, "tasks delete: want <task-id>…, or a body with a tasks list on stdin")
		}
		if err != nil {
			return fail(env, "%v", err)
		}
		return env.callServer(call{method: http.MethodDelete, path: "/api/v1/tasks", body: body, dryRun: *dryRun, hint: lostDeletes})
	}
	if len(pos) == 0 {
		if in, err = readBulk(env, "", ops.OpDelete); errors.Is(err, errNoInput) || (err == nil && !in.Wrapped) {
			return usageError(env, "tasks delete: want <task-id>…, or a body with a tasks list on stdin")
		}
	} else {
		in, err = idsInput(pos)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	if env.remoteFor(*dbPath) {
		return env.callServer(call{method: http.MethodDelete, path: "/api/v1/tasks/" + joinRefs(pos), dryRun: *dryRun, hint: lostDeletes})
	}
	first := ""
	if len(in.IDs) > 0 {
		first = in.IDs[0]
	}
	return runBatch(env, *dbPath, *dryRun, "task", first, in, seeNothing, ops.DeleteTasks)
}

// runBatch opens the database and runs fn on a batch in one store.Update (store.DryRun with
// --dry-run), then prints the tasks it returns. The output is encoded before the commit and
// written after it; if the write fails, hint says how to see the saved result. what and id name
// the missing thing when there's no database.
func runBatch(env Env, dbPath string, dryRun bool, what, id string, in ops.BulkInput,
	hint func([]plan.StoredTask) string, fn func(*ops.TaskBatch) ([]plan.StoredTask, error),
) int {
	st, code := openFor(env, dbPath, what, id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var tasks []plan.StoredTask
	var out *bytes.Buffer
	var b *ops.TaskBatch
	err := transact(ctx, st, dryRun, func(tx *store.Tx) (err error) {
		b = ops.NewTaskBatch(ctx, tx, in, env.newID)
		if tasks, err = fn(b); err != nil {
			return err
		}
		out, err = encoded(encodeTasks(in, tasks))
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	for _, line := range b.SaidLines() {
		fmt.Fprintln(env.Stderr, line) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	if code := writeSaved(env, out, !dryRun, hint(tasks)); code != ExitOK {
		return code
	}
	return dryRunNote(env, dryRun)
}

// dryRunFlag adds --dry-run to a command that changes stored plans or tasks.
func dryRunFlag(fs *flag.FlagSet) *bool {
	return fs.Bool("dry-run", false, "run every check and print the result, but save nothing")
}

// transact runs fn in st.Update, or in st.DryRun (the same checks and writes, rolled back).
func transact(ctx context.Context, st *store.Store, dryRun bool, fn func(*store.Tx) error) error {
	if dryRun {
		return st.DryRun(ctx, fn)
	}
	return st.Update(ctx, fn)
}

// dryRunNote says on stderr that a --dry-run saved nothing.
func dryRunNote(env Env, dryRun bool) int {
	if dryRun {
		fmt.Fprintln(env.Stderr, "dry run: nothing saved") //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return ExitOK
}

// argAt returns pos[i], or "" (stdin) when there's no such argument.
func argAt(pos []string, i int) string {
	if i < len(pos) {
		return pos[i]
	}
	return ""
}

// remoteUpdate is `tasks update` through a server: the task named before the input, if any, goes in the path as given,
// and the input, JSON or markdown, as the body.
func remoteUpdate(env Env, id, arg string, md []byte, dryRun, takeOver bool) int {
	c := call{
		method: http.MethodPatch, path: "/api/v1/tasks", query: takeOverQuery(takeOver), dryRun: dryRun,
		hint: "to see the result: gad tasks get <task-id>",
	}
	if id != "" {
		c.path += "/" + url.PathEscape(id)
		c.hint = "to see the result: gad tasks get " + id
	}
	if md != nil {
		c.body, c.markdown = md, true
		return env.callServer(c)
	}
	var err error
	c.body, c.argument, err = remoteInput(env, arg)
	if errors.Is(err, errNoInput) && id == "" {
		return usageError(env, "tasks update: want <task-id> [json], or a body with several tasks on stdin")
	}
	if err != nil {
		return failInput(env, err, wantFields)
	}
	return env.callServer(c)
}
