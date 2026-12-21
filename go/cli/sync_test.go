package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/ops"
	"gad/internal/plan"
)

// syncMD is a small markdown plan as /plan-create writes one: no ID comments yet.
const syncMD = `# Demo

Try the sync flow.

- **Created**: 2026-12-01
- **Origin**: (none)
- **Related Plans**: (none)

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: Build** ||||
| 1.1 | First | ⬜ TODO | High | |
| 1.2 | Second | ⬜ TODO | Medium | |

## Work Log

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|

## Links

| From | Kind | To | Note |
|------|------|----|------|
`

// syncDir writes syncMD to <tmp>/plans/2026-12-01-demo.md and returns its path and a database path.
func syncDir(t *testing.T) (md, db string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "plans")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	md = filepath.Join(dir, "2026-12-01-demo.md")
	writeFile(t, md, syncMD)
	return md, filepath.Join(dir, "gad.db")
}

func writeFile(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// edit replaces old with new in the file, which must contain old.
func editFile(t *testing.T, path, old, new string) {
	t.Helper()
	s := readFile(t, path)
	if !strings.Contains(s, old) {
		t.Fatalf("%s has no %q", path, old)
	}
	writeFile(t, path, strings.Replace(s, old, new, 1))
}

var idComment = regexp.MustCompile(` <!-- gad:[a-z0-9:-]+( [0-9TZ:.-]+)? -->`)

// rows returns the markdown's Task List and Blockers rows that start with "| <digit>", without ID
// comments.
func rows(md string) []string {
	var out []string
	for _, l := range strings.Split(idComment.ReplaceAllString(md, ""), "\n") {
		if len(l) > 2 && l[0] == '|' && l[2] >= '0' && l[2] <= '9' {
			out = append(out, l)
		}
	}
	return out
}

func filesOf(t *testing.T, out string) Files {
	t.Helper()
	var f Files
	if err := json.Unmarshal([]byte(out), &f); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return f
}

func pushOK(t *testing.T, md, db string) (Files, string) {
	t.Helper()
	code, out, stderr := runWithIDs("", plan.NewID, "sync", "push", md, "--db", db)
	if code != ExitOK {
		t.Fatalf("sync push: exit %d: %s", code, stderr)
	}
	checkSchema(t, "plan-files.v1.json", out)
	return filesOf(t, out), stderr
}

func TestSyncPushCreates(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)
	f, _ := pushOK(t, md, db)
	dir := filepath.Dir(md)
	if f.Slug != "2026-12-01-demo" || f.Markdown != md ||
		f.Cache != filepath.Join(dir, ".2026-12-01-demo.gad.json") || f.Base != filepath.Join(dir, ".2026-12-01-demo.gad.base.json") {
		t.Errorf("files: %+v", f)
	}
	for _, p := range []string{f.Cache, f.Base} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("hidden file: %v", err)
		}
	}
	// The file now carries IDs, and converts back to the stored plan.
	got := readFile(t, md)
	if !strings.Contains(got, "# Demo <!-- gad:plan:"+f.PlanID+" 2") {
		t.Errorf("no plan ID comment:\n%s", got)
	}
	if out := mustRun(t, "plans", "get", "--json", f.PlanID, "--db", db); !strings.Contains(out, `"title": "Second"`) {
		t.Errorf("not stored: %s", out)
	}
	// An unchanged push changes nothing.
	if f2, _ := pushOK(t, md, db); f2.Created+f2.Updated+f2.Deleted != 0 || readFile(t, md) != got {
		t.Errorf("unchanged push: %+v", f2)
	}
}

func TestSyncPushRefuses(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)

	// Not a markdown path: a usage error.
	if code, _, _ := runWith("", "sync", "push", strings.TrimSuffix(md, ".md"), "--db", db); code != ExitUsage {
		t.Errorf("non-.md path: exit %d", code)
	}
	// No appendices: exit 4 with the drafted tables, as convert does.
	noAppendix := filepath.Join(filepath.Dir(md), "x.md")
	writeFile(t, noAppendix, syncMD[:strings.Index(syncMD, "## Blockers")])
	if code, _, stderr := runWith("", "sync", "push", noAppendix, "--db", db); code != ExitFix || !strings.Contains(stderr, "## Blockers") {
		t.Errorf("no appendices: exit %d: %s", code, stderr)
	}
	// --dry-run saves and writes nothing.
	code, out, _ := runWith("", "sync", "push", md, "--dry-run", "--db", db)
	if code != ExitOK || !filesOf(t, out).DryRun || readFile(t, md) != syncMD {
		t.Errorf("--dry-run: exit %d, %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(md), ".2026-12-01-demo.gad.base.json")); err == nil {
		t.Error("--dry-run wrote the base")
	}
	// A stored plan's file with no base and no differences (a fresh checkout): the push
	// saves nothing and writes the base.
	f, _ := pushOK(t, md, db)
	if err := os.Remove(f.Base); err != nil {
		t.Fatal(err)
	}
	if got, _ := pushOK(t, md, db); got.Created+got.Updated+got.Deleted != 0 {
		t.Errorf("no base, no differences: %+v", got)
	}
	if _, err := os.Stat(f.Base); err != nil {
		t.Errorf("no base written: %v", err)
	}
}

