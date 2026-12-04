package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// `gad tasks move` does in one
// transaction what /plan-spinoff did by hand: it copies a task into a phase of another plan,
// marks the original ⏩, and adds a replaced_by link from the original to the copy, which render
// shows as "Moved to <plan>:<slug>" in the original's Brief comments. The original row stays, so its history and
// Work Log stay true.

// moveFields are the keys a move body may have.
var moveFields = []string{"id", "phase_id", "slug"}

// runMoveTask moves one task to a phase of another plan, `tasks move <task-id> [json]` with
// {"phase_id": …} and an optional slug (default: the phase's next number), or every task in a
// {"tasks": [{"id", "phase_id", "slug"}…]} body (schema/tasks-move.v1.json), in order, all or
// none. It prints each original and its copy as a task list, original first.
func runMoveTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks move")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	usage := `tasks move: want <task-id> [json], with {"phase_id": <a phase of another plan>}, or a body with several tasks`
	if len(pos) > 2 {
		return usageError(env, "%s", usage)
	}
	// One positional is the task ID, unless it's JSON or names a file: then it's a body.
	var id, arg string
	switch {
	case len(pos) == 2:
		id, arg = pos[0], pos[1]
	case len(pos) == 1 && !looksLikeInput(pos[0]):
		id = pos[0]
	case len(pos) == 1:
		arg = pos[0]
	}
	in, err := readItems(env, arg, "tasks", "task")
	if errors.Is(err, errNoInput) {
		return usageError(env, "%s on stdin", usage)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	switch {
	case in.wrapped && id != "":
		return usageError(env, "tasks move: a body with several tasks takes no <task-id>; each item has its id")
	case !in.wrapped && id == "":
		return usageError(env, "%s", usage)
	case !in.wrapped:
		if err := in.items[0].unchanged("id", &id); err != nil {
			return fail(env, "%v", in.itemErr(0, err))
		}
		in.ids[0] = id
		in.items[0] = cloneWith(in.items[0], "id", strconv.Quote(id))
	}
	moves := make([]taskMove, len(in.items))
	seen := map[string]bool{}
	for i, obj := range in.items {
		m, err := moveItem(obj)
		if err == nil && seen[m.id] {
			err = errors.New("this task is moved by an earlier item too")
		}
		if err != nil {
			return fail(env, "%v", in.itemErr(i, err))
		}
		seen[m.id] = true
		moves[i] = m
	}
	first := id
	if first == "" && len(in.ids) > 0 {
		first = in.ids[0]
	}
	var notes []string
	code = refsCommand(env, *dbPath, *dryRun, "task", first, "to see the result: gad tasks get "+strings.Join(in.ids, " "),
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			notes = nil
			var ids []string
			for i, m := range moves {
				cp, note, err := moveTask(ctx, tx, env.newID, m.id, m.phaseID, m.slug)
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				ids, notes = append(ids, m.id, cp), append(notes, note)
			}
			tasks := make([]plan.StoredTask, 0, len(ids))
			for _, x := range ids {
				doc, k, err := txTask(ctx, tx, x)
				if err != nil {
					return nil, err
				}
				stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
				if err != nil {
					return nil, err
				}
				tasks = append(tasks, stored(doc.Tasks[k], stamps))
			}
			return encodeTasks(bulkInput{list: true}, tasks), nil
		})
	// Also when the move was saved and printing it failed: the notes are then all that names the
	// copies.
	if code == ExitOK || code == ExitSaved {
		for _, n := range notes {
			fmt.Fprintln(env.Stderr, n) //nolint:errcheck // stderr: nowhere left to report a failed write
		}
	}
	return code
}

// taskMove is one item of a move: the task, the phase it goes to, and the copy's slug ("" for the
// phase's next number).
type taskMove struct{ id, phaseID, slug string }

// moveItem reads one move item.
func moveItem(obj object) (taskMove, error) {
	var m taskMove
	if err := obj.checkKeys(moveFields...); err != nil {
		return m, err
	}
	var ok bool
	var err error
	if m.id, ok, err = obj.str("id"); err != nil {
		return m, err
	} else if !ok {
		return m, errors.New("id is required: the task to move")
	}
	if m.phaseID, ok, err = obj.str("phase_id"); err != nil {
		return m, err
	} else if !ok {
		return m, errors.New("phase_id is required: the phase of another plan to move the task to")
	}
	if m.slug, _, err = obj.str("slug"); err != nil {
		return m, err
	}
	if !plan.ValidID(m.id) {
		return m, badID(m.id)
	}
	return m, checkItemSchema(obj, "tasks", "move")
}

