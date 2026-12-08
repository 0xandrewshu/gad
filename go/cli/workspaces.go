package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"gad/internal/ops"

	"gad/internal/gitrepo"
	"gad/internal/store"
)

// The workspaces commands show where gad was run. gad adds a workspace itself, at the first write from there, so there's no create, update or delete.

// workspaceOut is a workspace as printed.
type workspaceOut struct {
	store.Workspace
	Exists *bool `json:"exists"` // if it's still there; nil for another machine's
}

// runListWorkspaces prints the workspaces of the repo it's run in, last used first.
func runListWorkspaces(env Env, args []string) int {
	fs := newFlagSet(env, "gad workspaces list")
	dbPath := dbFlag(env, fs)
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "workspaces list: takes no arguments")
	}
	in := ops.WorkspacesInput{Repos: env.repoNames(*allRepos)}
	if env.remoteFor(*dbPath) {
		return env.remoteWorkspaces("/api/v1/workspaces", url.Values{"repo": in.Repos}, true)
	}
	if st, err := openExisting(env, *dbPath); errors.Is(err, errNoDB) { // no database yet means no workspaces
		return env.printWorkspaces(nil, true)
	} else if err != nil {
		return fail(env, "%v", err)
	} else {
		st.Close() //nolint:errcheck // only read from: nothing to lose
	}
	all, code, ok := viewOp(env, *dbPath, "workspace", "", ops.Workspaces, in)
	if !ok {
		return code
	}
	return env.printWorkspaces(all, true)
}

// runGetWorkspace prints one workspace, or several as a list, in argument order.
func runGetWorkspace(env Env, args []string) int {
	fs := newFlagSet(env, "gad workspaces get")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "workspaces get: want one or more <workspace>, an ID or slug of gad workspaces list")
	}
	if env.remoteFor(*dbPath) {
		return env.remoteWorkspaces("/api/v1/workspaces/"+joinRefs(pos), nil, len(pos) > 1)
	}
	if st, err := openExisting(env, *dbPath); errors.Is(err, errNoDB) {
		return fail(env, "workspace not found: %s (no database at %s)", pos[0], *dbPath)
	} else if err != nil {
		return fail(env, "%v", err)
	} else {
		st.Close() //nolint:errcheck // only read from: nothing to lose
	}
	out, code, ok := viewOp(env, *dbPath, "workspace", "", ops.Workspaces, ops.WorkspacesInput{Refs: pos})
	if !ok {
		return code
	}
	return env.printWorkspaces(out, len(pos) > 1)
}

// remoteWorkspaces prints the workspaces a server returns, with exists for those of this machine, which only it can
// look at.
func (env Env) remoteWorkspaces(path string, q url.Values, list bool) int {
	got, code, ok := fetchServer[struct {
		Workspaces []store.Workspace `json:"workspaces"`
		Workspace  *store.Workspace  `json:"workspace"`
	}](env, call{method: http.MethodGet, path: path, query: q})
	if !ok {
		return code
	}
	if got.Workspace != nil {
		got.Workspaces = []store.Workspace{*got.Workspace}
	}
	return env.printWorkspaces(got.Workspaces, list)
}

// printWorkspaces prints {"workspaces": […]}, or {"workspace": {…}} for a single one.
func (env Env) printWorkspaces(ws []store.Workspace, list bool) int {
	out := make([]workspaceOut, 0, len(ws))
	here := env.onThisMachine()
	for _, w := range ws {
		out = append(out, workspaceOut{Workspace: w, Exists: env.workspaceExists(w, here(w))})
	}
	var doc any = map[string]any{"workspaces": out}
	if !list {
		doc = map[string]any{"workspace": out[0]}
	}
	return output(env, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(doc)
	})
}

// workspaceExists looks if the directory is still a checkout of the repo, and has the branch. It's nil for
// another machine's workspace (here is false), which can't be looked at from here.
func (env Env) workspaceExists(w store.Workspace, here bool) *bool {
	if !here {
		return nil
	}
	dir := w.Directory
	if rest, ok := strings.CutPrefix(dir, "~"); ok {
		dir = strings.TrimRight(env.Getenv("HOME"), "/") + rest
	}
	r := env.repoAt(dir)
	ok := r.Worktree == dir && (r.Name == w.Repo || r.Folder == w.Repo) && (w.Branch == nil || *w.Branch == r.Branch || gitrepo.HasBranch(dir, *w.Branch))
	return &ok
}
