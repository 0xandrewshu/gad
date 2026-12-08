package cli

import (
	"io"
	"net/http"
	"net/url"

	"gad/internal/ops"
	"gad/internal/plan"
)

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// runNextTask prints the task to work on next in a plan (ops.Next), or with no <plan-id>, in each
// plan (ops.NextAll). It's a write: it brings 🚫 statuses up to date first, and says so on stderr.
func runNextTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks next")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	planStatus := planStatusFlag(fs)
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "tasks next: want at most one <plan-id>")
	}
	if !validPlanStatus(*planStatus) {
		return usageError(env, "tasks next: --plan-status %q: want %s or all", *planStatus, joinStatuses())
	}
	if len(pos) == 0 && env.remoteFor(*dbPath) {
		q := url.Values{"plan_status": {*planStatus}, "repo": env.repoNames(*allRepos)}
		return env.callServer(call{method: http.MethodPost, path: "/api/v1/next", query: q, dryRun: *dryRun, hint: "to see the result: gad tasks next"})
	}
	if len(pos) == 0 {
		return runNextAll(env, *dbPath, *dryRun, *planStatus, env.repoNames(*allRepos))
	}
	if flagSet(fs, "plan-status") {
		return usageError(env, "tasks next: --plan-status is for picking across plans; drop it, or the <plan-id>")
	}
	if *allRepos {
		return usageError(env, "tasks next: --all-repos is for picking across plans; drop it, or the <plan-id>")
	}
	if env.remoteFor(*dbPath) {
		return env.callServer(call{
			method: http.MethodPost, path: "/api/v1/plans/" + url.PathEscape(pos[0]) + "/next", dryRun: *dryRun,
			hint: "to see the result: gad tasks next " + pos[0],
		})
	}
	return writeOp(env, *dbPath, *dryRun, "plan", pos[0], "to see the result: gad tasks next "+pos[0], ops.Next, ops.NextInput{PlanID: pos[0]}, plan.EncodeNextTask)
}

// runNextAll is `tasks next` with no <plan-id> (ops.NextAll). No database yet means no plans.
func runNextAll(env Env, dbPath string, dryRun bool, planStatus string, repos []string) int {
	if ok, code := hasDatabase(env, dbPath); code != ExitOK {
		return code
	} else if !ok {
		return output(env, func(w io.Writer) error { return plan.EncodeNextAll(w, plan.NextAll{}) })
	}
	return writeOp(env, dbPath, dryRun, "database", dbPath, "to see the result: gad tasks next", ops.NextAll, ops.NextAllInput{PlanStatus: planStatus, Repos: repos}, plan.EncodeNextAll)
}
