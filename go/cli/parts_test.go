package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gad/internal/ops"

	"gad/internal/plan"
)

// A plan as an agent writes it: no IDs, no tables for what gad keeps in them, and each wait once.
const newPlanMD = `# Offline mode

Let people read without a network.

- **Created**: 2026-12-04

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------------|
|| **Phase 1: Store** ||||
| 1.1 | Choose a database | ⬜ TODO | High | |
| 1.2 | Save articles | ⬜ TODO | Medium | Waits on 1.1; only text |
|| **Phase 2: Read** ||||
| 2.1 | Show a saved article | ⬜ TODO | Medium | Waits on 1.2, 2026-12-20 and B1 |

## Project Background

People read on trains.

It was asked for twice.

## Task Breakdown

### Task 1.1 — Choose a database

**Design**: Compare two.
**Verification**: A note says which.

### Task 1.2 — Save articles

**Design**: Save the text only.
**Relevant files**: ` + "`store.ts`" + `
**Verification**: go test

### Task 2.1 — Show a saved article

**Design**: no pictures, as decided on the call.

## Work Log

### Task 1.1

- Not started.

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|

### B1 — Which icon?

**Kind**: user_question
**State**: open
**Holds up**:

Which icon shows that an article is saved?

- A: A cloud. Cost: none.
- B: An arrow. Cost: none.

Recommendation: A, because people know it.
`

const newPlan = "2026-12-04-offline-mode"

// partsDB stores newPlanMD, sent as markdown.
func partsDB(t *testing.T) (db string, doc plan.Document, stderr string) {
	t.Helper()
	db = filepath.Join(t.TempDir(), "gad.db")
	out, stderr := runOK(t, newPlanMD, "plans", "create", "--db", db)
	return db, decodePlan(t, out), stderr
}

