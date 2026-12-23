package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gad/internal/config"
	"gad/internal/gitrepo"
	"gad/internal/plan"
)

// worktreeTest is a code repo, shop, with a worktree, shop-2.
type worktreeTest struct {
	t         *testing.T
	base, db  string
	shop, two string
}

func newWorktreeTest(t *testing.T) worktreeTest {
	t.Helper()
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX"} {
		t.Setenv(k, "") // puts the old value back after the test
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// What gad's own commits need, and nothing of this machine's.
	conf := filepath.Join(base, "gitconfig")
	write(t, conf, "[user]\n\tname = T\n\temail = t@example.com\n[init]\n\tdefaultBranch = main\n")
	t.Setenv("GIT_CONFIG_GLOBAL", conf)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	c := worktreeTest{t: t, base: base, db: filepath.Join(base, "gad.db"), shop: filepath.Join(base, "shop"), two: filepath.Join(base, "shop-2")}
	c.git(base, "init", "-q", c.shop)
	write(t, filepath.Join(c.shop, "plans/notes/one.md"), "First.\n")
	c.git(c.shop, "add", ".")
	c.git(c.shop, "commit", "-qm", "one")
	c.git(c.shop, "worktree", "add", "-q", c.two)
	return c
}

func write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (c worktreeTest) git(dir string, args ...string) string {
	c.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput() //nolint:gosec // test
	if err != nil {
		c.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// in runs gad in a checkout, with the database at db.
func (c worktreeTest) in(dir, db string, args ...string) (int, string, string) {
	env, out, errOut := provEnv(map[string]string{"GAD_SESSION": "s", "HOME": c.base}, c.base)
	env.Config = &config.Resolved{RepoRoot: dir, DBPath: db}
	env.Repo = func(d string) gitrepo.Repo {
		if d == "." {
			d = dir
		}
		return gitrepo.Find(d)
	}
	code := Run(env, args)
	return code, out.String(), errOut.String()
}

// run is in for a command that works, and returns what it warned.
func (c worktreeTest) run(dir string, args ...string) string {
	c.t.Helper()
	code, _, errOut := c.in(dir, c.db, args...)
	if code != ExitOK {
		c.t.Fatalf("gad %v: exit %d: %s", args, code, errOut)
	}
	return errOut
}

func (c worktreeTest) quiet(dir string, args ...string) {
	c.t.Helper()
	if errOut := c.run(dir, args...); strings.Contains(errOut, "gad: ") {
		c.t.Errorf("gad %v: %s", args, errOut)
	}
}

func (c worktreeTest) warns(want, dir string, args ...string) {
	c.t.Helper()
	if errOut := c.run(dir, args...); !strings.Contains(errOut, want) {
		c.t.Errorf("gad %v: want %q: %s", args, want, errOut)
	}
}

// TestBigPlanWarns: a save that makes a plan bigger than an agent can read says so.
func TestBigPlanWarns(t *testing.T) {
	c := newWorktreeTest(t)
	c.run(c.shop, "plans", "create", `{"title":"Demo","slug":"demo"}`)
	c.run(c.shop, "phases", "create", `{"plan_id":"demo","title":"One","slug":"1"}`)
	c.quiet(c.shop, "tasks", "create", `{"phase_id":"demo:1","title":"Small","design":"Short."}`)
	long := strings.Repeat("A line of design that goes on. ", 3500)
	c.warns("plan demo is 109 KB, over the 100 KB", c.shop, "tasks", "create", `{"phase_id":"demo:1","title":"Big","design":"`+long+`"}`)
	if errOut := c.run(c.shop, "tasks", "list", "demo"); strings.Contains(errOut, "KB") {
		t.Errorf("a read: %s", errOut)
	}
}

// TestWorkedIn: a task finished in one worktree shows its branch and commit when the task that waits on it is started in
// another, and a task in progress shows where it was started.
func TestWorkedIn(t *testing.T) {
	c := newWorktreeTest(t)
	c.run(c.shop, "plans", "create", `{"title":"Demo","slug":"demo"}`)
	c.run(c.shop, "phases", "create", `{"plan_id":"demo","title":"One","slug":"1"}`)
	c.quiet(c.shop, "tasks", "create", `{"phase_id":"demo:1","title":"First"}`)
	c.quiet(c.shop, "tasks", "create", `{"phase_id":"demo:1","title":"Second"}`)
	c.run(c.shop, "blockers", "create", `{"task_id":"demo:1.2","kind":"task","blocking_task_id":"demo:1.1"}`)
	c.quiet(c.two, "tasks", "start", "demo:1.1")
	type where struct {
		Directory string
		Branch    *string
		Commit    *string
	}
	type task struct {
		Ref      string
		WorkedIn *where `json:"worked_in"`
	}
	get := func(ref string) *where {
		_, out, _ := c.in(c.shop, c.db, "tasks", "get", ref)
		var got struct{ Task task }
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(err)
		}
		return got.Task.WorkedIn
	}
	if w := get("demo:1.1"); w == nil || w.Directory != "~/shop-2" || w.Branch == nil || *w.Branch != "shop-2" {
		t.Errorf("in progress: %+v", w)
	}
	if w := get("demo:1.2"); w != nil {
		t.Errorf("to do: %+v", w)
	}
	write(t, filepath.Join(c.two, "work.txt"), "done\n")
	c.git(c.two, "add", ".")
	c.git(c.two, "commit", "-qm", "the work")
	head := c.git(c.two, "rev-parse", "HEAD")
	c.run(c.two, "tasks", "finish", "demo:1.1", "--log", "Done.")
	code, out, errOut := c.in(c.shop, c.db, "tasks", "start", "demo:1.2")
	if code != ExitOK {
		t.Fatalf("start: %s", errOut)
	}
	checkSchema(t, "tasks-start.v1.json", out) // with a task in waited_on
	var started struct {
		WaitedOn []task `json:"waited_on"`
	}
	if err := json.Unmarshal([]byte(out), &started); err != nil {
		t.Fatal(err)
	}
	if len(started.WaitedOn) != 1 || started.WaitedOn[0].Ref != "demo:1.1" {
		t.Fatalf("waited on: %s", out)
	}
	w := started.WaitedOn[0].WorkedIn
	if w == nil || w.Commit == nil || *w.Commit != head || w.Branch == nil || *w.Branch != "shop-2" || w.Directory != "~/shop-2" {
		t.Errorf("finished: %+v", w)
	}
	// An edit of a finished task's text isn't where it was finished.
	c.quiet(c.shop, "tasks", "update", "demo:1.1", `{"title":"First, renamed"}`)
	if w := get("demo:1.1"); w == nil || w.Commit == nil || *w.Commit != head {
		t.Errorf("after an edit: %+v", w)
	}
	// A copy's task is stored finished: where the copy was made isn't where the work was, so it has no branch or commit.
	c.quiet(c.shop, "plans", "copy", "demo", "demo-copy")
	if w := get("demo-copy:1.1"); w == nil || w.Commit != nil || w.Branch != nil {
		t.Errorf("in a copy: %+v", w)
	}
}

// TestTasksCheck: a task finished in one worktree is on another branch, as the first sees it, then on main once its branch
// is squashed there. GitHub isn't asked here.
func TestTasksCheck(t *testing.T) {
	c := newWorktreeTest(t)
	c.run(c.shop, "plans", "create", `{"title":"Demo","slug":"demo"}`)
	c.run(c.shop, "phases", "create", `{"plan_id":"demo","title":"One","slug":"1"}`)
	c.quiet(c.shop, "tasks", "create", `{"phase_id":"demo:1","title":"First"}`)
	check := func(dir string) checkedTask {
		t.Helper()
		code, out, errOut := c.in(dir, c.db, "tasks", "check", "demo:1.1", "--no-github")
		if code != ExitOK {
			t.Fatalf("check: %s", errOut)
		}
		return outputOf[checkedTask](t, "tasks-check.v1.json", out)
	}
	if code, _, errOut := c.in(c.shop, c.db, "tasks", "check", "demo:1.1"); code != ExitError || !strings.Contains(errOut, "is todo, not completed") {
		t.Errorf("a task to do: exit %d, %s", code, errOut)
	}
	write(t, filepath.Join(c.two, "work.txt"), "done\n")
	c.git(c.two, "add", ".")
	c.git(c.two, "commit", "-qm", "the work")
	c.quiet(c.two, "tasks", "finish", "demo:1.1", "--log", "Done.")
	if got := check(c.two); got.Reached != "this_branch" {
		t.Errorf("in its worktree: %+v", got)
	}
	if got := check(c.shop); got.Reached != "other_branch" || !slices.Equal(got.Branches, []string{"shop-2"}) || got.Main == nil || *got.Main != "main" {
		t.Errorf("in the other: %+v", got)
	}
	c.git(c.shop, "merge", "-q", "--squash", "shop-2")
	c.git(c.shop, "commit", "-qm", "squashed")
	if got := check(c.shop); got.Reached != "main" || len(got.Looked) == 0 {
		t.Errorf("squashed: %+v", got)
	}
}

// TestPlansCopy: a copy has the plan's tasks, statuses, blockers and artifacts under new IDs, and its Origin is the plan.
// Editing one leaves the other alone, and archiving the original says what still points at it.
func TestPlansCopy(t *testing.T) {
	c := newWorktreeTest(t)
	for _, slug := range []string{"demo", "other"} {
		c.run(c.shop, "plans", "create", `{"title":"`+slug+`","slug":"`+slug+`"}`)
		c.run(c.shop, "phases", "create", `{"plan_id":"`+slug+`","title":"One","slug":"1"}`)
		c.quiet(c.shop, "tasks", "create", `{"phase_id":"`+slug+`:1","title":"First"}`)
		c.quiet(c.shop, "tasks", "create", `{"phase_id":"`+slug+`:1","title":"Second"}`)
	}
	c.run(c.shop, "blockers", "create", `{"task_id":"demo:1.2","kind":"task","blocking_task_id":"demo:1.1"}`)  // inside it
	c.run(c.shop, "blockers", "create", `{"task_id":"demo:1.1","kind":"task","blocking_task_id":"other:1.1"}`) // on another plan
	c.run(c.shop, "blockers", "create", `{"task_id":"other:1.2","kind":"task","blocking_task_id":"demo:1.1"}`) // from another
	c.quiet(c.shop, "artifacts", "create", `{"plan_id":"demo","title":"A page","target":"https://example.com/a","task_ids":["1.2"]}`)
	c.run(c.shop, "tasks", "update", "other:1.1", `{"status":"completed"}`)
	c.run(c.shop, "tasks", "update", "demo:1.1", `{"status":"completed"}`)

	render := func(slug string) string { _, out, _ := c.in(c.shop, c.db, "plans", "render", slug); return out }
	before := render("demo")
	code, out, errOut := c.in(c.shop, c.db, "plans", "copy", "demo", "demo-try")
	if code != ExitOK || !strings.Contains(errOut, "a copy of demo") {
		t.Fatalf("copy: exit %d, %s", code, errOut)
	}
	var cp plan.Document
	if err := json.Unmarshal([]byte(out), &cp); err != nil {
		t.Fatal(err)
	}
	_, origOut, _ := c.in(c.shop, c.db, "plans", "get", "--json", "demo")
	var orig plan.Document
	if err := json.Unmarshal([]byte(origOut), &orig); err != nil {
		t.Fatal(err)
	}
	if cp.Plan.ID == orig.Plan.ID || cp.Plan.Title != "demo (copy)" || len(cp.Tasks) != len(orig.Tasks) || len(cp.Blockers) != len(orig.Blockers) || len(cp.Artifacts) != 1 {
		t.Fatalf("the copy: %+v", cp)
	}
	for i, tk := range cp.Tasks {
		if tk.ID == orig.Tasks[i].ID || tk.Status != orig.Tasks[i].Status || tk.Slug != orig.Tasks[i].Slug || tk.PlanID != cp.Plan.ID {
			t.Errorf("task %s: %+v, from %+v", tk.Slug, tk, orig.Tasks[i])
		}
	}
	// Its blocker inside it waits on its own 1.1; the one on the other plan still waits on that.
	tasks := map[string]string{}
	for _, tk := range cp.Tasks {
		tasks[tk.ID] = tk.Slug
	}
	for _, b := range cp.Blockers {
		if b.Kind == plan.BlockerTask && tasks[string(b.TaskID)] == "1.2" && tasks[string(b.BlockingTaskID)] != "1.1" {
			t.Errorf("the blocker inside it: %+v", b)
		}
		if b.Kind == plan.BlockerTask && tasks[string(b.TaskID)] == "1.1" && (b.BlockingTaskRef == nil || *b.BlockingTaskRef != "other:1.1") {
			t.Errorf("the blocker on another plan: %+v", b)
		}
	}
	if !slices.ContainsFunc(cp.Links, func(l plan.Link) bool {
		return l.Kind == plan.LinkOrigin && string(l.ToPlanID) == orig.Plan.ID && l.Title == "copy"
	}) {
		t.Errorf("no origin: %+v", cp.Links)
	}
	if after := render("demo"); after != before || !strings.Contains(before, "Second") {
		t.Errorf("the original changed:\n%s", after)
	}
	// One edit each: neither sees the other's.
	c.quiet(c.shop, "tasks", "update", "demo-try:1.2", `{"title":"Try Elasticsearch"}`)
	c.quiet(c.shop, "tasks", "update", "demo:1.2", `{"title":"Keep Postgres"}`)
	if got := render("demo-try"); !strings.Contains(got, "Try Elasticsearch") || strings.Contains(got, "Keep Postgres") {
		t.Errorf("the copy:\n%s", got)
	}
	_, list, _ := c.in(c.shop, c.db, "plans", "list")
	if !strings.Contains(list, `"copy_of": "demo"`) {
		t.Errorf("plans list doesn't say it's a copy:\n%s", list)
	}
	c.warns("still point at it: other:task_1.2_demo:1.1 (blocker). If", c.shop, "plans", "update", "demo", `{"status":"archived"}`)
	if code, _, _ := c.in(c.shop, c.db, "plans", "copy", "demo", "demo-try"); code == ExitOK {
		t.Error("a second copy with the same slug")
	}
}

// TestDBRepo: --db repo is the checkout's own .config/gad/gad.db, and without a repo layer it's refused.
func TestDBRepo(t *testing.T) {
	c := newWorktreeTest(t)
	c.run(c.shop, "plans", "create", `{"title":"Demo","slug":"demo"}`, "--db", "repo")
	own := filepath.Join(c.shop, ".config", "gad", "gad.db")
	if _, err := os.Stat(own); err != nil {
		t.Fatalf("no database at %s: %v", own, err)
	}
	if code, out, _ := c.in(c.shop, c.db, "plans", "get", "--json", "demo"); code == ExitOK {
		t.Errorf("the plan went to the shared database too: %s", out)
	}

	env, _, errOut := provEnv(map[string]string{"HOME": c.base}, c.base)
	env.Config = &config.Resolved{DBPath: c.db}
	if code := Run(env, []string{"plans", "list", "--db", "repo"}); code == ExitOK || !strings.Contains(errOut.String(), "--db repo: no .config/gad/config.toml") {
		t.Errorf("exit %d: %s", code, errOut)
	}
}
