package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The phases commands mirror the notes commands (notes.go): the same input forms, errors and
// output shapes. A phase is one `|| **Phase <slug>: <title>** ||||` row of the Task List.
//
// Two rules of their own:
// changing a phase's slug renumbers its tasks (2.1 becomes 3.1 under phase 3), and deleting a
// phase that has tasks is refused unless --force, which deletes the tasks too.

// runListPhases prints a plan's phases in Task List order (by label: 2B before 10).
func runListPhases(env Env, args []string) int {
	fs := newFlagSet(env, "gad phases list")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "phases list: want exactly one <plan-id>")
	}
	if env.remoteFor(*dbPath) {
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/plans/" + url.PathEscape(pos[0]) + "/phases"})
	}
	list, code, ok := viewOp(env, *dbPath, "plan", pos[0], ops.ListPhases, ops.PlanGetInput{ID: pos[0]})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.EncodePhaseList(w, list) })
}

// runGetPhase prints one phase, or several as a phase list, in argument order.
func runGetPhase(env Env, args []string) int {
	fs := newFlagSet(env, "gad phases get")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "phases get: want one or more <phase-id>")
	}
	in, err := idsInputFor(pos, "phases", "phase")
	if err != nil {
		return fail(env, "%v", err)
	}
	if env.remoteFor(*dbPath) {
		return env.remoteGet("phases", pos)
	}
	list, code, ok := viewOp(env, *dbPath, "phase", pos[0], ops.GetPhases, ops.IDsGetInput{IDs: pos})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return ops.EncodePhases(w, list, in.List) })
}

// runCreatePhase adds one phase, or every phase in a {"phases": […]} body, and prints them.
func runCreatePhase(env Env, args []string) int {
	fs := newFlagSet(env, "gad phases create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "phases create: want at most one JSON object")
	}
	if env.remoteFor(*dbPath) {
		return env.remoteCreate("phases", argAt(pos, 0), *dryRun)
	}
	in, err := readItems(env, argAt(pos, 0), "phases", "phase")
	if err != nil {
		return failInput(env, err, wantJSON)
	}
	id := ""
	if len(in.Items) > 0 {
		id, _, _ = in.Items[0].Str("plan_id")
	}
	return runPhaseBatch(env, *dbPath, *dryRun, "plan", id, in, seePhases, ops.CreatePhases)
}

// runUpdatePhase changes the fields given for one phase (`phases update <phase-id> [json]`), or
// runUpdatePhase changes the fields given for one phase (`phases update <phase-id> [json]`), or
// for every phase in a body (`phases update [body]`), and prints them.
func runUpdatePhase(env Env, args []string) int {
	fs := newFlagSet(env, "gad phases update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.remoteUpdate(pos, "phases", "phase", "phase", *dryRun)
	}
	if len(pos) > 2 {
		return usageError(env, "phases update: want <phase-id> [json], or a body with several phases")
	}
	var id, arg string
	switch {
	case len(pos) == 2:
		id, arg = pos[0], pos[1]
	case len(pos) == 1 && plan.ValidID(pos[0]):
		id = pos[0]
	case len(pos) == 1:
		arg = pos[0]
	}
	in, err := readItems(env, arg, "phases", "phase")
	if errors.Is(err, errNoInput) && id == "" {
		return usageError(env, "phases update: want <phase-id> [json], or a body with several phases on stdin")
	}
	if err != nil {
		return failInput(env, err, wantFields)
	}
	first, err := ops.UpdateItems(&in, id, "phases", "phase")
	if err != nil {
		return failOp(env, err)
	}
	return runPhaseBatch(env, *dbPath, *dryRun, "phase", first, in, seePhases, ops.UpdatePhases)
}

// runDeletePhase deletes the phases given as IDs, or in a body on stdin (`phases list` output
// works), and prints them as they were, so `phases create` can restore them. A phase with tasks
// is refused unless --force; then its tasks are deleted too and printed under "tasks".
func runDeletePhase(env Env, args []string) int {
	fs := newFlagSet(env, "gad phases delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	force := fs.Bool("force", false, "delete a phase's tasks with it, instead of refusing a phase that has tasks")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.remoteDeleteWith(pos, "phases", "phase", *dryRun, url.Values{"with_tasks": {boolQuery(*force)}})
	}
	var in ops.BulkInput
	var err error
	if len(pos) == 0 {
		if in, err = readItems(env, "", "phases", "phase"); errors.Is(err, errNoInput) || (err == nil && !in.Wrapped) {
			return usageError(env, "phases delete: want <phase-id>…, or a body with a phases list on stdin")
		}
	} else {
		in, err = idsInputFor(pos, "phases", "phase")
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	in.List = in.List || *force // --force output may carry tasks, which only the list form has
	first := ""
	if len(in.IDs) > 0 {
		first = in.IDs[0]
	}
	return runPhaseBatch(env, *dbPath, *dryRun, "phase", first, in, func(plan.PhaseList) string { return lostDeletes },
		func(b *ops.PhaseBatch) (plan.PhaseList, error) { return ops.DeletePhases(b, *force) })
}

// runPhaseBatch is runBatch for phases: fn runs on a phaseBatch in one store.Update (store.DryRun
// with --dry-run), and the phases it returns are printed after the commit.
func runPhaseBatch(env Env, dbPath string, dryRun bool, what, id string, in ops.BulkInput,
	hint func(plan.PhaseList) string, fn func(*ops.PhaseBatch) (plan.PhaseList, error),
) int {
	st, code := openFor(env, dbPath, what, id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var list plan.PhaseList
	var out *bytes.Buffer
	err := transact(ctx, st, dryRun, func(tx *store.Tx) (err error) {
		if list, err = fn(ops.NewPhaseBatch(ctx, tx, in, env.newID)); err != nil {
			return err
		}
		out, err = encoded(func(w io.Writer) error { return ops.EncodePhases(w, list, in.List) })
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if code := writeSaved(env, out, !dryRun, hint(list)); code != ExitOK {
		return code
	}
	return dryRunNote(env, dryRun)
}

// seePhases is the hint after a saved create or update whose output couldn't be written.
func seePhases(l plan.PhaseList) string {
	if len(l.Phases) <= 5 {
		ids := make([]string, len(l.Phases))
		for i, p := range l.Phases {
			ids[i] = p.ID
		}
		return "to see the result: gad phases get " + strings.Join(ids, " ")
	}
	var plans []string
	for _, p := range l.Phases {
		if !slices.Contains(plans, p.PlanID) {
			plans = append(plans, p.PlanID)
		}
	}
	return "to see the result: gad phases list <plan-id>, for plan " + strings.Join(plans, ", ")
}