func decodePlan(t *testing.T, out string) plan.Document {
	t.Helper()
	d, err := plan.Decode(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func runIn(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = Run(Env{
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb,
		Getenv: func(k string) string { return map[string]string{"GAD_SESSION": "human"}[k] },
	}, args)
	return code, out.String(), errb.String()
}

// failsIn runs a command that must fail, print nothing on stdout, and say each of want.
func failsIn(t *testing.T, stdin string, args []string, want ...string) string {
	t.Helper()
	code, out, stderr := runIn(t, stdin, args...)
	if code == ExitOK || out != "" {
		t.Fatalf("%v: exit %d, stdout %q, want a failure", args, code, out)
	}
	for _, w := range want {
		if !strings.Contains(stderr, w) {
			t.Errorf("%v: stderr lacks %q:\n%s", args, w, stderr)
		}
	}
	return stderr
}

func edit(t *testing.T, s string, oldNew ...string) string {
	t.Helper()
	for i := 0; i < len(oldNew); i += 2 {
		if strings.Count(s, oldNew[i]) != 1 {
			t.Fatalf("%q is there %d times in:\n%s", oldNew[i], strings.Count(s, oldNew[i]), s)
		}
		s = strings.Replace(s, oldNew[i], oldNew[i+1], 1)
	}
	return s
}

func changes(t *testing.T, db string) int {
	t.Helper()
	var l struct {
		Changes []json.RawMessage `json:"changes"`
	}
	if err := json.Unmarshal([]byte(mustRun(t, "changes", "list", newPlan, "--db", db)), &l); err != nil {
		t.Fatal(err)
	}
	return len(l.Changes)
}

func TestPlanAsMarkdown(t *testing.T) {
	t.Parallel()
	db, doc, stderr := partsDB(t)
	if doc.Plan.Slug != newPlan || len(doc.Phases) != 2 || len(doc.Tasks) != 3 {
		t.Fatalf("stored %s, %d phases, %d tasks", doc.Plan.Slug, len(doc.Phases), len(doc.Tasks))
	}
	for _, want := range []string{"2 phases, 3 tasks, 4 waits", "1.2 waits on 1.1", `2.1 waits on 1.2, "Not before 2026-12-20", B1`} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if c := doc.Tasks[1].Comments; c == nil || *c != "only text" {
		t.Errorf("1.2's comments: %v, want the wait taken off", c)
	}
	if doc.Tasks[2].Comments != nil || doc.Tasks[1].Design == nil {
		t.Errorf("2.1's comments %v, 1.2's design %v", doc.Tasks[2].Comments, doc.Tasks[1].Design)
	}
	// It reads back from its own markdown: a push of it changes nothing.
	md := filepath.Join(t.TempDir(), newPlan+".md")
	writeFile(t, md, mustRun(t, "plans", "render", newPlan, "--db", db))
	if f, _ := pushOK(t, md, db); f.Created+f.Updated+f.Deleted != 0 {
		t.Errorf("pushing the render changed %+v", f)
	}

	failsIn(t, newPlanMD, []string{"plans", "create", "--db", db}, "already exists", "--slug")
	runOK(t, newPlanMD, "plans", "create", "--db", db, "--slug", "other")
	failsIn(t, "# T\n\n## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|---|---|---|---|\n|| **Phase 1: A** ||||\n| 1.1 | x | Nearly | High | |\n",
		[]string{"plans", "create", "--db", db}, "<stdin>:8:", "Nearly")
	failsIn(t, `{"title": "x"}`, []string{"plans", "create", "--db", db, "--slug", "y"}, "--slug is for markdown")
}

// A plan file sent on stdin is stored as sync push stores it.
func TestPlanAsMarkdownLikePush(t *testing.T) {
	t.Parallel()
	files, _ := filepath.Glob("../testdata/plans/basic.rendered.md")
	real, _ := filepath.Glob("../testdata/plans/repo/*.md") // invented plans of the shapes real ones have
	tried := 0
	for _, f := range append(files, real[max(0, len(real)-2):]...) { // the newest: each takes a second or more
		slug := strings.TrimSuffix(filepath.Base(f), ".md")
		if slug == "AGENTS" || slug == "CLAUDE" || slug == "README" {
			continue
		}
		src, err := os.ReadFile(f) //nolint:gosec // a plan of this repo
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(src, []byte("<!-- gad:plan:")) {
			continue // without IDs the two can't be compared
		}
		tried++
		a, b := filepath.Join(t.TempDir(), "a.db"), filepath.Join(t.TempDir(), "b.db")
		md := filepath.Join(t.TempDir(), slug+".md")
		writeFile(t, md, string(src))
		pushCode, _, pushErr := runIn(t, "", "sync", "push", md, "--db", a)
		code, _, stderr := runIn(t, string(src), "plans", "create", "--slug", slug, "--db", b)
		if pushCode != ExitOK || code != ExitOK {
			// A plan of the older shape, with sections of its own, is refused by both, for the same text. Only the invented
			// plans under repo/ may be of that shape: the rendered fixture is gad's own, and must go in.
			why := func(s string) string { _, after, _ := strings.Cut(s, "keeps text only"); return after }
			legacy := slices.Contains(real, f)
			if !legacy || pushCode == ExitOK || code == ExitOK || why(pushErr) == "" || why(pushErr) != why(stderr) {
				t.Errorf("%s: push: exit %d %s\ncreate: exit %d %s", slug, pushCode, pushErr, code, stderr)
			}
			continue
		}
		// The IDs of what the file has no ID for are made anew.
		clean := func(db string) string {
			s := mustRun(t, "plans", "render", slug, "--db", db)
			return regexp.MustCompile(` ?<!-- gad:[^>]*-->`).ReplaceAllString(s, "")
		}
		if clean(a) != clean(b) {
			t.Errorf("%s: stored otherwise than sync push stores it", slug)
		}
	}
	if tried == 0 {
		t.Error("no plan with IDs to try")
	}
}

func TestTaskAsMarkdown(t *testing.T) {
	t.Parallel()
	db, _, _ := partsDB(t)
	get := func(task string) string {
		return mustRun(t, "tasks", "get", newPlan+":"+task, "--markdown", "--db", db)
	}
	read := get("1.2")
	for _, want := range []string{"### Task 1.2 — Save articles <!-- gad:task:", "**Waits on**: 1.1\n", "**Brief comments**: only text\n", "**Design**: Save the text only."} {
		if !strings.Contains(read, want) {
			t.Errorf("tasks get --markdown lacks %q:\n%s", want, read)
		}
	}

	// Sent back as it was, nothing is recorded.
	n := changes(t, db)
	for _, task := range []string{"1.1", "1.2", "2.1"} {
		if _, stderr := runOK(t, get(task), "tasks", "update", "--db", db); !strings.Contains(stderr, "changed nothing") {
			t.Errorf("%s sent back: %s", task, stderr)
		}
	}
	if got := changes(t, db); got != n {
		t.Errorf("sending tasks back recorded %d changes", got-n)
	}

	// The same wait, named with its plan: it stays.
	runOK(t, edit(t, read, "**Waits on**: 1.1", "**Waits on**: "+newPlan+":1.1"), "tasks", "update", "--db", db)
	if again := get("1.2"); !strings.Contains(again, "**Waits on**: 1.1\n") {
		t.Errorf("waiting on %s:1.1 dropped the wait:\n%s", newPlan, again)
	}
	read = get("1.2")

	// A changed field, an emptied one, waits added and taken off, and a line left out.
	out, stderr := runOK(t, edit(t, read, "Save the text only.", "Save text and titles.", "**Relevant files**: `store.ts`", "**Relevant files**:",
		"**Waits on**: 1.1", `**Waits on**: B1 and "the vendor, at last"`, "**Brief comments**: only text\n", ""), "tasks", "update", "--db", db)
	got := decodeTask(t, out)
	if *got.Design != "Save text and titles." || got.RelevantFiles != nil || got.Comments == nil || *got.Verification != "go test" {
		t.Errorf("stored %+v", got)
	}
	if want := `task 1.2 (Save articles): changed Design, Relevant files, Waits on; waits on "the vendor, at last", B1`; !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
	if md := mustRun(t, "plans", "render", newPlan, "--db", db); !strings.Contains(md, "**Holds up**: 1.2, 2.1") || !strings.Contains(md, "| 1.2 | — | external | the vendor, at last |") {
		t.Errorf("the plan doesn't have 1.2's waits:\n%s", md)
	}

	// The day 2.1 waits on, named bare beside its blocker's title, is the same wait.
	entry := get("2.1")
	if !strings.Contains(entry, `**Waits on**: 1.2, "Not before 2026-12-20", B1`) {
		t.Fatalf("2.1's waits:\n%s", entry)
	}
	runOK(t, edit(t, entry, `"Not before 2026-12-20", B1`, `"Not before 2026-12-20", B1, 2026-12-20`), "tasks", "update", "--db", db)
	if md := mustRun(t, "plans", "render", newPlan, "--db", db); strings.Count(md, "| Not before 2026-12-20 |") != 1 {
		t.Errorf("waiting on the day twice:\n%s", md)
	}
	runOK(t, edit(t, get("2.1"), `"Not before 2026-12-20", B1`, `2026-12-20, B1`), "tasks", "update", "--db", db)
	if md := mustRun(t, "plans", "render", newPlan, "--db", db); strings.Count(md, "| Not before 2026-12-20 |") != 1 {
		t.Errorf("the day, named bare:\n%s", md)
	}

	// A task's entry is only its fields: free text is refused, naming them.
	entry = get("2.1")
	failsIn(t, edit(t, entry, "**Design**: no pictures, as decided on the call.", "**Entry**:\n\n**Decision (from the call)**: no pictures."),
		[]string{"tasks", "update", "--db", db}, "**Design**")
	out, _ = runOK(t, edit(t, entry, "**Design**: no pictures, as decided on the call.", "**Design**: No pictures."), "tasks", "update", "--db", db)
	if got := decodeTask(t, out); got.Design == nil || *got.Design != "No pictures." {
		t.Errorf("2.1's design: %v", got.Design)
	}
}

func TestTaskMarkdownStale(t *testing.T) {
	t.Parallel()
	db, _, _ := partsDB(t)
	ref := newPlan + ":1.2"
	read := mustRun(t, "tasks", "get", ref, "--markdown", "--db", db)
	mustRun(t, "tasks", "update", ref, `{"design": "Theirs."}`, "--db", db)

	// Another field: both are kept.
	out, _ := runOK(t, edit(t, read, "go test", "go test ./..."), "tasks", "update", "--db", db)
	if got := decodeTask(t, out); *got.Design != "Theirs." || *got.Verification != "go test ./..." {
		t.Errorf("stored design %q, verification %q", *got.Design, *got.Verification)
	}
	// The same field: refused, with the newer text, which can be changed and sent back.
	stderr := failsIn(t, edit(t, read, "Save the text only.", "Mine."), []string{"tasks", "update", "--db", db},
		"someone else changed Design too", "**Design**: Theirs.", "tasks[0] (")
	_, now, _ := strings.Cut(stderr, "send it back:\n\n")
	out, _ = runOK(t, edit(t, now, "Theirs.", "Both."), "tasks", "update", "--db", db)
	if got := decodeTask(t, out); *got.Design != "Both." {
		t.Errorf("stored design %q", *got.Design)
	}
	// The version can't be left out, or be one that this database never had.
	noVersion := regexp.MustCompile(` 20\S+Z -->`).ReplaceAllString(read, " -->")
	failsIn(t, noVersion, []string{"tasks", "update", "--db", db}, "has no version", "**Design**: Both.")
	failsIn(t, "### Task 1.2 — X\n\n**Design**: Y\n", []string{"tasks", "update", "--db", db}, "which task?")
	failsIn(t, "### Task 1.2 — X\n\n**Design**: Y\n", []string{"tasks", "update", ref, "--db", db}, "has no version", "**Design**: Both.")
	failsIn(t, regexp.MustCompile(` 20\S+Z -->`).ReplaceAllString(read, " 2020-01-01T00:00:00.000000Z -->"), []string{"tasks", "update", "--db", db}, "no version 2020-01-01")
	failsIn(t, read, []string{"tasks", "update", newPlan + ":1.1", "--db", db}, "this is task")
}

func TestNewTasksAsMarkdown(t *testing.T) {
	t.Parallel()
	db, _, _ := partsDB(t)
	out, stderr := runOK(t, `### Delete old articles

**Priority**: Low
**Waits on**: 1.4, 1.1
**Design**: After 30 days.

- Not the starred ones.

### Task 1.4 — Star an article

**Blocks**: 2.1
**Design**: A button.
`, "tasks", "create", newPlan+":1", "--db", db)
	checkSchema(t, "tasks.v1.json", out)
	if got := taskSlugs(t, out); got != "1.3 1.4" {
		t.Errorf("added %s, want 1.3 1.4", got)
	}
	if !strings.Contains(stderr, "task 1.3 (Delete old articles): added; waits on") || !strings.Contains(stderr, "task 1.4 (Star an article): added") {
		t.Errorf("stderr:\n%s", stderr)
	}
	md := mustRun(t, "plans", "render", newPlan, "--db", db)
	for _, want := range []string{"| 1.3 | 1.4 | task |", "| 1.3 | 1.1 | task |", "| 2.1 | 1.4 | task |", "### Task 1.3 — Delete old articles"} {
		if !strings.Contains(md, want) {
			t.Errorf("the plan lacks %q:\n%s", want, md)
		}
	}
	create := []string{"tasks", "create", newPlan + ":1", "--db", db}
	failsIn(t, "### X\n\n**Design**: Y\n", []string{"tasks", "create", "--db", db}, "which phase?")
	failsIn(t, "### X\n\n**Design**: Y\n", []string{"tasks", "create", newPlan + ":9", "--db", db}, "which phase?")
	failsIn(t, `{"title": "x"}`, create, "wants markdown")
	failsIn(t, mustRun(t, "tasks", "get", newPlan+":1.1", "--markdown", "--db", db), create, "gad tasks update")

	// Text that gad would ignore, or put somewhere else, is refused.
	for in, want := range map[string]string{
		"### X\n\nSome text.\n\n**Design**: Y\n":                      `<stdin>: line 3: "Some text." isn't under a label`,
		"Intro\n\n### X\n":                                            "line 1",
		"### X\n\n**Design**: Y\n\n## Work Log\n":                     "line 5",
		"### X\n\n**Design**: Y\n**Design**: Z\n":                     "a second **Design**",
		"### X\n\n**Design**: Y\n**Options**: Z\n":                    "design: line 2 starts with a bold label",
		"### X\n\n**Design**: Y\n```\nnever closed\n":                 "never closed",
		"### X\n\n**Waits on**: 1.1, only for the size\n":             `waits on "only"`,
		"### X\n\n**Waits on**: 7.7\n":                                "waits on 7.7",
		"### X\n\n**Waits on**: nothing-here:1.1\n":                   "no plan nothing-here",
		"### X\n\n**Status**: Nearly\n":                               `unknown status "Nearly"`,
		"### X\n\n**Priority**: Urgent\n":                             "unknown priority",
		"### Task todo-9 — X\n":                                       "to-do is made with JSON",
		"### Task 1.9\n\n**Design**: Y\n":                             "no title",
		"### X\n\n**Entry**: Y\n":                                     "**Entry** is for",
		"### X\n\n**Design**: Y\n\n### Task 1.1 — Z\n\n**Design**: Y": "slug 1.1 is taken",
	} {
		failsIn(t, in, create, want)
	}
}

func TestSectionAsMarkdown(t *testing.T) {
	t.Parallel()
	db, doc, _ := partsDB(t)
	get := func(id string) string { return mustRun(t, "notes", "get", id, "--markdown", "--db", db) }
	// Project Background is read and sent back by its name, with the plan.
	background := func() string {
		return mustRun(t, "plans", "render", newPlan, "--section", "Project Background", "--db", db)
	}
	read := background()
	if !strings.HasPrefix(read, "## Project Background <!-- gad:section:background 20") || !strings.Contains(read, "on trains.") || strings.Contains(read, "## Task") {
		t.Fatalf("notes get --markdown:\n%s", read)
	}
	n := changes(t, db)
	for _, note := range doc.Notes { // sections, entries and blocks of text
		if out, stderr := runOK(t, get(note.ID), "notes", "update", "--db", db); !strings.Contains(stderr, "no changes") || !strings.Contains(out, `"notes": []`) {
			t.Errorf("%s sent back: %s%s", note.Slug, stderr, out)
		}
	}
	if got := changes(t, db); got != n {
		t.Errorf("sending notes back recorded %d changes", got-n)
	}

	if out, stderr := runOK(t, read, "notes", "update", newPlan, "--db", db); !strings.Contains(stderr, "no changes") || !strings.Contains(out, `"notes": []`) {
		t.Errorf("Project Background sent back: %s%s", stderr, out)
	}
	out, stderr := runOK(t, edit(t, read, "on trains.", "on trains and planes.")+"\nA third time.\n", "notes", "update", newPlan, "--db", db)
	checkSchema(t, "notes.v1.json", out)
	if !strings.Contains(stderr, "1 note changed") || !strings.Contains(out, "A third time.") {
		t.Errorf("stderr %s stdout %s", stderr, out)
	}
	// The section, changed by someone else since: refused, with the newer text. It's one text, so this holds for
	// another paragraph of it too.
	failsIn(t, edit(t, read, "on trains.", "on buses."), []string{"notes", "update", newPlan, "--db", db}, "someone else changed the same text", "trains and planes")
	failsIn(t, edit(t, read, "asked for twice.", "asked for often."), []string{"notes", "update", newPlan, "--db", db}, "someone else changed the same text")
	failsIn(t, read, []string{"notes", "update", "--db", db}, "which plan?", `gad plans update <plan> '{"background": "…"}'`)
	runOK(t, edit(t, background(), "asked for twice.", "asked for often."), "notes", "update", newPlan, "--db", db)
	if now := background(); !strings.Contains(now, "trains and planes") || !strings.Contains(now, "asked for often") || !strings.Contains(now, "A third time") {
		t.Errorf("after two edits:\n%s", now)
	}

	// New text goes last in its section. A section of the plan's own isn't kept.
	runOK(t, "## Work Log\n\n### Task 1.2\n\n- Began.\n", "notes", "create", newPlan, "--db", db)
	failsIn(t, "## Risks\n\nFew.\n", []string{"notes", "create", newPlan, "--db", db}, "## Risks", "note artifact")
	md := mustRun(t, "plans", "render", newPlan, "--db", db)
	if i, j, l := strings.Index(md, "- Not started."), strings.Index(md, "- Began."), strings.Index(md, "\n## Blockers\n"); i < 0 || i > j || j > l {
		t.Errorf("the new text isn't in its place:\n%s", md)
	}
	var log plan.Note
	for _, n := range decodePlan(t, mustRun(t, "plans", "get", "--json", newPlan, "--db", db)).Notes {
		if strings.Contains(n.Body, "Began") {
			log = n
		}
	}
	if string(log.TaskID) != doc.Tasks[1].ID || log.Kind != plan.NoteLog {
		t.Errorf("the log entry: %+v", log)
	}

	update, create := []string{"notes", "update", "--db", db}, []string{"notes", "create", newPlan, "--db", db}
	failsIn(t, read+"\n## Work Log\n\nMore.\n", update, "starts another part")
	failsIn(t, read+"\n```\nopen\n", update, "never closed")
	failsIn(t, "## Project Background\n\nX\n", update, "which note?")
	failsIn(t, "## Future to-dos\n\nX\n", update, "which note?", `--section "Project Background"`, "gad log create <plan>")
	failsIn(t, "## Blockers\n\nX\n", create, "gad blockers create")
	failsIn(t, "## Task Update Workflow\n\nX\n", create, "gad's own text", "## Agent Instructions")
	failsIn(t, "## Additional Notes\n\nX\n", create, "is gone", "gad artifacts create")
	failsIn(t, "### Task 1.2\n\nX\n", create, "heading of the section")
	failsIn(t, "## Work Log\n", create, "no text")
	failsIn(t, "## Work Log\n\nX\n", []string{"notes", "create", "--db", db}, "which plan?")
	failsIn(t, mustRun(t, "tasks", "get", newPlan+":1.1", "--markdown", "--db", db), update, "gad tasks update")
}

func TestReplaceText(t *testing.T) {
	t.Parallel()
	db, _, _ := partsDB(t)
	replace := func(in string, more ...string) []string {
		return append([]string{"plans", "replace", newPlan, in, "--db", db}, more...)
	}
	out, stderr := runOK(t, "", replace(`{"old": "on trains", "new": "on planes"}`)...)
	checkSchema(t, "plan-replace.v1.json", out)
	if !strings.Contains(stderr, "replaced 1; 1 note changed") {
		t.Errorf("stderr %s", stderr)
	}
	failsIn(t, "", replace(`{"old": "Save articles", "new": "Keep articles"}`), "2 times", "Task List: | 1.2 | Save articles", "Task 1.2 — Save articles", "--all")
	if _, stderr = runOK(t, "", replace(`{"old": "Save articles", "new": "Keep articles"}`, "--all")...); !strings.Contains(stderr, "replaced 2; 1 task changed\n") {
		t.Errorf("stderr %s", stderr)
	}
	n := changes(t, db)
	runOK(t, "", replace(`{"old": "on planes", "new": "x"}`, "--dry-run")...)
	failsIn(t, "", replace(`{"old": "nowhere", "new": "x"}`), "doesn't have the text")
	failsIn(t, "", replace(`{"old": "gad:note", "new": "x"}`), "doesn't have the text")
	failsIn(t, "", replace(`{"old": "x"}`), `"new"`)
	failsIn(t, "", replace(`{"old": "⬜ TODO | High", "new": "Nearly | High"}`), newPlan+".md:", "Nearly")
	if got := changes(t, db); got != n {
		t.Errorf("%d changes recorded by a dry run or a failure", got-n)
	}
}

func TestSearchAndSections(t *testing.T) {
	t.Parallel()
	db, _, _ := partsDB(t)
	search := func(args ...string) ops.Found {
		t.Helper()
		out := mustRun(t, append([]string{"plans", "search", "--db", db}, args...)...)
		checkSchema(t, "search.v1.json", out)
		var f ops.Found
		if err := json.Unmarshal([]byte(out), &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	where := func(f ops.Found) string {
		var out []string
		for _, m := range f.Matches {
			out = append(out, m.Entity+" "+strings.TrimPrefix(m.Ref, newPlan+":")+" "+m.Field)
		}
		return strings.Join(out, ", ")
	}
	for text, want := range map[string]string{
		"SAVE THE TEXT": "task 1.2 design",
		"on trains":     "note background body",
		"a cloud":       "blocker B1 body",
		"without a net": "plan " + newPlan + " objective",
		"nowhere":       "",
	} {
		if got := where(search(newPlan, text)); got != want {
			t.Errorf("%q is in %q, want %q", text, got, want)
		}
		if got := where(search(text)); got != want {
			t.Errorf("%q across plans is in %q, want %q", text, got, want)
		}
	}
	if f := search(newPlan, "a", "--limit", "2"); len(f.Matches) != 2 || f.Total < 3 {
		t.Errorf("--limit 2: %d of %d", len(f.Matches), f.Total)
	}
	failsIn(t, "", []string{"plans", "search", "two", "words", "--db", db}, "plan not found", "quotes")

	// A long line is cut around the text, also when lower case has another length.
	long := strings.Repeat("İ", 300) + " here " + strings.Repeat("y", 300)
	if l, ok := ops.Around(long, []rune("here")); !ok || !strings.Contains(l, "here") || len([]rune(l)) > 202 {
		t.Errorf("around: %v, %q", ok, l)
	}

	section := func(title string) string {
		return mustRun(t, "plans", "render", newPlan, "--section", title, "--db", db)
	}
	n := changes(t, db)
	// Project Background is sent back by its name, with its plan; the other sections aren't sent back whole.
	if _, stderr := runOK(t, section("project background"), "notes", "update", newPlan, "--db", db); !strings.Contains(stderr, "no changes") {
		t.Errorf("Project Background sent back: %s", stderr)
	}
	for _, title := range []string{"## Work Log", "Task List", "Task Breakdown"} {
		failsIn(t, section(title), []string{"notes", "update", "--db", db}, "which note?", "gad plans update <plan>")
	}
	if got := changes(t, db); got != n {
		t.Errorf("sending sections back recorded %d changes", got-n)
	}
	if b := section("Blockers"); !strings.HasPrefix(b, "## Blockers\n") || !strings.Contains(b, "### B1 — Which icon?") || strings.Contains(b, "## Links") {
		t.Errorf("Blockers:\n%s", b)
	}
	if l := section("Links"); !strings.HasPrefix(l, "## Links\n\n| From |") {
		t.Errorf("Links:\n%s", l)
	}
	failsIn(t, "", []string{"plans", "render", newPlan, "--section", "Nope", "--db", db}, "Project Background", "Blockers")
}

// TestHeadingFollowsTitle: a task's new title is in its Task Breakdown heading too, which is the task's own.
func TestHeadingFollowsTitle(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	heading := func() string {
		for _, l := range strings.Split(u.run("a", "plans", "render", "p"), "\n") {
			if strings.HasPrefix(l, "### Task 1.1") {
				return strings.TrimSpace(strings.Split(l, "<!--")[0])
			}
		}
		return ""
	}
	u.run("a", "tasks", "update", "p:1.1", `{"title":"Better"}`)
	if got := heading(); got != "### Task 1.1 — Better" {
		t.Errorf("after a new title: %q", got)
	}
}