func TestSyncPushMerges(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)
	f, _ := pushOK(t, md, db)

	// Edit a title, add a task without an ID comment, and a blocker naming it by number.
	editFile(t, md, "| 1.1 | First |", "| 1.1 | First, renamed |")
	s := readFile(t, md)
	end := strings.Index(s, "| 1.2 | Second")
	end += strings.Index(s[end:], "\n") + 1
	writeFile(t, md, s[:end]+"| 1.3 | Third | ⬜ TODO | Low | |\n"+s[end:])
	editFile(t, md, "|------|----------|------|------|-------|\n", "|------|----------|------|------|-------|\n| 1.1 | 1.3 | task | | open |\n")
	f2, _ := pushOK(t, md, db)
	if f2.Created != 2 || f2.Updated != 1 || f2.PlanID != f.PlanID {
		t.Errorf("edits: %+v", f2)
	}
	want := []string{
		"| 1.1 | First, renamed | 🚫 Blocked | High | Waits on 1.3 |",
		"| 1.2 | Second | ⬜ TODO | Medium | |",
		"| 1.3 | Third | ⬜ TODO | Low | |",
		"| 1.1 | 1.3 | task | | open |",
	}
	if got := rows(readFile(t, md)); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("after edits:\n%s", strings.Join(got, "\n"))
	}

	// A row's ID comment dropped by hand: it keeps its stored ID, matched by number.
	tasks := decodeTasks(t, mustRun(t, "tasks", "list", f.PlanID, "--db", db))
	s = readFile(t, md)
	line := s[strings.Index(s, "| 1.2 | Second"):]
	line = line[:strings.Index(line, "\n")]
	editFile(t, md, line, idComment.ReplaceAllString(line, ""))
	if f3, _ := pushOK(t, md, db); f3.Created+f3.Deleted != 0 {
		t.Errorf("dropped comment: %+v", f3)
	}
	if after := decodeTasks(t, mustRun(t, "tasks", "list", f.PlanID, "--db", db)); after[1].ID != tasks[1].ID {
		t.Errorf("1.2's ID changed: %s → %s", tasks[1].ID, after[1].ID)
	}

	// A removed row is deleted, and named on stderr.
	s = readFile(t, md)
	line = s[strings.Index(s, "| 1.2 | Second"):]
	editFile(t, md, line[:strings.Index(line, "\n")+1], "")
	f4, stderr := pushOK(t, md, db)
	if f4.Deleted != 1 || !strings.Contains(stderr, "deleted task 1.2 (Second)") {
		t.Errorf("delete: %+v %s", f4, stderr)
	}
}

func TestSyncPushCommandsAndConflicts(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)
	f, _ := pushOK(t, md, db)
	tasks := decodeTasks(t, mustRun(t, "tasks", "list", f.PlanID, "--db", db))

	// A change made with a command reaches the file on the next push, even with no edits: the
	// file looked hand-edited.
	mustRun(t, "tasks", "update", tasks[1].ID, `{"title": "From a command"}`, "--db", db)
	pushOK(t, md, db)
	if !strings.Contains(readFile(t, md), "| 1.2 | From a command |") {
		t.Errorf("command change not in the file:\n%s", readFile(t, md))
	}

	// Both sides change 1.1's title: nothing saved, nothing written, and pushing again refuses
	// again. A command also changes 1.2's priority, which the file doesn't touch: either
	// --resolve keeps it, though the file still shows the old priority.
	mustRun(t, "tasks", "update", tasks[0].ID, `{"title": "Command"}`, "--db", db)
	mustRun(t, "tasks", "update", tasks[1].ID, `{"priority": "high"}`, "--db", db)
	editFile(t, md, "| 1.1 | First |", "| 1.1 | File |")
	before := readFile(t, md)
	baseBefore := readFile(t, f.Base)
	for range 2 {
		got := runErr(t, "", "sync", "push", md, "--db", db)
		if !strings.Contains(got, `title differs: yours "File", stored "Command"`) || !strings.Contains(got, "nothing was saved and no file was written") ||
			!strings.Contains(got, "--resolve=file") || !strings.Contains(got, "--resolve=db") {
			t.Errorf("conflict: %s", got)
		}
		if readFile(t, md) != before || readFile(t, f.Base) != baseBefore {
			t.Error("conflict changed the file or its base")
		}
	}
	// --dry-run with a side previews it, saving nothing.
	if _, stderr := runOK(t, "", "sync", "push", md, "--resolve=db", "--dry-run", "--db", db); !strings.Contains(stderr, "settled with --resolve=db") {
		t.Errorf("dry run: %s", stderr)
	}
	if tk := decodeTask(t, mustRun(t, "tasks", "get", tasks[0].ID, "--db", db)); tk.Title != "Command" {
		t.Errorf("dry run saved: %q", tk.Title)
	}
	mustRun(t, "sync", "push", md, "--resolve=file", "--db", db)
	if tk := decodeTasks(t, mustRun(t, "tasks", "get", tasks[0].ID, tasks[1].ID, "--db", db)); tk[0].Title != "File" || tk[1].Priority != plan.PriorityHigh {
		t.Errorf("--resolve=file: title %q, 1.2 priority %s (want File, high)", tk[0].Title, tk[1].Priority)
	}
	if !strings.Contains(readFile(t, md), "| 1.2 | From a command | ⬜ TODO | High |") {
		t.Errorf("file after --resolve=file:\n%s", readFile(t, md))
	}
	// --resolve=db: SQLite's value wins, and the file is rewritten to show it.
	mustRun(t, "tasks", "update", tasks[0].ID, `{"title": "Command again"}`, "--db", db)
	editFile(t, md, "| 1.1 | File |", "| 1.1 | File again |")
	editFile(t, md, "| 1.2 | From a command |", "| 1.2 | Also from the file |")
	mustRun(t, "sync", "push", md, "--resolve=db", "--db", db)
	if tk := decodeTasks(t, mustRun(t, "tasks", "get", tasks[0].ID, tasks[1].ID, "--db", db)); tk[0].Title != "Command again" || tk[1].Title != "Also from the file" {
		t.Errorf("--resolve=db: titles %q, %q", tk[0].Title, tk[1].Title)
	}
	if !strings.Contains(readFile(t, md), "| 1.1 | Command again |") {
		t.Errorf("file after --resolve=db:\n%s", readFile(t, md))
	}
	if code, _, stderr := runWith("", "sync", "push", md, "--resolve=mine", "--db", db); code != ExitUsage || !strings.Contains(stderr, "--resolve is file or db") {
		t.Errorf("bad --resolve: exit %d, %s", code, stderr)
	}
}

