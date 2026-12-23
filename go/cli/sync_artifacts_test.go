package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gad/internal/plan"
)

const noArtifacts = "\n## Artifacts\n\n| Artifact | Title | Tasks |\n|----------|-------|-------|\n"

// withArtifacts is a pulled plan with a note on two tasks, and a page of the plan as a whole.
func withArtifacts(t *testing.T) (db, md string) {
	t.Helper()
	db, md = synced(t)
	mustRun(t, "artifacts", "create", `{"artifacts": [
		{"plan_id": "basic", "title": "A | pipe", "target": "notes/a.md", "task_ids": ["1.1", "1.2"]},
		{"plan_id": "basic", "title": "The page", "target": "https://claude.ai/artifact/x", "kind": "mock"},
		{"plan_id": "basic", "title": "The PR", "target": "https://example.com/pull/9", "task_ids": ["1.2"]}]}`, "--db", db)
	mustRun(t, "sync", "pull", "basic", "--dir", filepath.Dir(md), "--db", db)
	return db, md
}

func storedIn(t *testing.T, db string) []plan.StoredArtifact {
	t.Helper()
	return artifactsOf(t, mustRun(t, "artifacts", "list", "basic", "--db", db))
}

// refused pushes md, which must fail with want and change nothing.
func refused(t *testing.T, md, db, want string) {
	t.Helper()
	before, src := mustRun(t, "artifacts", "list", "basic", "--db", db), readFile(t, md)
	code, _, stderr := runWith("", "sync", "push", md, "--db", db)
	if code == ExitOK || !strings.Contains(stderr, want) {
		t.Errorf("exit %d: %s; want %q", code, stderr, want)
	}
	if mustRun(t, "artifacts", "list", "basic", "--db", db) != before || readFile(t, md) != src {
		t.Error("a refused push changed something")
	}
}

func TestSyncArtifacts(t *testing.T) {
	t.Parallel()
	db, md := withArtifacts(t)
	got := readFile(t, md)
	for _, want := range []string{
		"| High | Done in `schema/`; [Note 1](notes/a.md) <!-- gad:task:",
		"| Medium | [Link 1](https://example.com/pull/9), [Note 1](notes/a.md) <!-- gad:task:",
		`| [Note 1](notes/a.md) | A \| pipe | 1.1, 1.2 <!-- gad:artifact:`,
		"| [Mock 1](https://claude.ai/artifact/x) | The page | plan <!-- gad:artifact:",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("file lacks %q:\n%s", want, got)
		}
	}

	// Pushing it back changes nothing, and the links stay out of the tasks' comments. None of the
	// files are there.
	for range 2 {
		if f, stderr := pushOK(t, md, db); f.Created+f.Updated+f.Deleted != 0 || strings.Contains(stderr, "dropped") {
			t.Errorf("push again: %+v\n%s", f, stderr)
		}
	}
	if readFile(t, md) != got {
		t.Error("push again changed the file")
	}
	if out := mustRun(t, "tasks", "get", "basic:1.1", "basic:1.2", "--db", db); strings.Contains(out, "Note 1") {
		t.Errorf("short links got into the comments: %s", out)
	}

	// The table's title, target and tasks can be edited; a row taken out is deleted.
	editFile(t, md, `| A \| pipe | 1.1, 1.2 <!--`, "| Better | 2B.1 <!--")
	editFile(t, md, "| [Mock 1](https://claude.ai/artifact/x) |", "| [Mock 1](https://claude.ai/artifact/y) |")
	src := readFile(t, md)
	row := regexp.MustCompile(`(?m)^\| \[Link 1\].*\n`).FindString(src)
	writeFile(t, md, strings.Replace(src, row, "", 1))
	f, stderr := pushOK(t, md, db)
	if f.Updated != 2 || f.Deleted != 1 || !strings.Contains(stderr, "deleted Link 1 (The PR)") {
		t.Errorf("edits: %+v\n%s", f, stderr)
	}
	if !strings.Contains(stderr, `task 1.1: dropped "[Note 1](notes/a.md)" from Brief comments`) {
		t.Errorf("no warning for links the table no longer gives: %s", stderr)
	}
	as := storedIn(t, db)
	if len(as) != 2 || as[0].Target != "https://claude.ai/artifact/y" || as[1].Title != "Better" || len(as[1].TaskIDs) != 1 || as[1].TaskIDs[0] != task2B1ID {
		t.Errorf("after edits: %+v", as)
	}
	if got := readFile(t, md); strings.Contains(got, "Link 1") || !strings.Contains(got, "Cell with an escaped pipe; [Note 1](notes/a.md)") {
		t.Errorf("file after edits:\n%s", got)
	}
}

