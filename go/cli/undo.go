package cli

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"

	"gad/internal/ops"

	"gad/internal/plan"
	"gad/internal/store"
)

// runUndoChanges takes back what some changes did, and keeps later work: the changes given by ID, or all of
// one session's (--of-session), in one plan or in every plan. The undo is a change too. Later work that's
// in the way stops it, unless --resolve says what to keep.
func runUndoChanges(env Env, args []string) int {
	fs := newFlagSet(env, "gad changes undo")
	dbPath := dbFlag(env, fs) // registers --session too, as the session that undoes
	session := fs.String("of-session", "", "undo everything this session changed")
	byRequest := fs.String("request", "", "undo everything gad changed for this request, by its number")
	how := fs.String("resolve", "", "when later work is in the way: later (keep it, undo the rest) or old (put the old text back)")
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	resolve := store.UndoResolve(*how)
	if resolve != store.UndoStop && resolve != store.UndoLater && resolve != store.UndoOld {
		return usageError(env, "changes undo: --resolve %q: want later or old", *how)
	}
	switch {
	case *byRequest != "" && (*session != "" || len(pos) > 0):
		return usageError(env, "changes undo: --request takes no <change> and no --of-session")
	case *session != "" && len(pos) > 1:
		return usageError(env, "changes undo: --of-session takes one <plan>, or none for every plan")
	case *session == "" && *byRequest == "" && len(pos) == 0:
		return usageError(env, "changes undo: want <change-id>..., or --of-session <id>")
	}
	remote := env.remoteFor(*dbPath)
	for _, id := range pos {
		if remote && *session != "" && ops.IsRef("plan", id) { // the server resolves it
			continue
		}
		if !plan.ValidID(id) || (*session == "" && !slices.Contains(args, id)) { // a plan's name, which is its ID by now
			return usageError(env, "changes undo: a change is named by its ID, as in gad changes list; a <plan> goes with --of-session")
		}
	}
	what, first := "change", argAt(pos, 0)
	if *session != "" {
		what, first = "session", *session
	}
	if *byRequest != "" {
		what, first = "request", *byRequest
	}
	in := ops.UndoInput{Request: *byRequest, Session: *session, Resolve: resolve}
	if *session != "" {
		in.Plan = argAt(pos, 0)
	} else {
		in.IDs = pos
	}
	if remote {
		q := url.Values{"change": in.IDs, "of_session": {in.Session}, "plan": {in.Plan}, "request": {in.Request}, "resolve": {*how}}
		return env.callServer(call{method: http.MethodPost, path: "/api/v1/changes/undo", query: q, dryRun: *dryRun, hint: "to see it: gad changes list", stderrLast: true})
	}
	var res store.UndoResult
	code = refsCommand(env, *dbPath, *dryRun, what, first, "to see it: gad changes list",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			var err error
			if res, err = ops.UndoChanges(ctx, tx, env.deps(), in); err != nil {
				return nil, err
			}
			return encodeIndented(res), nil
		})
	if code == ExitOK || code == ExitSaved {
		_, _ = io.WriteString(env.Stderr, ops.UndoSummary(res, *dryRun))
	}
	return code
}