func TestSyncPull(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)
	f, _ := pushOK(t, md, db)
	dir := filepath.Dir(md)
	pushed := readFile(t, md)

	// Into an empty directory: the markdown, as pushed, and both hidden files.
	other := filepath.Join(t.TempDir(), "plans")
	out := mustRun(t, "sync", "pull", f.PlanID, "--dir", other, "--db", db)
	checkSchema(t, "plan-files.v1.json", out)
	if got := filesOf(t, out); got.Markdown != filepath.Join(other, "2026-12-01-demo.md") || got.Cache != filepath.Join(other, ".2026-12-01-demo.gad.json") {
		t.Errorf("files: %+v", got)
	}
	if readFile(t, filepath.Join(other, "2026-12-01-demo.md")) != pushed {
		t.Error("pulled markdown differs from the pushed one")
	}

	// Over an unchanged file: it takes a command's change.
	tasks := decodeTasks(t, mustRun(t, "tasks", "list", f.PlanID, "--db", db))
	mustRun(t, "tasks", "update", tasks[0].ID, `{"title": "Pulled"}`, "--db", db)
	mustRun(t, "sync", "pull", f.PlanID, "--dir", dir, "--db", db)
	if !strings.Contains(readFile(t, md), "| 1.1 | Pulled |") {
		t.Errorf("pull over an unchanged file:\n%s", readFile(t, md))
	}

	// Over unpushed edits: refused, unless --discard.
	editFile(t, md, "| 1.2 | Second |", "| 1.2 | Edited |")
	got := runErr(t, "", "sync", "pull", f.PlanID, "--dir", dir, "--db", db)
	if !strings.Contains(got, "has edits that aren't pushed yet") || !strings.Contains(got, "gad sync push "+md) {
		t.Errorf("refusal: %s", got)
	}
	mustRun(t, "sync", "pull", f.PlanID, "--dir", dir, "--discard", "--db", db)
	if strings.Contains(readFile(t, md), "Edited") {
		t.Error("--discard kept the edit")
	}

	// A file with no base is refused too: gad can't tell whether it holds edits.
	if err := os.Remove(filepath.Join(dir, ".2026-12-01-demo.gad.base.json")); err != nil {
		t.Fatal(err)
	}
	if got := runErr(t, "", "sync", "pull", f.PlanID, "--dir", dir, "--db", db); !strings.Contains(got, "has edits that aren't pushed yet") {
		t.Errorf("no base: %s", got)
	}
}

// synced stores basic in a fresh database and pulls it into <tmp>/plans, returning the database
// and the markdown path.
func synced(t *testing.T) (db, md string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "plans")
	db = filepath.Join(filepath.Dir(dir), "gad.db")
	mustRunIn(t, basicJSON, "plans", "create", "--db", db)
	f := filesOf(t, mustRun(t, "sync", "pull", basicID, "--dir", dir, "--db", db))
	return db, f.Markdown
}

// TestSyncFilesMatchStore: after a push, the working copy and base are the stored plan, the file
// is what render prints, and converting the file gives the stored plan back.
func TestSyncFilesMatchStore(t *testing.T) {
	t.Parallel()
	db, md := synced(t)
	editFile(t, md, "| 1.2 | Review it | ⌛ In Progress |", "| 1.2 | Review it | ✅ Completed |")
	f, _ := pushOK(t, md, db)
	if f.Updated != 1 {
		t.Errorf("push: %+v", f)
	}
	stored := mustRun(t, "plans", "get", "--json", basicID, "--db", db)
	version := regexp.MustCompile(`(?m)^  "version": "[^"]+",\n`) // the base's own line
	if base := readFile(t, f.Base); readFile(t, f.Cache) != stored || version.ReplaceAllString(base, "") != stored || base == stored {
		t.Error("working copy or base isn't the stored plan after push")
	}
	if got := mustRun(t, "plans", "render", basicID, "--db", db); got != readFile(t, md) {
		t.Error("render differs from the file push wrote")
	}
	if got := mustRun(t, "plans", "convert", md); asStored(got) != stored {
		t.Errorf("convert of the pushed file differs from the stored plan:\n%s", got)
	}
}

