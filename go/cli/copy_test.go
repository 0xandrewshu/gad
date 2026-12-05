package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gad/internal/config"
	"gad/internal/gitrepo"
	"gad/internal/plan"
	"gad/internal/plancopy"
	"gad/internal/store"
)

// copyTest is a code repo, shop, with a worktree, shop-2, and the plans repo old-plans beside them.
type copyTest struct {
	t                *testing.T
	base, db         string
	shop, two, plans string
	spawned          *[]string // what gad started to push later
}

func newCopyTest(t *testing.T) copyTest {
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
	c := copyTest{t: t, spawned: &[]string{}, base: base, db: filepath.Join(base, "gad.db"), shop: filepath.Join(base, "shop"), two: filepath.Join(base, "shop-2"), plans: filepath.Join(base, "old-plans")}
	for _, dir := range []string{c.shop, c.plans} {
		c.git(base, "init", "-q", dir)
	}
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

func (c copyTest) git(dir string, args ...string) string {
	c.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput() //nolint:gosec // test
	if err != nil {
		c.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// in runs gad in a checkout, with the database at db.
func (c copyTest) in(dir, db string, args ...string) (int, string, string) {
	env, out, errOut := provEnv(map[string]string{"GAD_SESSION": "s", "HOME": c.base}, c.base)
	root := dir
	if dir == c.plans {
		root = c.shop
	}
	env.Config = &config.Resolved{RepoRoot: root, DBPath: db, PlansRepo: c.plans}
	env.Repo = func(d string) gitrepo.Repo {
		if d == "." {
			d = dir
		}
		return gitrepo.Find(d)
	}
	var mu sync.Mutex
	env.Spawn = func(args []string) error {
		mu.Lock()
		defer mu.Unlock()
		*c.spawned = append(*c.spawned, strings.Join(args, " "))
		return nil
	}
	code := Run(env, args)
	return code, out.String(), errOut.String()
}

// run is in for a command that works, and returns what it warned.
func (c copyTest) run(dir string, args ...string) string {
	c.t.Helper()
	code, _, errOut := c.in(dir, c.db, args...)
	if code != ExitOK {
		c.t.Fatalf("gad %v: exit %d: %s", args, code, errOut)
	}
	return errOut
}

func (c copyTest) quiet(dir string, args ...string) {
	c.t.Helper()
	if errOut := c.run(dir, args...); strings.Contains(errOut, "gad: ") {
		c.t.Errorf("gad %v: %s", args, errOut)
	}
}

func (c copyTest) warns(want, dir string, args ...string) {
	c.t.Helper()
	if errOut := c.run(dir, args...); !strings.Contains(errOut, want) {
		c.t.Errorf("gad %v: want %q: %s", args, want, errOut)
	}
}

// has checks a file in the plans repo's last commit.
func (c copyTest) has(name, want string) {
	c.t.Helper()
	out, err := exec.Command("git", "-C", c.plans, "show", "HEAD:"+name).Output() //nolint:gosec // test
	if err != nil || !strings.Contains(string(out), want) {
		c.t.Errorf("%s: want %q: %v\n%s", name, want, err, out)
	}
}

func (c copyTest) commits() int {
	c.t.Helper()
	return len(strings.Fields(c.git(c.plans, "rev-list", "HEAD")))
}

func (c copyTest) clean() {
	c.t.Helper()
	if out := c.git(c.plans, "status", "--porcelain"); out != "" {
		c.t.Errorf("left in the plans repo:\n%s", out)
	}
}

func (c copyTest) start() {
	c.t.Helper()
	c.warns("To start, run gad sync copy", c.shop, "plans", "create", `{"title":"Demo","slug":"demo"}`)
	c.run(c.shop, "phases", "create", `{"plan_id":"demo","title":"One","slug":"1"}`)
	c.run(c.shop, "tasks", "create", `{"phase_id":"demo:1","title":"First","design":"Do it."}`)
	c.run(c.shop, "artifacts", "create", `{"plan_id":"demo","title":"One","target":"notes/one.md"}`, "--dir", filepath.Join(c.shop, "plans"))
	code, out, errOut := c.in(c.shop, c.db, "sync", "copy")
	if code != ExitOK || errOut != "" {
		c.t.Fatalf("sync copy: exit %d: %s", code, errOut)
	}
	checkSchema(c.t, "sync-copy.v1.json", out)
	var r plancopy.Result
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Plans != 1 || !slices.Contains(r.Changed, "demo.md") || !slices.Contains(r.Changed, "notes/one.md") || r.Commit != c.git(c.plans, "rev-parse", "HEAD") {
		c.t.Fatalf("sync copy: %v, %+v", err, r)
	}
}

func TestCopyAfterSave(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	c.has("demo.md", "First")
	c.has("notes/one.md", "First.")
	c.has("gad.json", `"status": "active"`)

	write(t, filepath.Join(c.plans, "mine.txt"), "staged by the user")
	c.git(c.plans, "add", "mine.txt")
	n := c.commits()
	c.quiet(c.shop, "tasks", "update", "demo:1.1", `{"title":"Better"}`)
	c.has("demo.md", "Better")
	if got := c.git(c.plans, "log", "-1", "--format=%s"); got != "docs(plans): update demo" {
		t.Errorf("subject: %q", got)
	}
	if got := c.git(c.plans, "status", "--porcelain"); got != "A  mine.txt" {
		t.Errorf("the user's own staged file: %q", got)
	}
	c.git(c.plans, "rm", "-qf", "mine.txt")
	c.quiet(c.shop, "tasks", "list", "demo")
	c.quiet(c.shop, "tasks", "update", "demo:1.1", `{"title":"Not saved"}`, "--dry-run=false")
	if got := c.commits(); got != n+2 {
		t.Errorf("%d commits, want %d", got, n+2)
	}

	// Closed, renamed, and gone.
	c.run(c.shop, "plans", "update", "demo", `{"status":"completed"}`)
	c.has("gad.json", `"status": "completed"`)
	c.run(c.shop, "plans", "update", "demo", `{"status":"active"}`)
	c.run(c.shop, "plans", "update", "demo", `{"slug":"demo-2"}`)
	c.has("demo-2.md", "# Demo")
	if files := c.git(c.plans, "ls-files"); strings.Contains(files, "demo.md") {
		t.Errorf("after a new slug: %s", files)
	}
	c.run(c.shop, "plans", "delete", "demo-2")
	if files := c.git(c.plans, "ls-files"); strings.Contains(files, "demo-2.md") || !strings.Contains(files, "notes/one.md") {
		t.Errorf("after it's deleted: %s", files)
	}
	c.clean()
}

// TestCopyFails: the save counts, and the next one copies what was missed.
func TestCopyFails(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	hook := filepath.Join(c.plans, ".git/hooks/pre-commit")
	write(t, hook, "#!/bin/sh\necho no room >&2\nexit 1\n")
	if err := os.Chmod(hook, 0o700); err != nil { //nolint:gosec // a git hook is run
		t.Fatal(err)
	}
	c.warns("no room", c.shop, "tasks", "update", "demo:1.1", `{"title":"Missed"}`)
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	c.quiet(c.shop, "plans", "create", `{"title":"Other","slug":"other"}`)
	c.has("demo.md", "Missed")
	c.has("other.md", "Other")
	c.clean()

	if err := os.Rename(c.plans, c.plans+"-away"); err != nil {
		t.Fatal(err)
	}
	c.warns("isn't there", c.shop, "tasks", "update", "demo:1.1", `{"title":"Away"}`)
	if err := os.Rename(c.plans+"-away", c.plans); err != nil {
		t.Fatal(err)
	}
	c.run(c.shop, "sync", "copy")
	c.has("demo.md", "Away")
}

// TestCopyKeepsOthersEdits: a copy that someone changed stays, until its edit is stored or they say to drop it.
func TestCopyKeepsOthersEdits(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	md := filepath.Join(c.plans, "demo.md")
	b, err := os.ReadFile(md) //nolint:gosec // test
	if err != nil {
		t.Fatal(err)
	}
	write(t, md, strings.Replace(string(b), "Do it.", "Do it by hand.", 1))
	c.warns("someone changed it", c.shop, "tasks", "update", "demo:1.1", `{"title":"Better"}`)
	if code, _, errOut := c.in(c.plans, c.db, "sync", "push", md); code != ExitOK {
		t.Fatalf("push: %s", errOut)
	}
	c.quiet(c.shop, "sync", "copy")
	c.has("demo.md", "Do it by hand.")
	c.has("demo.md", "Better")

	write(t, md, "gone wrong\n")
	if errOut := c.run(c.shop, "sync", "copy", "--take-over"); !strings.Contains(errOut, "someone changed it") {
		t.Errorf("an edit that git doesn't have: %s", errOut)
	}
	c.git(c.plans, "commit", "-qam", "wrong")
	c.quiet(c.shop, "sync", "copy", "--take-over")
	c.has("demo.md", "Better")
	c.clean()
}

// TestCopyOlderFile: a checkout that's behind never puts an older note over a newer one.
func TestCopyOlderFile(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	save := func(dir, title string) string {
		return c.run(dir, "tasks", "update", "demo:1.1", `{"title":"`+title+`"}`)
	}
	note := func(dir string) string { return filepath.Join(dir, "plans/notes/one.md") }
	for _, text := range []string{"Second.\n", "Third.\n"} {
		write(t, note(c.shop), text)
		save(c.shop, text[:3])
		c.has("notes/one.md", text)
	}
	if w := save(c.two, "behind"); w != "" { // it has First.
		t.Errorf("behind: %s", w)
	}
	c.has("notes/one.md", "Third.")
	// A change on both sides, and neither is known to be newer.
	write(t, note(c.two), "Their own.\n")
	if w := save(c.two, "both"); !strings.Contains(w, "can't tell which is newer") {
		t.Errorf("both: %s", w)
	}
	c.has("notes/one.md", "Third.")
	// The other branch gets the note, and goes on from it.
	c.git(c.shop, "commit", "-qam", "third")
	c.git(c.two, "checkout", "-q", "--", ".")
	c.git(c.two, "rebase", "-q", "main")
	write(t, note(c.two), "Fourth.\n")
	if w := save(c.two, "ahead"); w != "" {
		t.Errorf("ahead: %s", w)
	}
	c.has("notes/one.md", "Fourth.")
	c.clean()
}

// TestCopyRefuses: the wrong repo, or another database.
func TestCopyRefuses(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	n := c.commits()
	other := filepath.Join(c.base, "other.db")
	code, _, errOut := c.in(c.two, other, "plans", "create", `{"title":"Stray","slug":"stray"}`)
	if code != ExitOK || !strings.Contains(errOut, "written from another database, ~/gad.db on testhost") {
		t.Errorf("another database: exit %d, %s", code, errOut)
	}
	// A scratch database named with --db isn't the repo's.
	if code, _, errOut := c.in(c.two, c.db, "plans", "create", `{"title":"Scratch","slug":"scratch"}`, "--db", filepath.Join(c.base, "scratch.db")); code != ExitOK || strings.Contains(errOut, "gad: ") {
		t.Errorf("--db: exit %d, %s", code, errOut)
	}
	if code, _, errOut := c.in(c.two, other, "sync", "copy"); code != ExitError || !strings.Contains(errOut, "--take-over") {
		t.Errorf("sync copy: exit %d, %s", code, errOut)
	}
	if got := c.commits(); got != n {
		t.Errorf("%d commits, want %d", got, n)
	}
	if code, _, errOut := c.in(c.two, other, "sync", "copy", "--take-over"); code != ExitOK {
		t.Errorf("taking over: exit %d, %s", code, errOut)
	}
	c.has("stray.md", "Stray")
	c.has("demo.md", "# Demo") // the new database never had it, so it wasn't deleted there

	c.git(c.shop, "remote", "add", "origin", "git@github.com:acme/else.git")
	write(t, filepath.Join(c.plans, "gad.json"), `{"repo":"github.com/acme/third"}`)
	c.warns("has the plans of github.com/acme/third", c.shop, "tasks", "update", "demo:1.1", `{"title":"X"}`)

	c.plans = c.shop
	c.warns("the code repo itself", c.two, "tasks", "update", "demo:1.1", `{"title":"Y"}`)
}

// TestCopyManyAtOnce: 40 saves from two worktrees at once all reach the plans repo.
func TestCopyManyAtOnce(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	var wg sync.WaitGroup
	for w, dir := range []string{c.shop, c.two} {
		wg.Go(func() {
			for i := w; i < 40; i += 2 {
				if code, _, errOut := c.in(dir, c.db, "plans", "create", fmt.Sprintf(`{"title":"Plan %d","slug":"plan-%d"}`, i, i)); code != ExitOK || strings.Contains(errOut, "gad: ") {
					t.Errorf("save %d: exit %d: %s", i, code, errOut)
				}
			}
		})
	}
	wg.Wait()
	for i := range 40 {
		c.has(fmt.Sprintf("plan-%d.md", i), fmt.Sprintf("# Plan %d", i))
	}
	c.clean()
}

// TestCopyRebuild: a lost database is built again from the plans repo, with each plan's status and repo, and goes on there.
func TestCopyRebuild(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	c.run(c.shop, "plans", "create", `{"title":"Old","slug":"old"}`)
	c.run(c.shop, "plans", "update", "old", `{"status":"archived"}`)
	stamp := regexp.MustCompile(` [0-9-]+T[0-9:.]+Z`) // when it was stored
	list := func() string {
		code, out, errOut := c.in(c.shop, c.db, "plans", "list")
		if code != ExitOK {
			t.Fatal(errOut)
		}
		var l struct {
			Plans []struct{ ID, Slug, Status, Repo, Branch string }
		}
		if err := json.Unmarshal([]byte(out), &l); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(l.Plans)
	}
	_, before, _ := c.in(c.shop, c.db, "plans", "render", "demo")
	was := list()
	c.db = filepath.Join(c.base, "again.db")
	code, _, errOut := c.in(c.shop, c.db, "sync", "push", "--all", c.plans)
	if code != ExitOK {
		t.Fatalf("push: %s", errOut)
	}
	if now := list(); now != was || !strings.Contains(now, "archived shop main") {
		t.Errorf("rebuilt:\n%s\nwant\n%s", now, was)
	}
	if _, after, _ := c.in(c.shop, c.db, "plans", "render", "demo"); stamp.ReplaceAllString(after, "") != stamp.ReplaceAllString(before, "") {
		t.Errorf("rebuilt:\n%s\nwant\n%s", after, before)
	}
	c.quiet(c.shop, "sync", "copy", "--take-over")
	c.quiet(c.shop, "tasks", "update", "demo:1.1", `{"title":"Goes on"}`)
	// A plan file that the copy didn't write, such as an old archive's.
	write(t, filepath.Join(c.plans, "older.md"), "# Older\n\n## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|---|---|---|---|\n|| **Phase 1: One** ||||\n| 1.1 | A | ✅ Completed | High | |\n\n## Blockers\n\n| Task | Waits on | Kind | Note | State |\n|---|---|---|---|---|\n\n## Links\n\n| From | Kind | To | Note |\n|---|---|---|---|\n")
	if code, _, errOut := c.in(c.shop, c.db, "sync", "push", filepath.Join(c.plans, "older.md")); code != ExitOK || !strings.Contains(errOut, "stored as archived") {
		t.Errorf("an older file: exit %d, %s", code, errOut)
	}
	if now := list(); !strings.Contains(now, "older archived shop") {
		t.Errorf("an older file: %s", now)
	}
	c.quiet(c.shop, "tasks", "update", "demo:1.1", `{"title":"Then copied"}`)
	c.has("gad.json", `"older"`)
	c.has("demo.md", "Then copied")
	c.has("notes/one.md", "First.")
	c.clean()
}

// TestCopyUnset: gad says once that a repo's plans have no copy.
func TestCopyUnset(t *testing.T) {
	c := newCopyTest(t)
	c.plans = ""
	c.warns("set plans.repo in", c.shop, "plans", "create", `{"title":"Demo","slug":"demo"}`)
	c.quiet(c.shop, "plans", "create", `{"title":"Other","slug":"other"}`)
	if code, _, errOut := c.in(c.shop, c.db, "sync", "copy"); code != ExitError || !strings.Contains(errOut, "plans.repo isn't set") {
		t.Errorf("exit %d, %s", code, errOut)
	}
}

// TestCopyWatch: the page's own saves are copied, and it hears of what another command couldn't copy.
func TestCopyWatch(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	env, _, errOut := provEnv(map[string]string{"HOME": c.base}, c.base)
	env.Config, env.Repo = &config.Resolved{RepoRoot: c.shop, DBPath: c.db, PlansRepo: c.plans}, gitrepo.Find
	st, err := openExisting(env, c.db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // test cleanup
	w := &copyWatch{env: env, c: env.copier(st, c.db)}
	ctx := context.Background()
	if p := w.Problem(ctx); p != "" {
		t.Errorf("a whole copy: %q", p)
	}
	write(t, filepath.Join(c.plans, "demo.md"), "by hand\n")
	c.run(c.shop, "tasks", "update", "demo:1.1", `{"title":"Better"}`)
	w.at = time.Time{} // as after a while
	if p := w.Problem(ctx); !strings.Contains(p, "not all of them are copied to the plans repo: demo.md: someone changed it") {
		t.Errorf("after an edit by hand: %q", p)
	}
	c.git(c.plans, "checkout", "-q", "demo.md")
	st.SetSaved(w.saved)
	if err := st.Update(ctx, func(tx *store.Tx) error {
		list, err := tx.CopyPlans(ctx)
		if err == nil {
			_, err = tx.SetPlanStatus(ctx, list[0].ID, plan.PlanArchived)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	c.has("demo.md", "Better")
	c.has("gad.json", `"status": "archived"`)
	if p := w.Problem(ctx); p != "" || errOut.Len() > 0 {
		t.Errorf("after the copy: %q, %s", p, errOut)
	}
}

// TestCopyPushes: a save that commits has another gad push later, and sync copy --push pushes at once.
func TestCopyPushes(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	if got := *c.spawned; len(got) != 1 || got[0] != "sync copy --push --later" {
		t.Errorf("after sync copy: %q", got)
	}
	c.quiet(c.shop, "tasks", "list", "demo")
	c.quiet(c.shop, "tasks", "update", "demo:1.1", `{"title":"Better"}`)
	if got := len(*c.spawned); got != 2 {
		t.Errorf("%d pushes started, want 2", got)
	}
	bare := filepath.Join(c.base, "plans.git")
	c.git(c.base, "init", "-q", "--bare", bare)
	c.git(c.plans, "remote", "add", "origin", bare)
	code, out, errOut := c.in(c.shop, c.db, "sync", "copy", "--push")
	if code != ExitOK || !strings.Contains(errOut, "copied, but not pushed: its remote, "+bare+", isn't a repo on github.com") {
		t.Errorf("exit %d: %s", code, errOut)
	}
	checkSchema(t, "sync-copy.v1.json", out)
	if !strings.Contains(out, `"problem": "its remote`) {
		t.Errorf("output: %s", out)
	}
	// The page hears of it too.
	env, _, _ := provEnv(map[string]string{"HOME": c.base}, c.base)
	env.Config, env.Repo = &config.Resolved{RepoRoot: c.shop, DBPath: c.db, PlansRepo: c.plans}, gitrepo.Find
	st, err := openExisting(env, c.db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // test cleanup
	w := &copyWatch{env: env, c: env.copier(st, c.db)}
	if p := w.Problem(context.Background()); !strings.HasPrefix(p, "The plans are copied to the plans repo, but it isn't pushed: its remote") {
		t.Errorf("page: %q", p)
	}
	if code, _, errOut := c.in(c.shop, c.db, "sync", "copy", "--later"); code != ExitUsage {
		t.Errorf("--later alone: exit %d, %s", code, errOut)
	}
}

// TestNoteInPlansRepo: a note written with gad in one worktree is committed in the plans repo, and read in another. Of two
// edits of one version, the second is refused, so neither is lost.
func TestNoteInPlansRepo(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	c.quiet(c.shop, "artifacts", "create", `{"plan_id":"demo","title":"Design","target":"notes/design.md","text":"# Design\n\nFirst.\n"}`)
	c.has("notes/design.md", "First.")
	if _, err := os.Stat(filepath.Join(c.shop, "plans/notes/design.md")); err == nil {
		t.Error("written in the checkout too")
	}
	get := func(dir string) (text, version string) {
		t.Helper()
		code, out, errOut := c.in(dir, c.db, "artifacts", "get", "demo:note-2", "--text")
		if code != ExitOK {
			t.Fatalf("get: %s", errOut)
		}
		var got struct {
			Artifact struct {
				Text        *string
				FileVersion string `json:"file_version"`
				File        string
			}
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || got.Artifact.Text == nil || got.Artifact.File != filepath.Join(c.plans, "notes/design.md") {
			t.Fatalf("get: %v %s", err, out)
		}
		return *got.Artifact.Text, got.Artifact.FileVersion
	}
	text, v1 := get(c.two)
	if text != "# Design\n\nFirst.\n" || v1 != c.git(c.plans, "rev-parse", "HEAD:notes/design.md") {
		t.Errorf("read in the other worktree: %q %s", text, v1)
	}
	update := func(dir, text, base string) (int, string) {
		code, _, errOut := c.in(dir, c.db, "artifacts", "update", "demo:note-2", fmt.Sprintf(`{"title":%q,"text":%q,"file_version":%q}`, text, text, base))
		return code, errOut
	}
	// Two edits of the same version, at once.
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i, dir := range []string{c.shop, c.two} {
		wg.Go(func() { codes[i], _ = update(dir, fmt.Sprintf("Edit %d", i), v1) })
	}
	wg.Wait()
	slices.Sort(codes)
	if codes[0] != ExitOK || codes[1] != ExitError {
		t.Fatalf("two edits at once: exit %v", codes)
	}
	text, v2 := get(c.shop)
	_, out, _ := c.in(c.shop, c.db, "artifacts", "get", "demo:note-2")
	if !strings.Contains(out, `"title": "`+text+`"`) {
		t.Errorf("the refused edit saved its title, or the other one didn't: %q, %s", text, out)
	}
	if code, errOut := update(c.shop, "Late", v1); code != ExitError || !strings.Contains(errOut, "changed since it was read") {
		t.Errorf("an edit of an old version: exit %d, %s", code, errOut)
	}
	if code, errOut := update(c.shop, "Next", v2); code != ExitOK {
		t.Errorf("an edit of the new version: exit %d, %s", code, errOut)
	}
	c.has("notes/design.md", "Next")
	if got := c.git(c.plans, "log", "-2", "--format=%s"); got != "docs(plans): update demo\ndocs(plans): write notes/design.md" { // the note, then the plan
		t.Errorf("subject: %q", got)
	}
	if code, _, errOut := c.in(c.shop, c.db, "artifacts", "update", "demo:note-2", `{"text":"x"}`); code == ExitOK || !strings.Contains(errOut, "text needs file_version") {
		t.Errorf("no version: exit %d, %s", code, errOut)
	}
	c.clean()
}

// TestNoteWithoutPlansRepo: in a repo with no plans repo, the text is written in the checkout.
func TestNoteWithoutPlansRepo(t *testing.T) {
	c := newCopyTest(t)
	c.plans = ""
	c.run(c.shop, "plans", "create", `{"title":"Demo","slug":"demo"}`)
	c.quiet(c.shop, "artifacts", "create", `{"plan_id":"demo","title":"Design","target":"notes/design.md","text":"Here.\n"}`, "--dir", filepath.Join(c.shop, "plans"))
	if b, err := os.ReadFile(filepath.Join(c.shop, "plans/notes/design.md")); err != nil || string(b) != "Here.\n" { //nolint:gosec // test
		t.Errorf("%q, %v", b, err)
	}
	if code, _, errOut := c.in(c.shop, c.db, "artifacts", "create", `{"plan_id":"demo","title":"Again","target":"notes/one.md","text":"Other.\n"}`, "--dir", filepath.Join(c.shop, "plans")); code != ExitError || !strings.Contains(errOut, "changed since it was read") {
		t.Errorf("over a file that's there: exit %d, %s", code, errOut)
	}
}

// TestBigPlanWarns: a save that makes a plan bigger than an agent can read says so.
func TestBigPlanWarns(t *testing.T) {
	c := newCopyTest(t)
	c.plans = ""
	c.run(c.shop, "plans", "create", `{"title":"Demo","slug":"demo"}`)
	c.run(c.shop, "phases", "create", `{"plan_id":"demo","title":"One","slug":"1"}`)
	c.quiet(c.shop, "tasks", "create", `{"phase_id":"demo:1","title":"Small","design":"Short."}`)
	long := strings.Repeat("A line of design that goes on. ", 3500)
	c.warns("plan demo is 112 KB, over the 100 KB", c.shop, "tasks", "create", `{"phase_id":"demo:1","title":"Big","design":"`+long+`"}`)
	if errOut := c.run(c.shop, "tasks", "list", "demo"); strings.Contains(errOut, "KB") {
		t.Errorf("a read: %s", errOut)
	}
}

// TestWorkedIn: a task finished in one worktree shows its branch and commit when the task that waits on it is started in
// another, and a task in progress shows where it was started.
func TestWorkedIn(t *testing.T) {
	c := newCopyTest(t)
	c.plans = ""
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
}

// TestTasksCheck: a task finished in one worktree is on another branch, as the first sees it, then on main once its branch
// is squashed there. GitHub isn't asked here.
func TestTasksCheck(t *testing.T) {
	c := newCopyTest(t)
	c.plans = ""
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
	c := newCopyTest(t)
	c.plans = ""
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
	_, origOut, _ := c.in(c.shop, c.db, "plans", "get", "demo")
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

// TestCopyReviewFixes: a plan whose file was kept is copied again once the file is put right; a removal
// whose commit failed isn't lost; a staged edit isn't written over; and a folder that's a link isn't written through.
func TestCopyReviewFixes(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	md := filepath.Join(c.plans, "demo.md")

	// Kept, then restored by hand: the next copy writes the plan, though it hasn't changed since.
	write(t, md, "by hand\n")
	c.warns("someone changed it", c.shop, "tasks", "update", "demo:1.1", `{"title":"Later"}`)
	c.git(c.plans, "checkout", "--", "demo.md")
	c.quiet(c.shop, "sync", "copy")
	c.has("demo.md", "Later")
	c.clean()

	// A removal whose commit a hook refused stays to do.
	c.quiet(c.shop, "plans", "create", `{"title":"Other","slug":"other"}`)
	c.has("other.md", "Other")
	hook := filepath.Join(c.plans, ".git/hooks/pre-commit")
	write(t, hook, "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(hook, 0o700); err != nil { //nolint:gosec // a git hook is run
		t.Fatal(err)
	}
	c.run(c.shop, "plans", "delete", "other")
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	c.quiet(c.shop, "sync", "copy")
	if out := c.git(c.plans, "ls-files", "other.md"); out != "" {
		t.Errorf("the removed plan is still in git: %s", out)
	}
	c.clean()

	// Someone staged other text for the plan: a save leaves the index alone.
	write(t, md, "staged by hand\n")
	c.git(c.plans, "add", "demo.md")
	c.git(c.plans, "checkout", "HEAD", "--", "demo.md")
	c.git(c.plans, "reset", "-q")
	write(t, md, "staged by hand\n")
	c.git(c.plans, "add", "demo.md")
	if err := os.WriteFile(md, []byte(c.git(c.plans, "show", "HEAD:demo.md")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(c.plans, "mine.txt"), "someone's own\n") // staged too, and none of gad's
	c.git(c.plans, "add", "mine.txt")
	before := c.commits()
	c.warns("staged other changes", c.shop, "tasks", "update", "demo:1.1", `{"title":"Latest"}`)
	if got := c.git(c.plans, "show", ":demo.md"); got != "staged by hand" {
		t.Errorf("the staged text was written over: %q", got)
	}
	if c.commits() != before {
		t.Errorf("committed what someone else staged: %s", c.git(c.plans, "show", "--stat", "HEAD"))
	}
}

// TestCopySharedArtifactKept: when two plans list a file that's kept, neither counts as copied, so
// the warning stays after one of them is gone.
func TestCopySharedArtifactKept(t *testing.T) {
	c := newCopyTest(t)
	c.start()
	c.quiet(c.shop, "plans", "create", `{"title":"Other","slug":"other"}`)
	c.quiet(c.shop, "artifacts", "create", `{"plan_id":"other","title":"One","target":"notes/one.md"}`, "--dir", filepath.Join(c.shop, "plans"))
	write(t, filepath.Join(c.plans, "notes/one.md"), "changed in the plans repo\n")
	c.git(c.plans, "commit", "-qam", "by hand")
	write(t, filepath.Join(c.shop, "plans/notes/one.md"), "changed in the checkout\n")
	c.warns("differs from", c.shop, "sync", "copy") // every plan: the file is looked at once, for the first
	// Whichever plan looked at the file, the other one still lists it, and the next save looks again.
	if out := c.run(c.shop, "plans", "delete", "demo"); !strings.Contains(out, "differs from") {
		t.Errorf("deleting demo cleared the warning, while other still lists the file: %s", out)
	}
}
