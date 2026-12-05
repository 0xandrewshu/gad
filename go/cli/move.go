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

// moveTask moves a task as store's MoveTask does, with the command's IDs.
func moveTask(ctx context.Context, tx *store.Tx, newID func() string, id, phaseID, slug string) (string, string, error) {
	return tx.MoveTask(ctx, newID, id, phaseID, slug)
}

// count is "1 blocker", "2 blockers".
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
