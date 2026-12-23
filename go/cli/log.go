package cli

import (
	"net/http"
	"net/url"

	"gad/internal/ops"
)

// runCreateLog adds a Work Log entry to a plan outside a task's finish: gad log create <plan> '{"task", "body"}'. It
// prints the entry as gad notes create does.
func runCreateLog(env Env, args []string) int {
	fs := newFlagSet(env, "gad log create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 || len(pos) > 2 {
		return usageError(env, `log create: want <plan> and {"task", "body"}, as an argument or on stdin`)
	}
	planRef := pos[0]
	if env.remoteFor(*dbPath) {
		body, argument, err := remoteInput(env, argAt(pos, 1))
		if err != nil {
			return failInput(env, err, wantJSON)
		}
		return env.callServer(call{
			method: http.MethodPost, path: "/api/v1/plans/" + url.PathEscape(planRef) + "/log", body: body, argument: argument, dryRun: *dryRun,
			hint: "to see the result: gad plans render " + planRef + ` --section "Work Log"`,
		})
	}
	data, name, err := readInput(env, argAt(pos, 1))
	if err != nil {
		return failInput(env, err, wantJSON)
	}
	in, err := ops.LogItem(planRef, data, name)
	if err != nil {
		return fail(env, "%v", err)
	}
	if err := env.refs.items(&in); err != nil {
		return fail(env, "%v", err)
	}
	id, _, _ := in.Items[0].Str("plan_id")
	return runNoteBatch(env, *dbPath, *dryRun, "plan", id, in, seeNotes, ops.CreateNotes)
}

// notesGoing is the warning every gad notes command prints: it's the old name, kept for one release.
const notesGoing = `gad notes is the old name, and goes in a later release: set Project Background and Agent Instructions with ` +
	`gad plans update <plan> '{"background": "…", "instructions": "…"}', and add a Work Log entry with gad log create <plan>`
