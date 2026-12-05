package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gad/internal/gitrepo"
	"gad/internal/plan"
)

// wsWorld is a home directory with the git repo code/shop and its worktree code/shop-search, and a database.
type wsWorld struct {
	t                    *testing.T
	home, db, main, tree string
}

func newWSWorld(t *testing.T) wsWorld {
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX"} {
		t.Setenv(k, "") // puts the old value back after the test
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := wsWorld{t: t, home: home, db: filepath.Join(home, "gad.db"), main: filepath.Join(home, "code", "shop"), tree: filepath.Join(home, "code", "shop-search")}
	if err := os.MkdirAll(w.main, 0o755); err != nil {
		t.Fatal(err)
	}
	w.git(w.main, "init", "-q", "-b", "main")
	w.git(w.main, "commit", "-q", "--allow-empty", "-m", "one")
	w.git(w.main, "worktree", "add", "-q", w.tree, "-b", "feat/search")
	return w
}

func (w wsWorld) git(dir string, args ...string) string {
	w.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// env is gad run in dir on host.
func (w wsWorld) env(dir, host string) (Env, *bytes.Buffer, *bytes.Buffer) {
	env, out, errb := provEnv(map[string]string{"GAD_SESSION": "human", "HOME": w.home}, w.home)
	env.Hostname = func() (string, error) { return host, nil }
	env.Getwd = func() (string, error) { return dir, nil }
	env.Repo = func(d string) gitrepo.Repo {
		if !filepath.IsAbs(d) {
			d = filepath.Join(dir, d)
		}
		return gitrepo.Find(d)
	}
	return env, out, errb
}

func (w wsWorld) run(dir string, args ...string) string {
	w.t.Helper()
	env, out, errb := w.env(dir, "mac")
	if code := Run(env, append(args, "--db", w.db)); code != ExitOK {
		w.t.Fatalf("%v: exit %d: %s", args, code, errb)
	}
	return out.String()
}

func decode[T any](t *testing.T, s string) (v T) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("%v\n%s", err, s)
	}
	return v
}

type wsList struct {
	Workspaces []workspaceOut `json:"workspaces"`
}

