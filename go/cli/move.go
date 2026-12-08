package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// `gad tasks move` does in one
// transaction what /plan-spinoff did by hand: it copies a task into a phase of another plan,
// marks the original ⏩, and adds a replaced_by link from the original to the copy, which render
// shows as "Moved to <plan>:<slug>" in the original's Brief comments. The original row stays, so its history and
// Work Log stay true.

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
	if env.remoteFor(*dbPath) {
		body, argument, err := remoteInput(env, arg)
		if errors.Is(err, errNoInput) {
			return usageError(env, "%s on stdin", usage)
		}
		if err != nil {
			return fail(env, "%v", err)
		}
		c := call{
			method: http.MethodPost, path: "/api/v1/tasks/move", body: body, argument: argument, dryRun: *dryRun,
			hint: "to see the result: gad tasks get <task-id>", stderrLast: true,
		}
		if id != "" {
			c.path, c.hint = "/api/v1/tasks/"+url.PathEscape(id)+"/move", "to see the result: gad tasks get "+id
		}
		return env.callServer(c)
	}
	in, err := readItems(env, arg, "tasks", "task")
	if errors.Is(err, errNoInput) {
		return usageError(env, "%s on stdin", usage)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	switch {
	case in.Wrapped && id != "":
		return usageError(env, "tasks move: a body with several tasks takes no <task-id>; each item has its id")
	case !in.Wrapped && id == "":
		return usageError(env, "%s", usage)
	}
	moves, err := ops.MoveInput(&in, id)
	if err != nil {
		return fail(env, "%v", err)
	}
	first := id
	if first == "" && len(in.IDs) > 0 {
		first = in.IDs[0]
	}
	var notes []string
	code = refsCommand(env, *dbPath, *dryRun, "task", first, "to see the result: gad tasks get "+strings.Join(in.IDs, " "),
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			var tasks []plan.StoredTask
			var err error
			if tasks, notes, err = ops.MoveTasks(ctx, tx, in, env.newID, moves); err != nil {
				return nil, err
			}
			return encodeTasks(ops.BulkInput{List: true}, tasks), nil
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