// TestSyncTwoCheckouts is two worktrees' files of one plan, pushed at the same time: edits to
// different fields both land; the same field edited in both is a conflict for one of them, which
// --resolve settles.
func TestSyncTwoCheckouts(t *testing.T) {
	t.Parallel()
	db, _ := synced(t)
	mds := make([]string, 2)
	for i := range mds {
		mds[i] = filesOf(t, mustRun(t, "sync", "pull", basicID, "--dir", filepath.Join(t.TempDir(), "plans"), "--db", db)).Markdown
	}
	editFile(t, mds[0], "| 1.1 | Write the schema | ✅ Completed | High |", "| 1.1 | Write the schema | ✅ Completed | Low |")
	editFile(t, mds[0], "| 2B.1 | Handle a \\| pipe |", "| 2B.1 | From A |")
	editFile(t, mds[1], "| 1.2 | Review it | ⌛ In Progress |", "| 1.2 | Review it | ✅ Completed |")
	editFile(t, mds[1], "| 2B.1 | Handle a \\| pipe |", "| 2B.1 | From B |")

	codes := make(chan int, 2)
	for _, md := range mds {
		go func() { code, _, _ := runWith("", "sync", "push", md, "--db", db); codes <- code }()
	}
	got := []int{<-codes, <-codes}
	if (got[0] != ExitOK || got[1] != ExitError) && (got[0] != ExitError || got[1] != ExitOK) {
		t.Fatalf("exit codes %v, want one 0 and one 1 (the 2B.1 title conflict)", got)
	}
	for _, md := range mds {
		mustRun(t, "sync", "push", md, "--resolve=file", "--db", db)
	}
	var d plan.Document
	if err := json.Unmarshal([]byte(mustRun(t, "plans", "get", "--json", basicID, "--db", db)), &d); err != nil {
		t.Fatal(err)
	}
	slugs := map[string]plan.Task{}
	for _, tk := range d.Tasks {
		slugs[tk.Slug] = tk
	}
	if slugs["1.1"].Priority != plan.PriorityLow || slugs["1.2"].Status != plan.StatusCompleted {
		t.Errorf("an edit was lost: %+v %+v", slugs["1.1"], slugs["1.2"])
	}
	if title := slugs["2B.1"].Title; title != "From A" && title != "From B" {
		t.Errorf("2B.1 title %q", title)
	}
}

// TestSyncBlockersAndLinks: blockers and links written as rows of the appendix tables. One of the old kind user
// becomes an action under the table.
func TestSyncBlockersAndLinks(t *testing.T) {
	t.Parallel()
	db, md := synced(t)
	editFile(t, md, "|------|----------|------|------|-------|\n", "|------|----------|------|------|-------|\n| 1.2 | user | user | approve the schema | open |\n")
	editFile(t, md, "|------|------|----|------|\n", "|------|------|----|------|\n| plan | related | PR #9 | the API change |\n")
	f, stderr := pushOK(t, md, db)
	if f.Created != 2 || !strings.Contains(stderr, "gad: warning: basic:1.2: ⌛ → 🚫: it has an open blocker (B1: user: approve the schema)") {
		t.Errorf("push: %+v\n%s", f, stderr)
	}
	got := readFile(t, md)
	for _, want := range []string{
		"| 1.2 | Review it | 🚫 Blocked | Medium | Waits on B1 <!-- gad:",
		"- **Related Plans**: PR #9 (the API change)",
		"### B1 — approve the schema <!-- gad:blocker:",
		"**Kind**: user_action\n**State**: open\n**Holds up**: 1.2\n",
		"| plan | related | PR #9 | the API change <!-- gad:",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("file lacks %q:\n%s", want, got)
		}
	}

	// Resolve the blocker in the file: 1.2 has no Work Log entry, so it goes to ⬜.
	editFile(t, md, "**State**: open", "**State**: resolved 2026-11-30: approved")
	_, stderr = pushOK(t, md, db)
	if !strings.Contains(stderr, "basic:1.2: 🚫 → ⬜: its blockers have closed") {
		t.Errorf("resolve: %s", stderr)
	}
	if f, _ := pushOK(t, md, db); f.Created+f.Updated+f.Deleted != 0 {
		t.Errorf("push after resolving: %+v", f)
	}
}

// TestSyncActions: an action written in the file, with its steps, files and waits, is saved, edited and read back; a
// push right after a pull changes nothing.
func TestSyncActions(t *testing.T) {
	t.Parallel()
	db, md := synced(t)
	editFile(t, md, "\n## Links", "\n### Merge the branch\n\n**Kind**: user_action\n**Holds up**: 1.2, 2B.1\n**Waits on**: 1.1\n\n1. Look at it.\n2. Merge it.\n\n"+
		"**Relevant files**: `main.go`\n\n### Deploy it\n\n**Kind**: user_action\n**Waits on**: 1.2\n\n## Links")
	_, stderr := pushOK(t, md, db)
	if strings.Contains(stderr, "isn't kept") {
		t.Errorf("push: %s", stderr)
	}
	got := readFile(t, md)
	for _, want := range []string{
		"### B1 — Merge the branch <!-- gad:blocker:",
		"**Kind**: user_action\n**State**: open\n**Holds up**: 1.2, 2B.1\n**Waits on**: 1.1\n\n1. Look at it.\n2. Merge it.\n\n**Relevant files**: `main.go`\n",
		"### B2 — Deploy it <!-- gad:blocker:",
		"| Waits on B1 <!-- gad:",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("file lacks %q:\n%s", want, got)
		}
	}
	if f, _ := pushOK(t, md, db); f.Created+f.Updated+f.Deleted != 0 {
		t.Errorf("push again: %+v", f)
	}
	if again := readFile(t, md); again != got {
		t.Errorf("the file changed:\n%s", again)
	}

	// A command changes what to look at while the file changes what waits: both are kept.
	mustRun(t, "blockers", "update", "basic:B1", `{"relevant_files": "See merge.sh."}`, "--db", db)
	mustRun(t, "blockers", "update", "basic:B2", `{"waits_on": ["B1"]}`, "--db", db)
	editFile(t, md, "**Holds up**: 1.2, 2B.1", "**Holds up**: 2B.1")
	pushOK(t, md, db)
	got = readFile(t, md)
	for _, want := range []string{"**Holds up**: 2B.1\n**Waits on**: 1.1\n\n", "**Relevant files**: See merge.sh.", "**Waits on**: B1\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("file lacks %q:\n%s", want, got)
		}
	}

	// Taking the section out while something waits on it is refused.
	i, j := strings.Index(got, "### B1 — "), strings.Index(got, "### B2 — ")
	writeFile(t, md, strings.Replace(got[:i]+got[j:], "**Waits on**: B1\n", "", 1))
	if code, _, stderr := runWith("", "sync", "push", md, "--db", db); code != ExitError || !strings.Contains(stderr, "blocker B1 can't be deleted: basic:2B.1, basic:B2 wait on it") {
		t.Errorf("exit %d: %s", code, stderr)
	}
}