func TestSyncArtifactsRefuses(t *testing.T) {
	t.Parallel()
	db, md := withArtifacts(t)
	src := readFile(t, md)
	rule := "|----------|-------|-------|\n"
	id := func() string { return " <!-- gad:artifact:" + plan.NewID() + " --> |\n" }
	for name, c := range map[string]struct{ row, want string }{
		"typed by hand": {"| [Note 2](notes/b.md) | Mine | 1.1 |\n", `gad artifacts create '{"plan_id": "basic", "title": "…", "target": "notes/b.md"`},
		"no link":       {"| Note 2 | Mine | 1.1" + id(), "want a link with its label"},
		"bad label":     {"| [My note](notes/b.md) | Mine | 1.1" + id(), "isn't a label gad gives"},
		"no such task":  {"| [Note 2](notes/b.md) | Mine | 9.9" + id(), `Tasks "9.9"`},
		"script":        {"| [Note 2](javascript:x) | Mine | plan" + id(), "must be a file's path or an http(s) URL"},
		"label twice":   {"| [Note 1](notes/b.md) | Theirs | plan" + id(), "two rows are Note 1"},
	} {
		t.Run(name, func(t *testing.T) {
			writeFile(t, md, strings.Replace(src, rule, rule+c.row, 1))
			refused(t, md, db, c.want)
		})
	}
	writeFile(t, md, strings.Replace(src, "[Mock 1]", "[Note 2]", 1)) // another kind
	refused(t, md, db, "slug isn't mock-<number>")
	from := strings.Index(src, "\n## Artifacts")
	end := from + 1 + strings.Index(src[from+1:], "\n## ")
	section := src[from:end]
	writeFile(t, md, src[:from]+src[end:])
	refused(t, md, db, "its ## Artifacts section is gone, and the plan had 3")
	// Moved to the end of the plan, it's read all the same, and put back under the Task List.
	writeFile(t, md, src[:from]+src[end:]+section)
	pushOK(t, md, db)
	if got := readFile(t, md); strings.Index(got, "\n## Artifacts") != strings.Index(got[:strings.Index(got, "\n## Task Breakdown")], "\n## Artifacts") ||
		!strings.Contains(got, section) {
		t.Errorf("the section isn't back under the Task List:\n%s", got)
	}
}

// withoutWorkflow is a pulled file as gad wrote it before it had a workflow section for every plan.
func withoutWorkflow(t *testing.T, src string) string {
	t.Helper()
	before, rest, ok := strings.Cut(src, "## Task Update Workflow\n")
	_, after, ok2 := strings.Cut(rest, "\n## ")
	if !ok || !ok2 {
		t.Fatalf("no workflow section:\n%s", src)
	}
	return before + "## " + after
}