// moveTask copies task id into phase phaseID of another plan (as slug, or the phase's next
// number), skips the original, links the two (render's "Moved to <plan>:<slug>"), carries its
// open blockers to the copy, repoints blockers in any plan that wait on it, adds a Work Log entry
// to both plans, and saves every plan it touched. It returns the original and the copy as stored, and a line for stderr naming the move.
func moveTask(ctx context.Context, tx *store.Tx, newID func() string, id, phaseID, slug string) (string, string, error) {
	src, i, err := txTask(ctx, tx, id)
	if err != nil {
		return "", "", err
	}
	t := src.Tasks[i]
	switch {
	case t.Kind.Or() == plan.KindTodo:
		return "", "", fmt.Errorf("%s %s is a Future to-do; only a Task List task moves", src.Plan.Slug, t.Slug)
	case t.Status == plan.StatusCompleted || t.Status == plan.StatusSkipped:
		return "", "", fmt.Errorf("%s %s is %s: only open work moves", src.Plan.Slug, t.Slug, t.Status)
	}
	if !plan.ValidID(phaseID) {
		return "", "", fmt.Errorf("phase_id %q isn't a lowercase UUIDv7 or <plan-slug>:<phase>", phaseID)
	}
	dstID, err := tx.PhasePlanID(ctx, phaseID)
	if errors.Is(err, store.ErrNotFound) {
		return "", "", fmt.Errorf("phase not found: %s", phaseID)
	}
	if err != nil {
		return "", "", err
	}
	if dstID == src.Plan.ID {
		return "", "", fmt.Errorf("phase %s is in the task's own plan; to move a task within its plan: gad tasks update %s '{\"phase_id\": \"%s\"}'", phaseID, id, phaseID)
	}
	dst, err := tx.LoadByID(ctx, dstID)
	if err != nil {
		return "", "", err
	}
	ph := dst.Phases[findPhase(dst, phaseID)]
	switch {
	case slug == "":
		slug = plan.NextTaskSlug(dst, ph.Slug)
	case !plan.ValidTaskSlug(slug):
		return "", "", fmt.Errorf("slug %q doesn't look like 1.1 or 2B.3", slug)
	case !strings.HasPrefix(slug, ph.Slug+"."):
		return "", "", fmt.Errorf("slug %s isn't in phase %s (want %s.<n>)", slug, ph.Slug, ph.Slug)
	}
	for _, x := range dst.Tasks {
		if x.Slug == slug {
			return "", "", fmt.Errorf("slug %s is taken in %s by task %s", slug, dst.Plan.Slug, x.ID)
		}
	}

	docs := refPlans{ctx: ctx, tx: tx, docs: map[string]*plan.Document{dst.Plan.ID: &dst, src.Plan.ID: &src}, order: []string{dst.Plan.ID, src.Plan.ID}}
	day, to := tx.Now()[:10], fmt.Sprintf("%s:%s", dst.Plan.Slug, slug)

	from := fmt.Sprintf("Moved from %s:%s", src.Plan.Slug, t.Slug)
	cp := plan.Task{
		ID: newID(), PlanID: dst.Plan.ID, PhaseID: plan.NullID(phaseID), Slug: slug, Title: t.Title,
		Kind: t.Kind.Or(), Status: t.Status, Priority: t.Priority, Comments: &from,
		Design: t.Design, RelevantFiles: t.RelevantFiles, Unknowns: t.Unknowns, Verification: t.Verification,
	}
	dst.Tasks = append(dst.Tasks, cp)

	// Notes stay with the original. A Breakdown entry in free text is a note, not the four fields,
	// so the copy arrives without it: say so.
	for _, n := range src.Notes {
		if n.Kind == plan.NoteBreakdown && string(n.TaskID) == id && strings.TrimSpace(n.Body) != "" {
			tx.Warn("%s:%s: its Task Breakdown entry is free text, which stays there (note %s); copy what %s needs", src.Plan.Slug, t.Slug, n.ID, to)
		}
	}

	// The task's open blockers go with it; the original's are cleared, so its ## Blockers rows
	// show no open wait on a ⏩ task.
	carried := 0
	for k := range src.Blockers {
		b := &src.Blockers[k]
		if b.TaskID != id || b.ClearedAt != nil {
			continue
		}
		dst.Blockers = append(dst.Blockers, plan.Blocker{
			ID: newID(), PlanID: dst.Plan.ID, TaskID: cp.ID, BlockingTaskID: b.BlockingTaskID,
			Title: b.Title, Kind: b.Kind, NotBefore: b.NotBefore,
		})
		now, outcome := tx.Now(), "moved to "+to
		b.ClearedAt, b.Outcome = &now, &outcome
		carried++
	}

	// Blockers in any plan that wait on the original wait on the copy instead.
	waiting, err := tx.PlansWaitingOn(ctx, id)
	if err != nil {
		return "", "", err
	}
	repointed, plans := 0, []string{}
	for _, pid := range waiting {
		doc, err := docs.plan(pid)
		if err != nil {
			return "", "", err
		}
		for k := range doc.Blockers {
			if b := &doc.Blockers[k]; string(b.BlockingTaskID) == id && b.ClearedAt == nil {
				b.BlockingTaskID, b.BlockingTaskRef = plan.NullID(cp.ID), nil
				repointed++
			}
		}
		plans = append(plans, doc.Plan.Slug)
	}

	// The link is the "Moved to <plan>:<slug>": render writes it at the front of the original's
	// Brief comments, so the comments themselves stay as they are.
	src.Tasks[i].Status = plan.StatusSkipped
	src.Links = append(src.Links, plan.Link{
		ID: newID(), PlanID: src.Plan.ID, FromTaskID: plan.NullID(id), ToPlanID: plan.NullID(dst.Plan.ID),
		ToTaskID: plan.NullID(cp.ID), Title: "moved", Kind: plan.LinkReplacedBy,
	})

	// One Work Log entry in each plan, naming the other side. The target's isn't keyed to the
	// copy: a task with a Work Log entry returns from 🚫 to ⌛ rather than ⬜, and the copy
	// hasn't been worked on in its new plan.
	what := ""
	if carried+repointed > 0 {
		what = fmt.Sprintf("; open blockers carried: %d, blockers repointed to %s: %d", carried, to, repointed)
	}
	src.Notes = append(src.Notes, plan.Note{
		ID: newID(), PlanID: src.Plan.ID, TaskID: plan.NullID(id), Title: "Task " + t.Slug, Kind: plan.NoteLog,
		Body: fmt.Sprintf("- **%s ⏩ (%s)**: moved to %s with `gad tasks move`%s.", t.Slug, day, to, what),
	})
	src.SortNotes()
	dst.Notes = append(dst.Notes, plan.Note{
		ID: newID(), PlanID: dst.Plan.ID, Kind: plan.NoteLog,
		Body: fmt.Sprintf("- **Moved in (%s)**: %s:%s (%s) is now %s, with `gad tasks move`%s.", day, src.Plan.Slug, t.Slug, t.Title, slug, what),
	})
	dst.SortNotes()

	// The target first, since everything else names the copy; the original's plan last, since
	// once it's ⏩ a blocker still waiting on it would count as satisfied and unblock its task.
	order := []string{dst.Plan.ID}
	for _, pid := range docs.order {
		if pid != dst.Plan.ID && pid != src.Plan.ID {
			order = append(order, pid)
		}
	}
	for _, pid := range append(order, src.Plan.ID) {
		doc := docs.docs[pid]
		if _, err := tx.SaveByID(ctx, *doc); err != nil {
			return "", "", fmt.Errorf("%s: %w", doc.Plan.Slug, err)
		}
	}

	note := fmt.Sprintf("moved %s:%s to %s (%s ⏩, replaced_by link added)", src.Plan.Slug, t.Slug, to, t.Slug)
	if carried > 0 {
		note += "; carried " + count(carried, "open blocker")
	}
	if repointed > 0 {
		note += fmt.Sprintf("; repointed %s waiting on it, in %s", count(repointed, "blocker"), strings.Join(plans, ", "))
	}
	return cp.ID, note, nil
}

// count is "1 blocker", "2 blockers".
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