func TestSyncRetiredAndOldFiles(t *testing.T) {
	t.Parallel()
	db, md := synced(t)
	for _, c := range []struct{ verb, want string }{{"apply", "gad sync push"}, {"pull", "gad sync pull"}} {
		code, _, stderr := runWith("", "plans", c.verb, "x", "--db", db)
		if code != ExitUsage || !strings.Contains(stderr, "plans "+c.verb+" is retired; use "+c.want) {
			t.Errorf("plans %s: exit %d: %s", c.verb, code, stderr)
		}
	}
	old := filepath.Join(filepath.Dir(md), "basic.gad.json")
	writeFile(t, old, "{}")
	if _, stderr := pushOK(t, md, db); !strings.Contains(stderr, "gad: warning: "+old+" is left from gad plans pull and isn't used any more; delete it") {
		t.Errorf("old file: %s", stderr)
	}
}

// TestSyncPushReviewFixes covers PR #4's review: a slug renamed in SQLite survives pushes of the
// old-named file; a file whose plan isn't its base's is refused; a push of a file without its
// appendices says to push again; the recovery hint names the file's directory.
func TestSyncPushReviewFixes(t *testing.T) {
	t.Parallel()
	db, md := synced(t)
	mustRun(t, "plans", "update", basicID, `{"slug": "renamed"}`, "--db", db)
	for i := 0; i < 2; i++ {
		_, stderr := pushOK(t, md, db)
		if !strings.Contains(stderr, "the plan's slug is renamed, but the file is named basic.md") {
			t.Errorf("push %d: no rename warning: %s", i+1, stderr)
		}
		var got struct{ Plan plan.Plan }
		if err := json.Unmarshal([]byte(mustRun(t, "plans", "get", "--json", basicID, "--db", db)), &got); err != nil {
			t.Fatal(err)
		}
		if got.Plan.Slug != "renamed" {
			t.Fatalf("push %d undid the rename: slug %q", i+1, got.Plan.Slug)
		}
	}

	// Another plan's base beside this file: refused, not merged into that plan.
	other, odb := syncDir(t)
	writeFile(t, other, syncMD)
	f, _ := pushOK(t, other, odb)
	mustRunIn(t, basicJSON, "plans", "create", "--db", odb)
	base := readFile(t, filepath.Join(filepath.Dir(md), ".basic.gad.base.json"))
	writeFile(t, f.Base, base)
	if got := runErr(t, "", "sync", "push", other, "--db", odb); !strings.Contains(got, "but its base copy") {
		t.Errorf("mismatched base: %s", got)
	}

	// No appendices: the retry names push, not convert.
	bare, bdb := syncDir(t)
	writeFile(t, bare, syncMD[:strings.Index(syncMD, "## Blockers")])
	code, _, stderr := runWithIDs("", plan.NewID, "sync", "push", bare, "--db", bdb)
	if code != ExitFix || !strings.Contains(stderr, "then run gad sync push "+bare+" again") {
		t.Errorf("no appendices: exit %d: %s", code, stderr)
	}

	if got := pullDiscard(Env{}, "p", "plans/"); got != "gad sync pull p --discard" {
		t.Errorf("pullDiscard in plans/: %q", got)
	}
}

// dropVersion takes the version off a plan file's title, as gad wrote files before it had them.
func dropVersion(t *testing.T, md string) {
	t.Helper()
	s := readFile(t, md)
	old := regexp.MustCompile(`(<!-- gad:plan:[0-9a-f-]+) [0-9TZ:.-]+ -->`)
	if !old.MatchString(s) {
		t.Fatalf("%s has no version", md)
	}
	writeFile(t, md, old.ReplaceAllString(s, "$1 -->"))
}

// taskRows is each task's number, title and status as stored, by number.
func taskRows(t *testing.T, planID, db string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, tk := range decodeTasks(t, mustRun(t, "tasks", "list", planID, "--db", db)) {
		out[tk.Slug] = tk.Title + ", " + string(tk.Status)
	}
	return out
}

