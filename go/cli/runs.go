package cli

import (
	"flag"
	"io"
	"net/http"
	"net/url"

	"gad/internal/ops"
	"gad/internal/store"
)

// The log of what agents start on. Its rules are in
// go/internal/store/runs.go.

// takeOverFlag adds --take-over to a command that starts on something.
func takeOverFlag(fs *flag.FlagSet) *bool {
	return fs.Bool("take-over", false, "start on it though another session hasn't finished it; only when the user said so")
}

// runStartRun logs that this session starts on a task or on a question that was sent back, unless another one has and
// hasn't finished. It puts a task in progress.
func runStartRun(env Env, args []string) int {
	fs := newFlagSet(env, "gad runs start")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	takeOver := takeOverFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "runs start: want one <task> or <question>, such as 2026-12-01-demo:1.2")
	}
	if env.remoteFor(*dbPath) {
		q := takeOverQuery(*takeOver)
		if q == nil {
			q = url.Values{}
		}
		q.Set("ref", pos[0])
		return env.callServer(call{method: http.MethodPost, path: "/api/v1/runs", query: q, dryRun: *dryRun, hint: "to see it: gad runs list"})
	}
	return writeOp(env, *dbPath, *dryRun, "task or question", pos[0], "to see it: gad runs list",
		ops.StartRun, ops.RunStartInput{ID: pos[0], TakeOver: *takeOver},
		func(w io.Writer, run *store.Run) error { return encodeIndented(map[string]any{"run": run})(w) })
}

// runListRuns prints the log, newest first: a plan's, or that of every plan of the repo.
func runListRuns(env Env, args []string) int {
	fs := newFlagSet(env, "gad runs list")
	dbPath := dbFlag(env, fs)
	unfinished := fs.Bool("unfinished", false, "only the last start on each thing that isn't finished")
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "runs list: want at most one <plan-id>")
	}
	in := ops.RunsListInput{PlanID: argAt(pos, 0), Unfinished: *unfinished}
	if env.remoteFor(*dbPath) {
		q := url.Values{}
		if *unfinished {
			q.Set("unfinished", "1")
		}
		if len(pos) == 1 {
			q.Set("plan", pos[0])
		} else {
			q["repo"] = env.repoNames(*allRepos)
		}
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/runs", query: q})
	}
	if len(pos) == 0 {
		// No database yet means no runs.
		if ok, code := hasDatabase(env, *dbPath); !ok {
			if code == ExitOK {
				return output(env, encodeIndented(map[string]any{"runs": []store.Run{}}))
			}
			return code
		}
		in.Repos = env.repoNames(*allRepos)
	}
	runs, code, ok := viewOp(env, *dbPath, "plan", argAt(pos, 0), ops.ListRuns, in)
	if !ok {
		return code
	}
	return output(env, encodeIndented(map[string]any{"runs": runs}))
}
