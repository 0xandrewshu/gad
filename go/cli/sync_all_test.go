package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gad/internal/gitrepo"
	"gad/internal/plan"
)

// allDir is a plans directory with plans a, b and c, where a's task 1.1 waits on c's, plus files that
// aren't plans.
func allDir(t *testing.T) (dir, db string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "plans")
	if err := os.MkdirAll(filepath.Join(dir, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(dir, s+".md"), strings.Replace(syncMD, "# Demo", "# Plan "+s, 1))
	}
	a := filepath.Join(dir, "a.md")
	editFile(t, a, "| 1.1 | First | ⬜ TODO |", "| 1.1 | First | 🚫 Blocked |")
	editFile(t, a, "|------|----------|------|------|-------|\n", "|------|----------|------|------|-------|\n| 1.1 | c:1.1 | task | | open |\n")
	writeFile(t, filepath.Join(dir, "README.md"), "Not a plan.\n")
	writeFile(t, filepath.Join(dir, "notes", "n.md"), "gad:no-plan\n")
	return dir, filepath.Join(t.TempDir(), "gad.db")
}

// allOf decodes the output of --all, checking its schema.
func allOf(t *testing.T, out string) []Files {
	t.Helper()
	checkSchema(t, "plan-files-all.v1.json", out)
	var v struct{ Plans []Files }
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	return v.Plans
}

func fileSlugs(fs []Files) string {
	var s []string
	for _, f := range fs {
		s = append(s, f.Slug)
	}
	slices.Sort(s)
	return strings.Join(s, " ")
}

func TestSyncPushAll(t *testing.T) {
	t.Parallel()
	dir, db := allDir(t)
	was := readFile(t, filepath.Join(dir, "a.md"))
	fs := allOf(t, mustRun(t, "sync", "push", "--all", dir, "--dry-run", "--db", db))
	if fileSlugs(fs) != "a b c" || !fs[0].DryRun || readFile(t, filepath.Join(dir, "a.md")) != was {
		t.Errorf("dry run: %+v", fs)
	}
	if out := mustRun(t, "plans", "list", "--db", db); strings.Contains(out, `"slug"`) {
		t.Errorf("a dry run stored plans: %s", out)
	}

	fs = allOf(t, mustRun(t, "sync", "push", dir, "--all", "--db", db))
	if fileSlugs(fs) != "a b c" || fs[0].Created == 0 || fs[0].DryRun {
		t.Errorf("push: %+v", fs)
	}
	// a is stored before c, which it waits on: the blocker is still on a task, not an external one.
	if out := mustRun(t, "blockers", "list", "a", "--db", db); !strings.Contains(out, `"blocking_task_ref": "c:1.1"`) {
		t.Errorf("a's blocker: %s", out)
	}
	// Again: nothing changes, in SQLite or in the files.
	was = readFile(t, filepath.Join(dir, "a.md"))
	for _, f := range allOf(t, mustRun(t, "sync", "push", "--all", dir, "--db", db)) {
		if f.Created+f.Updated+f.Deleted != 0 {
			t.Errorf("unchanged push: %+v", f)
		}
	}
	if readFile(t, filepath.Join(dir, "a.md")) != was {
		t.Error("an unchanged push rewrote a.md")
	}
}