// TestSyncOlderFile: git puts back a plan file from before newer work, and
// the next push keeps that work.
func TestSyncOlderFile(t *testing.T) {
	t.Parallel()
	// start stores the plan, then closes 1.1 and adds 1.4 with a push. It returns the file from before.
	start := func(t *testing.T) (md, db string, f Files, older string) {
		md, db = syncDir(t)
		f, _ = pushOK(t, md, db)
		older = readFile(t, md)
		editFile(t, md, "| 1.1 | First | ⬜ TODO |", "| 1.1 | First | ✅ Completed |")
		editFile(t, md, "| 1.2 | Second |", "| 1.4 | Newer | ⬜ TODO | Low | |\n| 1.2 | Second |")
		pushOK(t, md, db)
		return md, db, f, older
	}
	check := func(t *testing.T, f Files, db, second string) {
		t.Helper()
		got := taskRows(t, f.PlanID, db)
		if got["1.1"] != "First, completed" || got["1.4"] != "Newer, todo" || got["1.2"] != second {
			t.Errorf("stored: %v", got)
		}
	}
	const close12From, close12To = "| 1.2 | Second | ⬜ TODO |", "| 1.2 | Second | ✅ Completed |"

	t.Run("case 6: pushed as it is", func(t *testing.T) {
		md, db, f, older := start(t)
		writeFile(t, md, older)
		got, stderr := pushOK(t, md, db)
		if got.Created+got.Updated+got.Deleted != 0 || strings.Contains(stderr, "deleted") {
			t.Errorf("push: %+v %s", got, stderr)
		}
		check(t, f, db, "Second, todo")
		if s := readFile(t, md); !strings.Contains(s, "| 1.4 | Newer |") || !strings.Contains(s, "| 1.1 | First | ✅ Completed |") {
			t.Errorf("the file didn't get the newer work:\n%s", s)
		}
	})
	t.Run("cases 7 and 13: edited, then pushed", func(t *testing.T) {
		md, db, f, older := start(t)
		writeFile(t, md, older)
		editFile(t, md, close12From, close12To)
		if got, _ := pushOK(t, md, db); got.Updated != 1 || got.Created+got.Deleted != 0 {
			t.Errorf("push: %+v", got)
		}
		check(t, f, db, "Second, completed")
	})
	t.Run("case 5: no base", func(t *testing.T) {
		md, db, f, older := start(t)
		writeFile(t, md, older)
		_ = os.Remove(f.Base)
		editFile(t, md, close12From, close12To)
		pushOK(t, md, db)
		check(t, f, db, "Second, completed")
	})
	t.Run("both changed one field", func(t *testing.T) {
		md, db, f, older := start(t)
		writeFile(t, md, older)
		editFile(t, md, "| 1.1 | First | ⬜ TODO |", "| 1.1 | First | ⏸️ Paused |")
		if got := runErr(t, "", "sync", "push", md, "--db", db); !strings.Contains(got, `status differs: yours "paused", stored "completed"`) || !strings.Contains(got, "1 conflict(s)") {
			t.Errorf("push: %s", got)
		}
		check(t, f, db, "Second, todo")
	})
	t.Run("case 8: a newer file over an old base", func(t *testing.T) {
		md, db, f, older := start(t)
		newer := readFile(t, md)
		other := filepath.Join(t.TempDir(), "plans", filepath.Base(md)) // a second checkout, still at the older file
		mustRun(t, "sync", "pull", f.PlanID, "--dir", filepath.Dir(other), "--db", db)
		writeFile(t, other, older)
		oldBase := strings.Replace(readFile(t, f.Base), `"completed"`, `"todo"`, 1)
		writeFile(t, filepath.Join(filepath.Dir(other), filepath.Base(f.Base)), regexp.MustCompile(`"version": "[^"]+"`).ReplaceAllString(oldBase, `"version": "2026-01-01T00:00:00.000000Z"`))
		writeFile(t, other, newer) // git merge brings it
		if got, _ := pushOK(t, other, db); got.Created+got.Updated+got.Deleted != 0 {
			t.Errorf("push: %+v", got)
		}
		check(t, f, db, "Second, todo")
	})
	// Git merged two branches' files, keeping the older title: 1.4's row is in the file and SQLite, but
	// not in the version the title names.
	t.Run("merged by git", func(t *testing.T) {
		md, db, f, older := start(t)
		title := strings.SplitN(older, "\n", 2)[0]
		merged := title + "\n" + strings.SplitN(readFile(t, md), "\n", 2)[1]
		writeFile(t, md, merged)
		if got, _ := pushOK(t, md, db); got.Created+got.Updated+got.Deleted != 0 {
			t.Errorf("push: %+v", got)
		}
		check(t, f, db, "Second, todo")
		writeFile(t, md, strings.Replace(merged, "| 1.4 | Newer |", "| 1.4 | Other |", 1))
		if got := runErr(t, "", "sync", "push", md, "--db", db); !strings.Contains(got, `title differs: yours "Other", stored "Newer"`) {
			t.Errorf("changed on one side: %s", got)
		}
	})
	t.Run("a version this database doesn't have", func(t *testing.T) {
		md, db, f, older := start(t)
		v := regexp.MustCompile(` 20[0-9TZ:.-]+ -->`)
		writeFile(t, md, v.ReplaceAllString(older, " 2026-01-01T00:00:00.000000Z -->"))
		got := runErr(t, "", "sync", "push", md, "--db", db)
		if !strings.Contains(got, `status differs: yours "todo", stored "completed"`) || !strings.Contains(got, "a version this database doesn't have, 2026-01-01") {
			t.Errorf("older: %s", got)
		}
		check(t, f, db, "Second, todo")
	})
	t.Run("a file from before versions", func(t *testing.T) {
		md, db, f, older := start(t)
		writeFile(t, md, older)
		dropVersion(t, md)
		if got := runErr(t, "", "sync", "push", md, "--db", db); !strings.Contains(got, `status differs: yours "todo", stored "completed"`) || !strings.Contains(got, "from before gad wrote a plan's version") {
			t.Errorf("push: %s", got)
		}
		check(t, f, db, "Second, todo")
	})
	t.Run("case 4: one number for two new tasks", func(t *testing.T) {
		md, db, _, older := start(t)
		writeFile(t, md, older)
		editFile(t, md, "| 1.2 | Second |", "| 1.4 | Mine | ⬜ TODO | Low | |\n| 1.2 | Second |")
		if got := runErr(t, "", "sync", "push", md, "--db", db); !strings.Contains(got, "task 1.4 (Mine) is new in your file, but SQLite already has a task 1.4 (Newer); give yours another number") {
			t.Errorf("push: %s", got)
		}
	})
	t.Run("case 10: the plan is stored, and the file doesn't say so", func(t *testing.T) {
		md, db, f, _ := start(t)
		_ = os.Remove(f.Base)
		writeFile(t, md, syncMD)
		if got := runErr(t, "", "sync", "push", md, "--db", db); !strings.Contains(got, "already exists ("+f.PlanID+")") || !strings.Contains(got, "gad sync pull "+f.PlanID+" --db "+ops.ShellArg(db)+" --dir "+ops.ShellArg(filepath.Dir(md))+" --discard") {
			t.Errorf("push: %s", got)
		}
	})
}

