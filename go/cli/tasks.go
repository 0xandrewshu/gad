package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"gad/internal/mdplan"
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
		return usageError(env, "tasks list: %s", badStatus(*status))
	}
	list := plan.TaskList{}
	var st *store.Store
	if len(pos) == 1 {
		if st, code = openFor(env, *dbPath, "plan", pos[0]); st == nil {
			return code
		}
	} else {
		// Across plans, no database yet means no tasks; don't create an empty one to say so.
		var err error
		if st, err = openExisting(env, *dbPath); errors.Is(err, errNoDB) {
			return output(env, func(w io.Writer) error { return plan.EncodeTaskList(w, list) })
		} else if err != nil {
			return fail(env, "%v", err)
		}
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	type planTasks struct {
		doc    plan.Document
		stamps map[string]store.Stamps
	}
	var plans []planTasks
	var repos []string
	if len(pos) == 0 {
		repos = env.repoNames(*allRepos)
	}
	err := st.View(ctx, func(tx *store.Tx) error {
		docs, err := txPlans(ctx, tx, pos, *planStatus, repos)
		if err != nil {
			return err
		}
		for _, doc := range docs {
			stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
			if err != nil {
				return err
			}
			plans = append(plans, planTasks{doc, stamps})
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if *phase != "" && findPhase(plans[0].doc, *phase) < 0 {
		return fail(env, "phase not found in plan %s: %s", plans[0].doc.Plan.ID, *phase)
	}
	for _, p := range plans {
		for _, t := range p.doc.Tasks {
			if (*phase == "" || string(t.PhaseID) == *phase) && (*status == "" || string(t.Status) == *status) &&
				(*kind == "all" || string(t.Kind) == *kind || (*kind == "" && t.Kind.InTaskList())) &&
				(!*ready || t.Status == plan.StatusTodo || t.Status == plan.StatusInProgress) {
				if !*withFields {
					// About 1 KB a task: left out of lists unless asked for (get, next, create and
					// update always print them).
					t.Design, t.RelevantFiles, t.Unknowns, t.Verification = nil, nil, nil, nil
				}
				list.Tasks = append(list.Tasks, stored(t, p.stamps))
			}
		}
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

// txPlans loads the plan named by ids (one ID), or with no ID every plan of repos (all with
// none) with status planStatus ("all" for every plan), in `plans list` order.
func txPlans(ctx context.Context, tx *store.Tx, ids []string, planStatus string, repos []string) ([]plan.Document, error) {
	if len(ids) == 1 {
		doc, err := txPlan(ctx, tx, ids[0])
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
	st, code := openFor(env, *dbPath, "task", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var tasks []plan.StoredTask
	var parts [][]byte
	err = st.View(ctx, func(tx *store.Tx) error {
		for _, id := range pos {
			doc, i, err := txTask(ctx, tx, id)
			if err != nil {
				return err
			}
			if *markdown {
				version, err := tx.PlanVersion(ctx, doc.Plan.ID)
				if err != nil {
					return err
				}
				parts = append(parts, mdplan.RenderTask(doc.Tasks[i], doc, version))
				continue
			}
			stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
			if err != nil {
				return err
			}
			tasks = append(tasks, stored(doc.Tasks[i], stamps))
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if *markdown {
		return writeSaved(env, bytes.NewBuffer(bytes.Join(parts, []byte("\n"))), false, "")
	}
	return printTasks(env, in, tasks)
}

// markdownFlag adds --markdown to a get.
func markdownFlag(fs *flag.FlagSet, update string) *bool {
	return fs.Bool("markdown", false, "print markdown instead of JSON, to edit and send back to "+update)
}

// txTask loads, in tx, the plan holding the task with the given ID, and the task's index in it.
func txTask(ctx context.Context, tx *store.Tx, id string) (plan.Document, int, error) {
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
	if errors.Is(err, store.ErrNotFound) {
		return plan.Document{}, -1, fmt.Errorf("task not found: %s", id)
	}
	return plan.Document{}, -1, err
}

// printTasks prints one task as task.v1.json, or a list as tasks.v1.json when in.list is set.
func printTasks(env Env, in bulkInput, tasks []plan.StoredTask) int {
	return output(env, encodeTasks(in, tasks))
}

// encodeTasks encodes tasks as printTasks prints them.
func encodeTasks(in bulkInput, tasks []plan.StoredTask) func(io.Writer) error {
	if !in.list && len(tasks) == 1 {
		return func(w io.Writer) error {
			return plan.EncodeTask(w, plan.TaskDocument{Task: tasks[0]})
		}
	}
	list := plan.TaskList{Tasks: tasks}
	if list.Tasks == nil {
		list.Tasks = []plan.StoredTask{}
	}
	return func(w io.Writer) error { return plan.EncodeTaskList(w, list) }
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

func badStatus(s string) string {
	return fmt.Sprintf("unknown status %q (want todo, in_progress, completed, skipped, paused or blocked)", s)
}

// applyTaskFields sets the fields create and update share from obj onto t. It checks phases
// against doc, which holds t; slug clashes are checked by batch.finish.
func applyTaskFields(obj object, doc plan.Document, t *plan.Task) error {
	if t.Kind.Or() == plan.KindTodo {
		// A todo has no phase: phase_id may only be absent or null (checked by requiredFields on
		// create, and here on update).
		if v, ok, err := obj.nullable("phase_id"); err != nil {
			return err
		} else if ok && v != nil {
			return errors.New("a todo has no phase: leave phase_id out or send null")
		}
	} else if phaseID, ok, err := obj.str("phase_id"); err != nil {
		return err
	} else if ok {
		if findPhase(doc, phaseID) < 0 {
			return fmt.Errorf("phase_id %s is not a phase of plan %s", phaseID, doc.Plan.ID)
		}
		t.PhaseID = plan.NullID(phaseID)
	}
	if slug, ok, err := obj.str("slug"); err != nil {
		return err
	} else if ok {
		if t.Kind.Or() == plan.KindTodo && !plan.ValidTodoSlug(slug) {
			return fmt.Errorf("a todo's slug %q doesn't look like todo-1", slug)
		}
		if t.Kind.InTaskList() && !plan.ValidTaskSlug(slug) {
			return fmt.Errorf("slug %q doesn't look like 1.1 or 2B.3", slug)
		}
		t.Slug = slug // clashes are checked by batch.finish, once every item has run
	}
	if title, ok, err := obj.str("title"); err != nil {
		return err
	} else if ok {
		if title == "" {
			return errors.New("title is empty")
		}
		if strings.Contains(title, "\n") {
			return errors.New("title has a line break; a title is one line (put the rest in comments)")
		}
		t.Title = title
	}
	if s, ok, err := obj.str("status"); err != nil {
		return err
	} else if ok {
		if !plan.Status(s).Valid() {
			return errors.New(badStatus(s))
		}
		t.Status = plan.Status(s)
	}
	if p, ok, err := obj.str("priority"); err != nil {
		return err
	} else if ok {
		if !plan.Priority(p).Valid() {
			return fmt.Errorf("unknown priority %q (want high, medium or low)", p)
		}
		t.Priority = plan.Priority(p)
	}
	if c, ok, err := obj.nullable("comments"); err != nil {
		return err
	} else if ok {
		if c != nil && t.Kind.InTaskList() && strings.Contains(*c, "\n") {
			return errors.New("comments has a line break; a Task List cell is one line")
		}
		t.Comments = c
	}
	return applyBreakdownFields(obj, doc, t)
}

// applyBreakdownFields sets the Task Breakdown fields obj gives (null clears one).
func applyBreakdownFields(obj object, doc plan.Document, t *plan.Task) error {
	ptrs := []**string{&t.Design, &t.RelevantFiles, &t.Unknowns, &t.Verification}
	for i, name := range plan.FieldNames {
		v, ok, err := obj.nullable(name)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if v != nil {
			if strings.TrimSpace(*v) == "" {
				return fmt.Errorf("%s is empty; send null to clear it", name)
			}
			if t.Kind.Or() == plan.KindTodo {
				return fmt.Errorf("a todo has no Task Breakdown fields; %s is for tasks", name)
			}
			if err := mdplan.CheckField(*v); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			for _, n := range doc.Notes {
				if n.Kind == plan.NoteBreakdown && string(n.TaskID) == t.ID && strings.TrimSpace(n.Body) != "" {
					return fmt.Errorf("task %s's Task Breakdown entry is free text, not fields (note %s, %s): "+
						"edit that note with gad notes update, or empty its body first (gad notes update %s '{\"body\": \"\"}') "+
						"and then set the fields", t.Slug, n.Slug, n.ID, n.ID)
				}
			}
		}
		*ptrs[i] = v
	}
	return nil
}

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
	if phase := argAt(pos, 0); phase == "" || !looksLikeInput(phase) {
		md, err := markdownInput(&env, "")
		switch {
		case err != nil:
			return fail(env, "read stdin: %v", err)
		case md != nil && !plan.ValidID(phase):
			return fail(env, "which phase? gad tasks create <plan>:<phase> < task.md (phase %q not found)", phase)
		case md != nil:
			return createTaskParts(env, *dbPath, *dryRun, phase, md)
		case plan.ValidID(phase):
			return fail(env, "with <plan>:<phase>, gad tasks create wants markdown on stdin, starting with ### <title>; JSON has its own phase_id")
		}
	}
	in, err := readBulk(env, argAt(pos, 0), opCreate)
	if err != nil {
		return fail(env, "%v", err)
	}
	what, id := "phase", ""
	if len(in.items) > 0 {
		id, _, _ = in.items[0].str("phase_id")
		if k, _ := itemKind(in.items[0]); k == plan.KindTodo {
			what = "plan"
			id, _, _ = in.items[0].str("plan_id")
		}
	}
	if !in.wrapped {
		// The single form's checks come before opening the database, as they always have.
		obj := in.items[0]
		if err := obj.checkKeys(createFields...); err != nil {
			return fail(env, "%v", in.itemErr(0, err))
		}
		kind, err := itemKind(obj)
		if err == nil && kind.InTaskList() {
			_, _, err = obj.str("phase_id")
		}
		if err == nil {
			err = requiredFields(obj, kind)
		}
		if err != nil {
			return fail(env, "%v", in.itemErr(0, err))
		}
	}
	return runBatch(env, *dbPath, *dryRun, what, id, in, seeTasks, func(b *batch) ([]plan.StoredTask, error) {
		ids := make([]string, len(in.items))
		for i := range in.items {
			id, err := b.create(i)
			if err != nil {
				return nil, in.itemErr(i, err)
			}
			ids[i] = id
		}
		// After every item, so that one may name a task that a later one adds.
		for i, id := range ids {
			if err := b.block(i, id); err != nil {
				return nil, in.itemErr(i, err)
			}
		}
		if err := b.finish(); err != nil {
			return nil, err
		}
		return b.result(ids)
	})
}

// createTaskParts adds the tasks that were sent as markdown to a phase.
func createTaskParts(env Env, dbPath string, dryRun bool, phaseID string, md []byte) int {
	in, err := readTaskParts(md)
	if err != nil {
		return fail(env, "%v", err)
	}
	return runBatch(env, dbPath, dryRun, "phase", phaseID, in, seeTasks, func(b *batch) ([]plan.StoredTask, error) {
		ids := make([]string, len(in.parts))
		for i := range in.parts {
			id, err := b.createPart(i, phaseID)
			if err != nil {
				return nil, in.itemErr(i, err)
			}
			ids[i] = id
		}
		// After every task, so that one may name a task that a later one adds.
		for i, id := range ids {
			err := b.block(i, id)
			if err == nil {
				err = b.createdPart(i, id)
			}
			if err != nil {
				return nil, in.itemErr(i, err)
			}
		}
		if err := b.finish(); err != nil {
			return nil, err
		}
		return b.result(ids)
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
	case len(pos) == 1 && plan.ValidID(pos[0]):
		id = pos[0]
	case len(pos) == 1:
		arg = pos[0]
	}
	md, err := markdownInput(&env, arg)
	if err != nil {
		return fail(env, "read stdin: %v", err)
	}
	var in bulkInput
	if md != nil {
		if in, err = readTaskParts(md); err == nil {
			for i, p := range in.parts {
				switch {
				case id != "" && len(in.parts) == 1 && p.ID != "" && p.ID != id:
					err = fmt.Errorf("<stdin>: this is task %s, not %s", p.ID, id)
				case id == "" && len(in.parts) == 1 && p.ID != "":
					id = p.ID
				case p.ID == "" && (id == "" || len(in.parts) > 1):
					err = in.itemErr(i, errors.New("which task? Its first line has no ID. Read the task with gad tasks get <task> --markdown, and send that back with your changes"))
				}
			}
		}
	} else {
		in, err = readBulk(env, arg, opUpdate)
	}
	if errors.Is(err, errNoInput) && id == "" {
		return usageError(env, "tasks update: want <task-id> [json], or a body with several tasks on stdin")
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	switch {
	case in.wrapped && id != "":
		return usageError(env, "tasks update: a body with several tasks takes no <task-id>; each item has its id")
	case !in.wrapped && id == "":
		return usageError(env, "tasks update: want <task-id> [json], or a body with several tasks")
	case !in.wrapped:
		in.ids[0] = id // an id in the object must equal it (it can't be updated)
	}
	first := id
	if first == "" && len(in.ids) > 0 {
		first = in.ids[0]
	}
	return runBatch(env, *dbPath, *dryRun, "task", first, in, seeTasks, func(b *batch) ([]plan.StoredTask, error) {
		b.takeOver = *takeOver
		for i := range in.items {
			update := b.update
			if in.parts != nil {
				update = b.updatePart
			}
			if err := update(i); err != nil {
				return nil, in.itemErr(i, err)
			}
		}
		if err := b.finish(); err != nil {
			return nil, err
		}
		return b.result(in.ids)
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
	var in bulkInput
	var err error
	if len(pos) == 0 {
		if in, err = readBulk(env, "", opDelete); errors.Is(err, errNoInput) || (err == nil && !in.wrapped) {
			return usageError(env, "tasks delete: want <task-id>…, or a body with a tasks list on stdin")
		}
	} else {
		in, err = idsInput(pos)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	first := ""
	if len(in.ids) > 0 {
		first = in.ids[0]
	}
	return runBatch(env, *dbPath, *dryRun, "task", first, in, seeNothing, func(b *batch) ([]plan.StoredTask, error) {
		deleted := make([]plan.StoredTask, len(in.items))
		for i := range in.items {
			t, err := b.remove(i)
			if err != nil {
				return nil, in.itemErr(i, err)
			}
			deleted[i] = t
		}
		return deleted, b.finish()
	})
}

// runBatch opens the database and runs fn on a batch in one store.Update (store.DryRun with
// --dry-run), then prints the tasks it returns. The output is encoded before the commit and
// written after it; if the write fails, hint says how to see the saved result. what and id name
// the missing thing when there's no database.
func runBatch(env Env, dbPath string, dryRun bool, what, id string, in bulkInput,
	hint func([]plan.StoredTask) string, fn func(*batch) ([]plan.StoredTask, error),
) int {
	st, code := openFor(env, dbPath, what, id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var tasks []plan.StoredTask
	var out *bytes.Buffer
	var b *batch
	err := transact(ctx, st, dryRun, func(tx *store.Tx) (err error) {
		b = newBatch(ctx, tx, env, in)
		if tasks, err = fn(b); err != nil {
			return err
		}
		out, err = encoded(encodeTasks(in, tasks))
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	for _, say := range b.said {
		fmt.Fprintln(env.Stderr, say()) //nolint:errcheck // stderr: nowhere left to report a failed write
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

// findPhase returns the index of the phase with the given ID, or -1.
func findPhase(doc plan.Document, id string) int {
	for i, ph := range doc.Phases {
		if ph.ID == id {
			return i
		}
	}
	return -1
}

// nextTodoSlug returns todo-<n+1>, where n is the highest to-do number in the plan.
func nextTodoSlug(doc plan.Document) string {
	max := 0
	for _, t := range doc.Tasks {
		if rest, ok := strings.CutPrefix(t.Slug, "todo-"); ok {
			if n, err := strconv.Atoi(rest); err == nil && n > max {
				max = n
			}
		}
	}
	return fmt.Sprintf("todo-%d", max+1)
}
