package cli

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"

	"gad/internal/ops"
	"gad/internal/store"
)

// runReplaceText changes a few words of a plan, wherever they are in its markdown, without sending the part that they're in.
func runReplaceText(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans replace")
	dbPath := dbFlag(env, fs)
	forceFlag(env, fs)
	dryRun := dryRunFlag(fs)
	all := fs.Bool("all", false, "replace it everywhere in the plan, also in the Work Log")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 || len(pos) > 2 {
		return usageError(env, `plans replace: want <plan> '{"old": …, "new": …}', or the JSON on stdin`)
	}
	data, name, err := readInput(env, argAt(pos, 1))
	if err != nil {
		return failInput(env, err, `{"old": …, "new": …}, inline or on stdin`)
	}
	old, text, err := ops.ParseReplace(data, name)
	if err != nil {
		return fail(env, "%v", err)
	}
	if env.remoteFor(*dbPath) {
		q := url.Values{"all": {boolQuery(*all)}}
		if name == "<argument>" {
			q.Set("input", "argument")
		}
		return env.callServer(call{
			method: http.MethodPost, path: "/api/v1/plans/" + url.PathEscape(pos[0]) + "/replace", query: q, body: data,
			dryRun: *dryRun, hint: ops.SeePlan(pos[0]),
		})
	}
	st, code := openFor(env, *dbPath, "plan", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var res ops.ReplaceOut
	var out *bytes.Buffer
	err = transact(ctx, st, *dryRun, func(tx *store.Tx) (err error) {
		in := ops.ReplaceInput{PlanID: pos[0], Old: old, New: text, All: *all, DryRun: *dryRun}
		if res, err = ops.ReplaceText(ctx, tx, env.deps(), in); err != nil {
			return err
		}
		out, err = encoded(encodeIndented(res.Replaced))
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	fmt.Fprintln(env.Stderr, res.Summary) //nolint:errcheck // stderr: nowhere left to report a failed write
	if code := writeSaved(env, out, !*dryRun, ops.SeePlanOf(res.Replaced.Slug, res.Replaced.PlanID)); code != ExitOK {
		return code
	}
	return dryRunNote(env, *dryRun)
}