// TestWorkspaces: every write records the checkout it ran in, with its commit: the main one, a worktree, two
// branches in one folder, a detached HEAD, a rebase, and no repo at all.
func TestWorkspaces(t *testing.T) {
	w := newWSWorld(t)
	p := decode[plan.Document](t, w.run(w.main, "plans", "create", `{"title": "Search", "slug": "search"}`)).Plan.ID
	title := func(dir, s string) { t.Helper(); w.run(dir, "plans", "update", p, `{"title": "`+s+`"}`) }
	one := w.git(w.main, "rev-parse", "HEAD")

	title(filepath.Join(w.tree), "in the worktree")
	w.git(w.main, "switch", "-q", "-c", "fix/b")
	w.git(w.main, "commit", "-q", "--allow-empty", "-m", "two")
	two := w.git(w.main, "rev-parse", "HEAD")
	title(w.main, "another branch")
	w.git(w.main, "switch", "-q", "--detach")
	title(w.main, "detached")
	title(w.home, "outside a repo")
	// A rebase that waits for the user: HEAD is detached, at the commit it's rebased onto.
	if err := os.WriteFile(filepath.Join(w.home, "edit.sh"), []byte("#!/bin/sh\necho break > \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.git(w.tree, "-c", "sequence.editor="+filepath.Join(w.home, "edit.sh"), "rebase", "-q", "-i", "fix/b")
	title(w.tree, "during a rebase")

	list := decode[ChangeList](t, w.run(w.main, "changes", "list", p))
	want := [][2]string{
		{"mac_code-shop_main", one},
		{"mac_code-shop-search_feat-search", one},
		{"mac_code-shop_fix-b", two},
		{"mac_code-shop_detached", two},
		{"", ""},
		{"mac_code-shop-search_feat-search", two},
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	if len(list.Changes) != len(want) {
		t.Fatalf("%d changes, want %d", len(list.Changes), len(want))
	}
	for i, c := range list.Changes {
		if got := [2]string{str(c.WorkspaceRef), str(c.CommitHash)}; got != want[i] {
			t.Errorf("change %d: made in %v, want %v", i, got, want[i])
		}
	}
	checkSchema(t, "changes.v1.json", w.run(w.main, "changes", "list", p))

	// The filters, each with the plan and, for --workspace, without.
	for _, c := range []struct {
		args string
		want int
	}{
		{p + " --workspace mac_code-shop-search_feat-search", 2},
		{"--workspace mac_code-shop-search_feat-search", 2},
		{p + " --workspace " + str(list.Changes[0].WorkspaceID), 1},
		{p + " --branch feat/search", 2},
		{p + " --branch nope", 0},
		{p + " --commit " + strings.ToUpper(two[:7]), 3},
		{p + " --commit " + two + " --branch fix/b", 1},
		{"--workspace mac_code-shop-search_feat-search --commit " + one[:4] + " --session human", 1},
	} {
		got := decode[ChangeList](t, w.run(w.main, append([]string{"changes", "list"}, strings.Fields(c.args)...)...))
		if len(got.Changes) != c.want || len(got.ChangeItems) < c.want {
			t.Errorf("changes list %s: %d changes and %d items, want %d", c.args, len(got.Changes), len(got.ChangeItems), c.want)
		}
	}
	for args, want := range map[string]string{
		p + " --workspace nope":  "workspace not found: nope",
		p + " --commit xyz":      "--commit",
		"--branch feat/search":   "want one <plan-id>",
		p + " --commit " + "abc": "4 to 64",
	} {
		env, _, errb := w.env(w.main, "mac")
		if code := Run(env, append([]string{"changes", "list", "--db", w.db}, strings.Fields(args)...)); code == ExitOK || !strings.Contains(errb.String(), want) {
			t.Errorf("changes list %s: exit %d: %s", args, code, errb)
		}
	}
}

// TestWorkspacesListAndGet: workspaces list shows the repo's, last used first, with the tasks started there
// and whether they're still there.
func TestWorkspacesListAndGet(t *testing.T) {
	w := newWSWorld(t)
	if got := w.run(w.main, "workspaces", "list"); strings.Join(strings.Fields(got), "") != `{"workspaces":[]}` {
		t.Errorf("with no database: %s", got)
	}
	doc := decode[plan.Document](t, w.run(w.main, "plans", "create", `{"title": "Search", "slug": "search"}`))
	w.run(w.main, "phases", "create", `{"plan_id": "`+doc.Plan.ID+`", "title": "One", "slug": "1"}`)
	w.run(w.main, "tasks", "create", `{"plan_id": "`+doc.Plan.ID+`", "phase_id": "1", "title": "Endpoint", "priority": "high"}`)
	w.run(w.tree, "tasks", "update", "search:1.1", `{"status": "in_progress"}`)
	other := filepath.Join(w.home, "code", "blog")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	w.git(other, "init", "-q", "-b", "main")
	w.run(other, "plans", "create", `{"title": "Blog", "slug": "blog"}`)

	slugs := func(args ...string) string {
		t.Helper()
		out := w.run(w.main, append([]string{"workspaces", "list"}, args...)...)
		checkSchema(t, "workspaces.v1.json", out)
		var s []string
		for _, x := range decode[wsList](t, out).Workspaces {
			s = append(s, x.Slug)
		}
		return strings.Join(s, " ")
	}
	if got, want := slugs(), "mac_code-shop-search_feat-search mac_code-shop_main"; got != want {
		t.Errorf("list: %s, want %s", got, want)
	}
	if got, want := slugs("--all-repos"), "mac_code-blog_main mac_code-shop-search_feat-search mac_code-shop_main"; got != want {
		t.Errorf("list --all-repos: %s, want %s", got, want)
	}

	get := func(host string) workspaceOut {
		t.Helper()
		env, out, errb := w.env(w.main, host)
		if code := Run(env, []string{"workspaces", "get", "mac_code-shop-search_feat-search", "--db", w.db}); code != ExitOK {
			t.Fatalf("exit %d: %s", code, errb)
		}
		checkSchema(t, "workspace.v1.json", out.String())
		return decode[struct{ Workspace workspaceOut }](t, out.String()).Workspace
	}
	got := get("mac")
	if len(got.InProgress) != 1 || got.InProgress[0] != "search:1.1" || got.Directory != "~/code/shop-search" || got.Exists == nil || !*got.Exists {
		t.Errorf("get: %+v, want search:1.1 in progress in ~/code/shop-search, which exists", got)
	}
	if e := get("another").Exists; e != nil {
		t.Errorf("exists, asked on another machine: %v, want null", *e)
	}
	// With another branch checked out there, its branch still exists. Without the branch, or the folder, it doesn't.
	w.git(w.tree, "switch", "-q", "-c", "next")
	if e := get("mac").Exists; e == nil || !*e {
		t.Error("another branch checked out: want it to exist")
	}
	w.git(w.tree, "branch", "-q", "-D", "feat/search")
	if e := get("mac").Exists; e == nil || *e {
		t.Error("branch deleted: want it not to exist")
	}
	w.git(w.main, "worktree", "remove", "--force", w.tree)
	if e := get("mac").Exists; e == nil || *e {
		t.Error("folder removed: want it not to exist")
	}

	two := decode[wsList](t, w.run(w.main, "workspaces", "get", "mac_code-shop_main", got.ID))
	if len(two.Workspaces) != 2 || two.Workspaces[1].ID != got.ID {
		t.Errorf("get with two: %+v", two)
	}
	for _, args := range [][]string{{"get", "nope"}, {"get", got.ID, got.Slug}, {"get"}, {"list", "x"}} {
		env, _, _ := w.env(w.main, "mac")
		if code := Run(env, append(append([]string{"workspaces"}, args...), "--db", w.db)); code == ExitOK {
			t.Errorf("workspaces %v: want an error", args)
		}
	}
}

// TestWorkspaceFirstWritesAtOnce: first writes at the same moment from one new place make one workspace.
func TestWorkspaceFirstWritesAtOnce(t *testing.T) {
	w := newWSWorld(t)
	w.run(w.main, "plans", "create", `{"title": "Search"}`)
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			env, _, errb := w.env(w.tree, "mac")
			if code := Run(env, []string{"plans", "create", `{"title": "Plan ` + string(rune('a'+i)) + `"}`, "--db", w.db}); code != ExitOK {
				t.Errorf("exit %d: %s", code, errb)
			}
		}()
	}
	wg.Wait()
	if got := decode[wsList](t, w.run(w.main, "workspaces", "list")).Workspaces; len(got) != 2 {
		t.Errorf("%d workspaces, want 2: %+v", len(got), got)
	}
	if got := decode[ChangeList](t, w.run(w.main, "changes", "list", "--branch", "feat/search", "--workspace", "mac_code-shop-search_feat-search")).Changes; len(got) != 10 {
		t.Errorf("%d changes there, want 10", len(got))
	}
}

// TestServePlace: an answer on the page, and an agent that the page starts, are recorded on the branch that's
// checked out when they're saved, not the one from when gad serve started.
func TestServePlace(t *testing.T) {
	w := newWSWorld(t)
	env, _, _ := w.env(w.main, "mac")
	user := env.userChange()
	for _, branch := range []string{"one", "two"} {
		w.git(w.main, "switch", "-q", "-c", branch)
		if p := user.Place(); p.Branch != branch || p.Directory != "~/code/shop" || p.Host != "mac" || p.Commit == "" {
			t.Errorf("on %s: %+v", branch, p)
		}
	}
	if p := env.placeAt(w.tree)(); p.Branch != "feat/search" || p.Directory != "~/code/shop-search" {
		t.Errorf("an agent in the worktree: %+v", p)
	}
}