// TestSyncOlderFileOtherPlan: an older file names a task in another plan by the number it had then. The
// task has been renumbered since, and another has its number: the blocker still waits on the same task.
func TestSyncOlderFileOtherPlan(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)
	mustRunIn(t, basicJSON, "plans", "create", "--db", db)
	editFile(t, md, "|------|----------|------|------|-------|\n", "|------|----------|------|------|-------|\n| 1.1 | basic:1.2 | task | | open |\n")
	f, _ := pushOK(t, md, db)
	older := readFile(t, md)
	blocker := func() string {
		var d plan.Document
		if err := json.Unmarshal([]byte(mustRun(t, "plans", "get", "--json", f.PlanID, "--db", db)), &d); err != nil || len(d.Blockers) != 1 {
			t.Fatalf("%v: %+v", err, d.Blockers)
		}
		return string(d.Blockers[0].BlockingTaskID)
	}
	was := blocker()
	mustRun(t, "tasks", "update", "basic:1.2", `{"slug": "1.9"}`, "--db", db)
	mustRun(t, "tasks", "create", `{"phase_id": "basic:1", "slug": "1.2", "title": "Another"}`, "--db", db)
	mustRun(t, "tasks", "update", "2026-12-01-demo:1.2", `{"priority": "low"}`, "--db", db)
	pushOK(t, md, db)

	writeFile(t, md, older)
	pushOK(t, md, db)
	if got := blocker(); got != was {
		t.Errorf("the blocker moved from %s to %s", was, got)
	}
	if !strings.Contains(readFile(t, md), "| 1.1 | basic:1.9 | task |") {
		t.Errorf("file:\n%s", readFile(t, md))
	}
}

// TestSyncFreshCheckout: a stored plan's file with no base and no version, as a clone has one from before
// gad wrote versions (with one it's merged: TestSyncOlderFile, case 5). The file retitles
// 1.1 and adds 1.3 (no ID comment); SQLite retitles 1.1 and raises 1.2's priority. With no
// base, both differences are conflicts and the addition isn't; --resolve settles them.
func TestSyncFreshCheckout(t *testing.T) {
	t.Parallel()
	for _, side := range []string{"file", "db"} {
		t.Run(side, func(t *testing.T) {
			md, db := syncDir(t)
			f, _ := pushOK(t, md, db)
			tasks := decodeTasks(t, mustRun(t, "tasks", "list", f.PlanID, "--db", db))
			mustRun(t, "tasks", "update", tasks[0].ID, `{"title": "JSON schema"}`, "--db", db)
			mustRun(t, "tasks", "update", tasks[1].ID, `{"priority": "high"}`, "--db", db)
			_ = os.Remove(f.Base) // the fresh clone: the file as committed, no hidden files
			_ = os.Remove(f.Cache)
			dropVersion(t, md)
			editFile(t, md, "| 1.1 | First |", "| 1.1 | SQL schema |")
			editFile(t, md, "| 1.2 | Second | ⬜ TODO | Medium | <!--", "| 1.3 | Third | ⬜ TODO | Low | |\n| 1.2 | Second | ⬜ TODO | Medium | <!--")
			before := readFile(t, md)

			// Pull refuses over the unpushed file, naming push and --resolve.
			if got := runErr(t, "", "sync", "pull", f.PlanID, "--dir", filepath.Dir(md), "--db", db); !strings.Contains(got, "gad sync push "+md) || !strings.Contains(got, "--resolve") {
				t.Errorf("pull: %s", got)
			}
			// A plain push reports both conflicts, saves nothing and writes nothing, every time.
			for range 2 {
				got := runErr(t, "", "sync", "push", md, "--db", db)
				if !strings.Contains(got, `title differs: yours "SQL schema", stored "JSON schema"`) || !strings.Contains(got, `priority differs: yours "medium", stored "high"`) ||
					!strings.Contains(got, "2 conflict(s)") || !strings.Contains(got, "has no base copy") {
					t.Errorf("push: %s", got)
				}
				if readFile(t, md) != before {
					t.Error("push changed the file")
				}
				if _, err := os.Stat(f.Base); err == nil {
					t.Error("push wrote a base")
				}
			}
			mustRun(t, "sync", "push", md, "--resolve="+side, "--db", db)
			got := map[string]plan.StoredTask{}
			for _, tk := range decodeTasks(t, mustRun(t, "tasks", "list", f.PlanID, "--db", db)) {
				got[tk.Slug] = tk
			}
			want1, want2 := "SQL schema", plan.PriorityMedium
			if side == "db" {
				want1, want2 = "JSON schema", plan.PriorityHigh
			}
			if got["1.1"].Title != want1 || got["1.2"].Priority != want2 || got["1.3"].Title != "Third" {
				t.Errorf("after --resolve=%s: 1.1 %q, 1.2 %s, 1.3 %q", side, got["1.1"].Title, got["1.2"].Priority, got["1.3"].Title)
			}
			if _, err := os.Stat(f.Base); err != nil {
				t.Errorf("no base after --resolve=%s", side)
			}
			pushOK(t, md, db) // the checkout now has a base: a plain push is clean
		})
	}
}