func TestSyncPushAllOrNone(t *testing.T) {
	t.Parallel()
	dir, db := allDir(t)
	mustRun(t, "sync", "push", "--all", dir, "--db", db)
	a, b, c := filepath.Join(dir, "a.md"), filepath.Join(dir, "b.md"), filepath.Join(dir, "c.md")

	// b and c conflict, and both are reported; a's good edit isn't saved.
	editFile(t, a, "| 1.2 | Second |", "| 1.2 | Edited |")
	for _, s := range []string{"b", "c"} {
		editFile(t, filepath.Join(dir, s+".md"), "| 1.2 | Second |", "| 1.2 | From the file |")
		mustRun(t, "tasks", "update", s+":1.2", `{"title": "From SQLite"}`, "--db", db)
	}
	before := readFile(t, a)
	code, out, stderr := runWithIDs("", plan.NewID, "sync", "push", "--all", dir, "--db", db)
	if code != ExitError || out != "" {
		t.Errorf("exit %d, stdout %q", code, out)
	}
	for _, want := range []string{b + ": 1 conflict(s)", c + ": 1 conflict(s)", "2 of 3 files in " + dir + " failed"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if got := mustRun(t, "tasks", "get", "a:1.2", "--db", db); !strings.Contains(got, `"title": "Second"`) || readFile(t, a) != before {
		t.Errorf("a was saved: %s", got)
	}
	mustRun(t, "sync", "push", "--all", dir, "--resolve=file", "--db", db)
	for ref, want := range map[string]string{"a:1.2": "Edited", "b:1.2": "From the file", "c:1.2": "From the file"} {
		if got := mustRun(t, "tasks", "get", ref, "--db", db); !strings.Contains(got, want) {
			t.Errorf("%s: want %q: %s", ref, want, got)
		}
	}

	// A copy of a plan's file is refused, not merged into the same plan.
	writeFile(t, filepath.Join(dir, "copy.md"), readFile(t, a))
	// Exit 2, as through a server: it's the input, which no retry fixes.
	if code, _, got := runWith("", "sync", "push", "--all", dir, "--db", db); code != ExitUsage || !strings.Contains(got, "is the same plan as "+a) {
		t.Errorf("a copied file: exit %d: %s", code, got)
	}
}

func TestSyncPullAll(t *testing.T) {
	t.Parallel()
	dir, db := allDir(t)
	mustRun(t, "sync", "push", "--all", dir, "--db", db)
	a, b := filepath.Join(dir, "a.md"), filepath.Join(dir, "b.md")
	mustRun(t, "tasks", "update", "a:1.2", `{"title": "From SQLite"}`, "--db", db)
	mustRun(t, "plans", "update", "c", `{"status": "completed"}`, "--db", db)

	// An edit not pushed yet stops it, and a isn't written either.
	editFile(t, b, "| 1.2 | Second |", "| 1.2 | Unpushed |")
	if got := runErr(t, "", "sync", "pull", "--all", dir, "--db", db); !strings.Contains(got, b+" has edits") || !strings.Contains(got, "1 of 2 plans refused") {
		t.Errorf("unpushed edit: %s", got)
	}
	if strings.Contains(readFile(t, a), "From SQLite") {
		t.Error("a.md was written")
	}
	if fs := allOf(t, mustRun(t, "sync", "pull", "--all", dir, "--discard", "--db", db)); fileSlugs(fs) != "a b" {
		t.Errorf("pulled: %+v", fs)
	}
	if !strings.Contains(readFile(t, a), "From SQLite") || strings.Contains(readFile(t, b), "Unpushed") {
		t.Error("the files weren't written from SQLite")
	}

	// Into a new directory; the completed plan is left out there too.
	other := filepath.Join(t.TempDir(), "new")
	mustRun(t, "sync", "pull", "--all", "--dir", other, "--db", db)
	if _, err := os.Stat(filepath.Join(other, "c.md")); err == nil || readFile(t, filepath.Join(other, "a.md")) != readFile(t, a) {
		t.Errorf("pull into a new directory: c.md %v", err)
	}
	if fs := allOf(t, mustRun(t, "sync", "pull", "--all", dir, "--db", filepath.Join(t.TempDir(), "none.db"))); len(fs) != 0 {
		t.Errorf("no database: %+v", fs)
	}
}

// TestSyncPullPaused: sync pull --all leaves a paused plan out, as it does a
// closed one, and counts it on stderr; named, a paused plan is written into plans/ without --dir, since it's still open.
func TestSyncPullPaused(t *testing.T) {
	dir, db := allDir(t)
	mustRun(t, "sync", "push", "--all", dir, "--db", db)
	mustRun(t, "plans", "update", "b", `{"status": "paused"}`, "--db", db)
	mustRun(t, "plans", "update", "c", `{"status": "completed"}`, "--db", db)
	other := filepath.Join(t.TempDir(), "plans")
	code, out, stderr := runWith("", "sync", "pull", "--all", "--dir", other, "--db", db)
	if code != ExitOK || fileSlugs(allOf(t, out)) != "a" || !strings.Contains(stderr, "left out 2 paused, completed or archived") {
		t.Errorf("pull --all: exit %d, %s\n%s", code, out, stderr)
	}
	t.Chdir(filepath.Dir(dir))
	if got := filesOf(t, mustRun(t, "sync", "pull", "b", "--db", db)).Markdown; got != filepath.Join("plans", "b.md") && got != filepath.Join(dir, "b.md") {
		t.Errorf("pull of a paused plan wrote %s", got)
	}
	if got := runErr(t, "", "sync", "pull", "c", "--db", db); !strings.Contains(got, "is completed, and isn't written to") {
		t.Errorf("pull of a completed plan: %s", got)
	}
}

func TestSyncAllUsage(t *testing.T) {
	t.Parallel()
	dir, db := allDir(t)
	for _, args := range [][]string{
		{"sync", "push", "--all", filepath.Join(dir, "a.md")},
		{"sync", "push", "--all", dir, dir},
		{"sync", "push", dir},
		{"sync", "pull", "--all", dir, "--dir", dir},
		{"sync", "pull", "--all", dir, dir},
		{"sync", "pull"},
	} {
		if code, _, stderr := runWithIDs("", plan.NewID, append(args, "--db", db)...); code != ExitUsage || !strings.Contains(stderr, "--all") {
			t.Errorf("%v: exit %d: %s", args, code, stderr)
		}
	}
	if got := runErr(t, "", "sync", "push", "--all", t.TempDir(), "--db", db); !strings.Contains(got, "no plan files") {
		t.Errorf("empty directory: %s", got)
	}
}

// Plans that wait on each other's tasks keep both blockers, and every status the files have, whichever is
// stored first.
func TestSyncPushAllCycle(t *testing.T) {
	t.Parallel()
	dir, db := allDir(t)
	const row = "|------|----------|------|------|-------|\n"
	a, b := filepath.Join(dir, "a.md"), filepath.Join(dir, "b.md")
	// a:1.1 waits on c:1.1 (allDir) and a:1.2, in progress, on b:1.1, which is done. b:1.2 waits on a:1.1.
	editFile(t, a, "| 1.2 | Second | ⬜ TODO |", "| 1.2 | Second | ⌛ In Progress |")
	editFile(t, a, row, row+"| 1.2 | b:1.1 | task | | open |\n")
	editFile(t, b, "| 1.1 | First | ⬜ TODO |", "| 1.1 | First | ✅ Completed |")
	editFile(t, b, "| 1.2 | Second | ⬜ TODO |", "| 1.2 | Second | 🚫 Blocked |")
	editFile(t, b, row, row+"| 1.2 | a:1.1 | task | | open |\n")

	code, _, stderr := runWithIDs("", plan.NewID, "sync", "push", "--all", dir, "--db", db)
	if code != ExitOK || strings.Contains(stderr, "external blocker") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	check := func(when string) {
		t.Helper()
		for ref, refs := range map[string][]string{"a": {"c:1.1", "b:1.1"}, "b": {"a:1.1"}} {
			out := mustRun(t, "blockers", "list", ref, "--db", db)
			for _, want := range refs {
				if !strings.Contains(out, `"blocking_task_ref": "`+want+`"`) {
					t.Errorf("%s: %s doesn't wait on %s: %s", when, ref, want, out)
				}
			}
			if strings.Contains(out, `"external"`) {
				t.Errorf("%s: %s has an external blocker: %s", when, ref, out)
			}
		}
		for ref, want := range map[string]string{"a:1.1": "blocked", "a:1.2": "in_progress", "b:1.1": "completed", "b:1.2": "blocked"} {
			if out := mustRun(t, "tasks", "get", ref, "--db", db); !strings.Contains(out, `"status": "`+want+`"`) {
				t.Errorf("%s: %s isn't %s: %s", when, ref, want, out)
			}
		}
	}
	check("new plans")
	for _, f := range allOf(t, mustRun(t, "sync", "push", "--all", dir, "--db", db)) {
		if f.Created+f.Updated+f.Deleted != 0 {
			t.Errorf("unchanged push: %+v", f)
		}
	}

	// A stored plan comes to wait on a task another file adds in the same push.
	editFile(t, a, "| 1.1 | c:1.1 |", "| 1.1 | c:1.3 | task | | open |\n| 1.1 | c:1.1 |")
	c := filepath.Join(dir, "c.md")
	lines := strings.Split(readFile(t, c), "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "| 1.2 ") })
	writeFile(t, c, strings.Join(slices.Insert(lines, i+1, "| 1.3 | Third | ⬜ TODO | Medium | |"), "\n"))
	mustRun(t, "sync", "push", "--all", dir, "--db", db)
	check("a new task")
	if out := mustRun(t, "blockers", "list", "a", "--db", db); !strings.Contains(out, `"blocking_task_ref": "c:1.3"`) {
		t.Errorf("a doesn't wait on the new task: %s", out)
	}
}

// addRow adds a row to the Task List of a plan file, after its task 1.2.
func addRow(t *testing.T, path, row string) {
	t.Helper()
	lines := strings.Split(readFile(t, path), "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "| 1.2 ") })
	writeFile(t, path, strings.Join(slices.Insert(lines, i+1, row), "\n"))
}

// A new blocker waits on the task that has the number once every file is saved, not the one that had it
// before: b, saved after a, gives its 1.1 another number and adds a new 1.1.
func TestSyncPushAllRenumbered(t *testing.T) {
	t.Parallel()
	dir, db := allDir(t)
	mustRun(t, "sync", "push", "--all", dir, "--db", db)
	a, b := filepath.Join(dir, "a.md"), filepath.Join(dir, "b.md")
	editFile(t, a, "| 1.1 | c:1.1 |", "| 1.1 | b:1.1 | task | | open |\n| 1.1 | c:1.1 |")
	editFile(t, b, "| 1.1 | First |", "| 1.9 | First |")
	writeFile(t, b, strings.ReplaceAll(readFile(t, b), "### Task 1.1", "### Task 1.9"))
	addRow(t, b, "| 1.1 | Brand new | ⬜ TODO | Medium | |")
	mustRun(t, "sync", "push", "--all", dir, "--db", db)
	out := mustRun(t, "blockers", "list", "a", "--db", db)
	for _, want := range []string{"b:1.1", "c:1.1"} {
		if !strings.Contains(out, `"blocking_task_ref": "`+want+`"`) {
			t.Errorf("a doesn't wait on %s: %s", want, out)
		}
	}
}

// A task's open blocker still refuses ⬜ when the task also comes to wait on one added in the same push, and
// a blocker can be replaced by one on such a task.
func TestSyncPushAllKeepsStored(t *testing.T) {
	t.Parallel()
	const row = "| 1.3 | Third | ⬜ TODO | Medium | |"
	dir, db := allDir(t)
	mustRun(t, "sync", "push", "--all", dir, "--db", db)
	a, c := filepath.Join(dir, "a.md"), filepath.Join(dir, "c.md")
	was := readFile(t, a)
	addRow(t, c, row)
	editFile(t, a, "| 1.1 | First | 🚫 Blocked |", "| 1.1 | First | ⬜ TODO |")
	editFile(t, a, "| 1.1 | c:1.1 |", "| 1.1 | c:1.3 | task | | open |\n| 1.1 | c:1.1 |")
	if got := runErr(t, "", "sync", "push", "--all", dir, "--db", db); !strings.Contains(got, "status todo while blockers are open") || !strings.Contains(got, "nothing was saved") {
		t.Errorf("todo with an open blocker: %s", got)
	}

	writeFile(t, a, was)
	lines := strings.Split(was, "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "| 1.1 | c:1.1 |") })
	lines[i] = "| 1.1 | c:1.3 | task | | open |"
	writeFile(t, a, strings.Join(lines, "\n"))
	mustRun(t, "sync", "push", "--all", dir, "--db", db)
	if out := mustRun(t, "blockers", "list", "a", "--db", db); !strings.Contains(out, `"blocking_task_ref": "c:1.3"`) || strings.Contains(out, `"blocking_task_ref": "c:1.1"`) {
		t.Errorf("replaced blocker: %s", out)
	}
	if out := mustRun(t, "tasks", "get", "a:1.1", "--db", db); !strings.Contains(out, `"status": "blocked"`) {
		t.Errorf("a:1.1 isn't blocked: %s", out)
	}
}

// --all pulls the plans of the repo it's run in, not another's in the same database.
func TestSyncPullAllRepo(t *testing.T) {
	t.Parallel()
	dir, db := allDir(t)
	shop, blog := gitrepo.Repo{Name: "github.com/acme/shop", Folder: "shop"}, gitrepo.Repo{Name: "blog", Folder: "blog"}
	runInRepo(t, shop, "", "sync", "push", "--all", dir, "--db", db)
	runInRepo(t, blog, "", "plans", "create", `{"title": "Posts", "slug": "posts"}`, "--db", db)
	for _, c := range []struct {
		repo gitrepo.Repo
		want string
	}{{shop, "a b c"}, {blog, "posts"}, {gitrepo.Repo{}, "a b c posts"}} {
		out, _ := runInRepo(t, c.repo, "", "sync", "pull", "--all", t.TempDir(), "--db", db)
		if got := fileSlugs(allOf(t, out)); got != c.want {
			t.Errorf("in %q: pulled %s, want %s", c.repo.Name, got, c.want)
		}
	}
}

// A file that can't be written: push has saved by then and exits 3, and both say how to write it.
func TestSyncAllWriteFails(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can write to a read-only directory")
	}
	dir, db := allDir(t)
	readOnly := func(d string) {
		t.Helper()
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(d, 0o755) }) //nolint:errcheck // so TempDir can remove it
	}
	readOnly(dir)
	code, out, stderr := runWithIDs("", plan.NewID, "sync", "push", "--all", dir, "--db", db)
	if code != ExitSaved || out != "" || strings.Count(stderr, "to write them again: gad sync pull") != 3 || strings.Count(stderr, " --db "+db+" --dir "+dir+" --discard") != 3 {
		t.Errorf("push: exit %d, stdout %q: %s", code, out, stderr)
	}
	other := t.TempDir()
	readOnly(other)
	if got := runErr(t, "", "sync", "pull", "--all", other, "--db", db); !strings.Contains(got, " --db "+db+" --dir "+other+" --discard") || !strings.Contains(got, "0 of 3 plans were written") {
		t.Errorf("pull: %s", got)
	}
}