// TestSyncArtifactsOldFile: files written before plans had an "## Artifacts" section.
func TestSyncArtifactsOldFile(t *testing.T) {
	t.Parallel()
	db, md := synced(t)
	src := readFile(t, md)
	if !strings.Contains(src, noArtifacts+"\n## Project Background") {
		t.Fatalf("a plan with none should have an empty table under the Task List:\n%s", src)
	}
	old := strings.Replace(withoutWorkflow(t, src), noArtifacts, "", 1)
	writeFile(t, md, old)

	// It isn't an edited file: a pull takes it, and so does the push a database is loaded with.
	if _, _ = pushOK(t, md, db); readFile(t, md) != src {
		t.Error("a push should add the section and keep the version")
	}
	writeFile(t, md, old)
	mustRun(t, "sync", "push", md, "--keep-version", "--db", db)
	if readFile(t, md) != old {
		t.Error("--keep-version changed a file nobody edited")
	}
	mustRun(t, "sync", "pull", "basic", "--dir", filepath.Dir(md), "--db", db)

	// An artifact added since: the older file says nothing about it, so a push keeps it.
	writeFile(t, md, old)
	mustRun(t, "artifacts", "create", `{"plan_id": "basic", "title": "N", "target": "notes/n.md", "task_ids": ["1.1"]}`, "--db", db)
	if f, _ := pushOK(t, md, db); f.Deleted != 0 || len(storedIn(t, db)) != 1 {
		t.Errorf("an older file's push: %+v", f)
	}
	if !strings.Contains(readFile(t, md), "[Note 1](notes/n.md) | N | 1.1") {
		t.Error("the file didn't get the artifact")
	}

	// With no base and no version either.
	writeFile(t, md, old)
	dropVersion(t, md)
	if err := os.Remove(filepath.Join(filepath.Dir(md), ".basic"+baseSuffix)); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runWith("", "sync", "push", md, "--resolve=file", "--db", db); code != ExitOK || len(storedIn(t, db)) != 1 {
		t.Errorf("a file with no base: exit %d: %s", code, stderr)
	}
}

// TestSyncArtifactsFreshCheckout stores a plan file from another checkout, artifacts and all.
func TestSyncArtifactsFreshCheckout(t *testing.T) {
	t.Parallel()
	_, md := withArtifacts(t)
	dir := t.TempDir()
	db2, md2 := filepath.Join(dir, "gad.db"), filepath.Join(dir, "basic.md")
	writeFile(t, md2, readFile(t, md))
	pushOK(t, md2, db2)
	as := storedIn(t, db2)
	if len(as) != 3 || as[0].Slug != "link-1" || as[2].Slug != "note-1" || len(as[2].TaskIDs) != 2 {
		t.Errorf("stored from the file: %+v", as)
	}
	if next := artifactsOf(t, mustRun(t, "artifacts", "create", `{"plan_id": "basic", "title": "N", "target": "notes/n.md"}`, "--db", db2)); next[0].Slug != "note-2" {
		t.Errorf("next note there is %s, want note-2", next[0].Slug)
	}
}

// TestSyncArtifactsBothSides: a command ties a task while the file changes the title.
func TestSyncArtifactsBothSides(t *testing.T) {
	t.Parallel()
	db, md := withArtifacts(t)
	mustRun(t, "artifacts", "update", "basic:mock-1", `{"task_ids": ["1.1"]}`, "--db", db)
	editFile(t, md, "| The page | plan", "| The new page | plan")
	pushOK(t, md, db)
	if a := storedIn(t, db)[1]; a.Title != "The new page" || len(a.TaskIDs) != 1 {
		t.Errorf("merged: %+v", a)
	}
}

// TestSyncArtifactsRenumber: two branches each added a Note 2, and whoever merged them renumbered
// one in the file. The database that has it under its old number takes the new one.
func TestSyncArtifactsRenumber(t *testing.T) {
	t.Parallel()
	db, md := withArtifacts(t)
	mustRun(t, "artifacts", "create", `{"plan_id": "basic", "title": "Ours", "target": "notes/ours.md"}`, "--db", db)
	mustRun(t, "sync", "pull", "basic", "--dir", filepath.Dir(md), "--db", db)
	theirs := "| [Note 2](notes/theirs.md) | Theirs | plan <!-- gad:artifact:" + plan.NewID() + " --> |\n"
	editFile(t, md, "| [Note 2](notes/ours.md)", theirs+"| [Note 2](notes/ours.md)")
	refused(t, md, db, "two rows are Note 2 (two branches each added one?). Make one of them Note 3")
	editFile(t, md, "| [Note 2](notes/ours.md)", "| [Note 3](notes/ours.md)")
	if _, stderr := pushOK(t, md, db); !strings.Contains(stderr, "Note 2 (Ours) is now Note 3") {
		t.Errorf("no word of the new number: %s", stderr)
	}
	if as := storedIn(t, db); len(as) != 5 || as[3].Title != "Theirs" || as[4].Title != "Ours" || as[4].Slug != "note-3" {
		t.Errorf("stored: %+v", as)
	}
}