// TestSectionIntros: a plan stored from a JSON document with no
// section text gets the template's intros under Task Breakdown, Work Log and Future to-dos, as
// stored notes of each section's kind; its render pushes back with no changes; and a section that
// has its own opening text keeps it.
func TestSectionIntros(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "plans")
	db := filepath.Join(filepath.Dir(dir), "gad.db")
	mustRunIn(t, `{"plan": {"slug": "bare", "title": "Bare"}, "notes": [{"kind": "log", "body": "Our own log intro."}]}`, "plans", "create", "--db", db)
	notes := notesOf(t, mustRun(t, "notes", "list", "bare", "--db", db))
	kinds := map[plan.NoteKind]int{}
	for _, n := range notes {
		kinds[n.Kind]++
	}
	// Task Breakdown's intro is a paragraph and four list items; Work Log keeps its own text.
	if kinds[plan.NoteBreakdown] != 5 || kinds[plan.NoteLog] != 1 || kinds[plan.NoteTodos] != 1 || kinds[plan.NoteSection] != 4 { // and Task List
		t.Fatalf("note kinds %v", kinds)
	}
	f := filesOf(t, mustRun(t, "sync", "pull", "bare", "--dir", dir, "--db", db))
	md := readFile(t, f.Markdown)
	for _, want := range []string{
		"## Task Breakdown <!-- gad:note:", "Implementation design doc, one entry per task",
		"## Work Log <!-- gad:note:", "Our own log intro.",
		"## Future to-dos <!-- gad:note:", "When the user tells you to save a task for later",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("render lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "Task-keyed log.") {
		t.Errorf("Work Log got the template intro over its own text:\n%s", md)
	}
	got, _ := pushOK(t, f.Markdown, db)
	if got.Created+got.Updated+got.Deleted != 0 || readFile(t, f.Markdown) != md {
		t.Errorf("push of the render changed the plan: %+v", got)
	}
	// Saving again adds nothing.
	if n := len(notesOf(t, mustRun(t, "notes", "list", "bare", "--db", db))); n != len(notes) {
		t.Errorf("%d notes after the push, want %d", n, len(notes))
	}
}

// TestSyncKeepVersion: loading an unedited file into another database leaves the file as it is, and later
// edits still merge. An edited file gets a new version, flag or not, once its contents are saved.
func TestSyncKeepVersion(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)
	f, _ := pushOK(t, md, db)
	committed := readFile(t, md)

	// A new checkout: the file from git, no hidden files, an empty database.
	for _, p := range []string{f.Base, f.Cache} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	db2 := filepath.Join(t.TempDir(), "gad.db")
	mustRun(t, "sync", "push", md, "--keep-version", "--db", db2)
	if readFile(t, md) != committed {
		t.Error("loading changed the file")
	}
	pushOK(t, md, db2)
	if readFile(t, md) != committed {
		t.Error("pushing it again, unedited, changed the file")
	}

	// An edit in the file and one in SQLite merge, and the file gets a new version.
	mustRun(t, "tasks", "update", f.Slug+":1.1", `{"title": "Renamed"}`, "--db", db2)
	editFile(t, md, "| 1.2 | Second | ⬜ TODO |", "| 1.2 | Second | ✅ Completed |")
	pushOK(t, md, db2)
	if got := taskRows(t, f.PlanID, db2); got["1.1"] != "Renamed, todo" || got["1.2"] != "Second, completed" {
		t.Errorf("merged: %v", got)
	}
	if v := mdplan.Version([]byte(readFile(t, md))); v == "" || v == mdplan.Version([]byte(committed)) {
		t.Errorf("version after an edit: %q", v)
	}

	// Git puts the loaded file back. Its version isn't in this database's history, so the push stops.
	writeFile(t, md, committed)
	if got := runErr(t, "", "sync", "push", md, "--db", db2); !strings.Contains(got, "2 conflict(s)") || !strings.Contains(got, "a version this database doesn't have") {
		t.Errorf("push of the older file: %s", got)
	}
	if got := taskRows(t, f.PlanID, db2); got["1.1"] != "Renamed, todo" || got["1.2"] != "Second, completed" {
		t.Errorf("after the older file: %v", got)
	}
}

// A Task Breakdown field taken out of the file is emptied, or a conflict when gad can't tell whose edit it is.
func TestSyncClearsField(t *testing.T) {
	t.Parallel()
	const entry = "**Design**: Old design.\n"
	start := func(t *testing.T) (md, db string, f Files) {
		md, db = syncDir(t)
		editFile(t, md, "## Work Log\n", "## Task Breakdown\n\n### Task 1.1\n\n"+entry+"**Verification**: A test.\n\n## Work Log\n")
		f, _ = pushOK(t, md, db)
		return md, db, f
	}
	design := func(t *testing.T, f Files, db string) *string {
		t.Helper()
		return decodeTask(t, mustRun(t, "tasks", "get", f.Slug+":1.1", "--db", db)).Design
	}
	t.Run("with a base", func(t *testing.T) {
		md, db, f := start(t)
		if design(t, f, db) == nil {
			t.Fatal("no design to clear")
		}
		editFile(t, md, entry, "")
		pushOK(t, md, db)
		if d := design(t, f, db); d != nil {
			t.Errorf("design is still %q", *d)
		}
	})
	t.Run("in a task both sides added", func(t *testing.T) {
		md, db := syncDir(t)
		f, _ := pushOK(t, md, db)
		title := strings.SplitN(readFile(t, md), "\n", 2)[0] // from before 1.4
		mustRun(t, "tasks", "create", `{"phase_id": "`+f.Slug+`:1", "slug": "1.4", "title": "Newer", "design": "Old design."}`, "--db", db)
		pushOK(t, md, db)
		merged := title + "\n" + strings.SplitN(readFile(t, md), "\n", 2)[1]
		if !strings.Contains(merged, entry) {
			t.Fatalf("no design in the file:\n%s", merged)
		}
		writeFile(t, md, strings.Replace(merged, entry, "**Verification**: A test.\n", 1))
		if got := runErr(t, "", "sync", "push", md, "--db", db); !strings.Contains(got, "design differs") {
			t.Errorf("push: %s", got)
		}
	})
}
