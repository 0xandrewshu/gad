package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"gad/internal/gitrepo"
	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// `tasks start` and `tasks finish`: the rules for working on a task, said by gad when they're
// needed, so that an agent that never opens a plan's file follows them too.

// runStartTask puts a task in progress, as `runs start` does, and prints what to do.
func runStartTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks start")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	takeOver := takeOverFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "tasks start: want one <task>, such as 2026-12-01-demo:1.2")
	}
	if code := notQuestion(env, pos[0]); code != ExitOK {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.callServer(call{
			method: http.MethodPost, path: "/api/v1/tasks/" + url.PathEscape(pos[0]) + "/start",
			query: takeOverQuery(*takeOver), dryRun: *dryRun, hint: "to see it: gad tasks get " + pos[0],
		})
	}
	return writeOp(env, *dbPath, *dryRun, "task", pos[0], "to see it: gad tasks get "+pos[0],
		ops.StartTask, ops.TaskStartInput{ID: pos[0], TakeOver: *takeOver}, indented)
}

// notQuestion refuses a question or an action (p:B1), which isn't started and finished as a task.
func notQuestion(env Env, ref string) int {
	if _, slug, _ := strings.Cut(ref, ":"); plan.ValidBlockerNumber(slug) {
		return fail(env, "%s isn't a task. For a question that the user sent back: gad runs start %s", ref, ref)
	}
	return ExitOK
}

// runFinishTask completes a task with its Work Log entry, and prints the next one.
func runFinishTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks finish")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	takeOver := takeOverFlag(fs)
	log := fs.String("log", "", "the Work Log entry: what changed, and how it was checked; - reads it from stdin")
	commit := fs.String("commit", "", "the commit that has the work, when it isn't the one checked out")
	noCode := fs.Bool("no-code", false, "the work isn't in this repo's code")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "tasks finish: want one <task>, such as 2026-12-01-demo:1.2")
	}
	if *noCode && flagSet(fs, "commit") {
		return usageError(env, "tasks finish: give --commit or --no-code, not both")
	}
	if code := notQuestion(env, pos[0]); code != ExitOK {
		return code
	}
	text := *log
	if text == "-" {
		data, err := io.ReadAll(env.Stdin)
		if err != nil {
			return fail(env, "%v", err)
		}
		text = string(data)
	}
	if text = strings.TrimSpace(text); text == "" {
		return usageError(env, `tasks finish: needs --log "…", the task's Work Log entry: what changed, how you checked it, and what the next agent has to know`)
	}
	if err := env.setWorkCommit(*commit, flagSet(fs, "commit"), *noCode); err != nil {
		return fail(env, "%v", err)
	}
	if env.remoteFor(*dbPath) {
		return env.callServer(call{
			method: http.MethodPost, path: "/api/v1/tasks/" + url.PathEscape(pos[0]) + "/finish",
			query: takeOverQuery(*takeOver), body: []byte(text), dryRun: *dryRun, hint: "to see it: gad tasks get " + pos[0], stderrLast: true,
		})
	}
	var after string
	code = writeOp(env, *dbPath, *dryRun, "task", pos[0], "to see it: gad tasks get "+pos[0],
		ops.FinishTask, ops.TaskFinishInput{ID: pos[0], Log: text, TakeOver: *takeOver},
		func(w io.Writer, out ops.TaskFinishOutput) error {
			after = out.Say
			return encodeIndented(out.Finished)(w)
		})
	if code == ExitOK {
		fmt.Fprintln(env.Stderr, after) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return code
}

// setWorkCommit makes the command's change name the commit that has the work: the one checked out, the one given, or with
// noCode none. With uncommitted changes the one checked out is from before the work, so that's refused.
func (env Env) setWorkCommit(rev string, given, noCode bool) error {
	r := env.repoAt(".")
	commit := r.Commit
	switch {
	case given && r.Worktree == "":
		return errors.New("--commit: this isn't a git repo")
	case given:
		if commit = gitrepo.Commit(r.Worktree, rev); commit == "" {
			return fmt.Errorf("--commit: there's no commit %q in this repo", rev)
		}
	case noCode:
		commit = ""
	case r.Worktree != "":
		if files := gitrepo.Uncommitted(r.Worktree); len(files) > 0 {
			return fmt.Errorf("%s has uncommitted changes (%s), so the commit that has the work isn't there yet. Commit them, and run this again. "+
				"If they aren't this task's, name the commit that has its work (--commit HEAD, or a hash). If the task has no code, use --no-code",
				tildeHome(r.Worktree, env.Getenv("HOME")), someOf(files, 3))
		}
	}
	if env.change != nil && env.change.Place != nil {
		place := env.change.Place
		env.change.Place = func() store.Place { p := place(); p.Commit = commit; return p }
	}
	return nil
}

// someOf names the first n of items, and says how many more there are.
func someOf(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:n], ", "), len(items)-n)
}

// takeOverQuery is --take-over in a call's query.
func takeOverQuery(takeOver bool) url.Values {
	if takeOver {
		return url.Values{"take_over": {"1"}}
	}
	return nil
}
