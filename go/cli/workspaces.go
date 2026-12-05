package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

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
	all, err := allWorkspaces(env, *dbPath)
	if err != nil && !errors.Is(err, errNoDB) { // no database yet means no workspaces
		return fail(env, "%v", err)
	}
	repos := env.repoNames(*allRepos)
	all = slices.DeleteFunc(all, func(w store.Workspace) bool { return !store.InRepo(&w.Repo, repos) })
	slices.SortStableFunc(all, func(a, b store.Workspace) int {
		return cmp.Compare(lastUsed(b), lastUsed(a))
	})
	return env.printWorkspaces(all, true)
}

// lastUsed is when a change was last made in the workspace, else when it was added.
func lastUsed(w store.Workspace) string {
	if w.LastUsedAt == nil {
		return w.CreatedAt
	}
	return *w.LastUsedAt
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
	all, err := allWorkspaces(env, *dbPath)
	if errors.Is(err, errNoDB) {
		return fail(env, "workspace not found: %s (no database at %s)", pos[0], *dbPath)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	var out []store.Workspace
	for _, ref := range pos {
		w, err := findWorkspace(all, ref)
		if err != nil {
			return fail(env, "%v", err)
		}
		if slices.ContainsFunc(out, func(o store.Workspace) bool { return o.ID == w.ID }) {
			return fail(env, "workspace %s is given more than once", ref)
		}
		out = append(out, w)
	}
	return env.printWorkspaces(out, len(pos) > 1)
}

// allWorkspaces reads every workspace from the database at path. It's errNoDB when there's none.
func allWorkspaces(env Env, path string) (all []store.Workspace, err error) {
	st, err := openExisting(env, path)
	if err != nil {
		return nil, err
	}
	defer st.Close() //nolint:errcheck // read-only
	ctx := context.Background()
	err = st.View(ctx, func(tx *store.Tx) error {
		all, err = tx.Workspaces(ctx)
		return err
	})
	return all, err
}

// findWorkspace finds a workspace by its ID or slug.
func findWorkspace(all []store.Workspace, ref string) (store.Workspace, error) {
	for _, w := range all {
		if w.ID == ref || w.Slug == ref {
			return w, nil
		}
	}
	return store.Workspace{}, fmt.Errorf("workspace not found: %s (gad workspaces list --all-repos shows them)", ref)
}

// printWorkspaces prints {"workspaces": […]}, or {"workspace": {…}} for a single one.
func (env Env) printWorkspaces(ws []store.Workspace, list bool) int {
	out := make([]workspaceOut, 0, len(ws))
	for _, w := range ws {
		out = append(out, workspaceOut{Workspace: w, Exists: env.workspaceExists(w)})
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
// another machine's workspace, which can't be looked at from here.
func (env Env) workspaceExists(w store.Workspace) *bool {
	if env.Hostname == nil {
		return nil
	}
	if host, err := env.Hostname(); err != nil || host != w.Host {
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
