package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
)

// buildGad builds the binary into a temporary directory.
func buildGad(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "gad")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	// A gad in a checkout of gad (a TMPDIR inside one) would use that checkout's database when a test gives no --db.
	cmd := exec.Command(bin, "config", "show", "--json")
	cmd.Dir, cmd.Env = t.TempDir(), gadEnv(t)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("gad config show: %v", err)
	}
	var shown struct {
		Config struct {
			Runtime struct {
				Mode string `json:"mode"`
			} `json:"runtime"`
		} `json:"config"`
	}
	if err := json.Unmarshal(out, &shown); err != nil || shown.Config.Runtime.Mode != "global" {
		t.Fatalf("the test's gad, %s, runs as %q, not as an installed one, %v: set TMPDIR outside a checkout of gad", bin, shown.Config.Runtime.Mode, err)
	}
	return bin
}

func runGad(t *testing.T, bin string, stdin []byte, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = t.TempDir() // outside the checkout, so its .config/gad/config.toml isn't a repo layer
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Env = gadEnv(t) // only --db decides; writes need a session
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("gad %v: %v\n%s", args, err, errb.String())
	}
	return out.Bytes()
}

// gadEnv is the environment the built gad runs in. It never reads the machine's global config
// (~/.config/gad), never delegates to a repo's own build, and logs into a temporary directory.
// Each gad also runs in a temp working directory (cmd.Dir), so this repo's .config/gad/config.toml is
// never a repo layer for it. A command run without --db gets the throwaway global dir's database, never the
// repo's .config/gad/gad.db. The deprecated env vars that set a setting are cleared, so no warning is printed.
func gadEnv(t *testing.T) []string {
	t.Helper()
	dir := t.TempDir()
	return append(noAgentEnv(), "GAD_DB=", "GAD_SERVER=", "GAD_SESSION=human", "GAD_ACTOR=", "GAD_LOG_LEVEL=", "GAD_API_PORT=", "GAD_UI_PORT=",
		"GAD_HOME="+filepath.Join(dir, "home"), "XDG_CONFIG_HOME=", "GAD_DELEGATED=1")
}

var uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`)

// TestRoundTrip runs `gad plans convert basic.md | gad plans create`, then `gad plans get <id>`,
// against a new database, and then re-imports freshly converted markdown with `gad plans update`.
func TestRoundTrip(t *testing.T) {
	t.Parallel()
	bin := buildGad(t)
	db := filepath.Join(t.TempDir(), "tmp.db")
	md, err := filepath.Abs("testdata/plans/basic.md") // gad runs in a temp dir
	if err != nil {
		t.Fatal(err)
	}

	// First import: every row is new, so get gives back convert's output byte for byte.
	converted := runGad(t, bin, nil, "plans", "convert", md)
	if created := runGad(t, bin, converted, "plans", "create", "--db", db); string(created) != asStored(string(converted)) {
		t.Fatalf("create printed something other than the stored plan:\n%s", created)
	}
	id := string(uuidRe.Find(converted)) // the plan's ID comes first
	read := runGad(t, bin, nil, "plans", "get", "--json", "--db", db, id)
	if string(read) != asStored(string(converted)) {
		t.Fatalf("read differs from convert:\n--- convert\n%s\n--- read\n%s", converted, read)
	}

	// Re-import: new IDs from convert, but get returns the first run's IDs and nothing else changes.
	again := runGad(t, bin, nil, "plans", "convert", md)
	if bytes.Equal(again, converted) {
		t.Fatal("second convert made the same IDs")
	}
	if !bytes.Equal(uuidRe.ReplaceAll(again, nil), uuidRe.ReplaceAll(converted, nil)) {
		t.Fatal("second convert differs in more than IDs")
	}
	runGad(t, bin, again, "plans", "update", "--db", db, id)
	if reread := runGad(t, bin, nil, "plans", "get", "--json", "--db", db, id); string(reread) != asStored(string(converted)) {
		t.Fatalf("after re-import, read isn't the first run's output:\n%s", reread)
	}
}

// TestBrokenPipeAfterSave: a reader that closes the pipe before gad has
// written its output (gad … | head) gets exit 3 and a message, not a silent kill by SIGPIPE, and
// the change is saved.
func TestBrokenPipeAfterSave(t *testing.T) {
	t.Parallel()
	bin := buildGad(t)
	db := filepath.Join(t.TempDir(), "gad.db")
	basic, err := os.ReadFile("testdata/plans/basic.json")
	if err != nil {
		t.Fatal(err)
	}
	runGad(t, bin, basic, "plans", "create", "--db", db)

	// Far more output than a pipe buffers (64 KiB), so gad is still writing when the pipe closes.
	var items []string
	for i := range 600 {
		items = append(items, fmt.Sprintf(`{"phase_id": "00000000-0000-7000-8000-000000000002", "title": "t%d"}`, i))
	}
	cmd := exec.Command(bin, "tasks", "create", "--db", db)
	cmd.Dir = t.TempDir()
	cmd.Stdin = strings.NewReader(`{"tasks": [` + strings.Join(items, ",") + `]}`)
	cmd.Env = gadEnv(t)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(stdout, make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	stdout.Close() //nolint:errcheck // closing the pipe early is what this test does
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("want exit 3, got %v (stderr %q)", err, errb.String())
	}
	if !strings.Contains(errb.String(), "gad: saved, but couldn't write the output:") {
		t.Errorf("stderr %q", errb.String())
	}
	if n := bytes.Count(runGad(t, bin, nil, "tasks", "list", "--db", db, "00000000-0000-7000-8000-000000000001"), []byte(`"plan_id"`)); n != 604 { // one a task: a worked_in machine has an "id" too
		t.Errorf("tasks stored: %d, want 604", n)
	}
}

// TestSyncWorkflow runs the authoring workflow on the built binary:
// write a plan's markdown and push it; change it with commands (a new phase, a task with Task
// Breakdown fields, a renumbered phase) and in the file (a new task, a Work Log entry and a
// blocker naming it by number); push after each. The file ends up with every change, and
// converting it gives back the stored plan.
func TestSyncWorkflow(t *testing.T) {
	t.Parallel()
	bin := buildGad(t)
	dir := filepath.Join(t.TempDir(), "plans")
	db := filepath.Join(filepath.Dir(dir), "gad.db")
	md := filepath.Join(dir, "2026-12-01-e2e.md")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		if err := os.WriteFile(md, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		b, err := os.ReadFile(md)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write(`# End to end

Write, push, change, push.

- **Created**: 2026-12-01
- **Origin**: (none)
- **Related Plans**: (none)

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: Build** ||||
| 1.1 | First | ⬜ TODO | High | |

## Task Breakdown

## Work Log

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|

## Links

| From | Kind | To | Note |
|------|------|----|------|
`)
	// 1. The first push stores the plan.
	out := runGad(t, bin, nil, "sync", "push", md, "--db", db)
	planID := string(uuidRe.Find(out))

	// 2. Commands: a phase (label 2), and a task in it with Task Breakdown fields.
	phaseID := string(uuidRe.Find(runGad(t, bin, nil, "phases", "create", `{"plan_id": "`+planID+`", "title": "Verify"}`, "--db", db)))
	runGad(t, bin, nil, "tasks", "create", `{"phase_id": "`+phaseID+`", "title": "Check it",
		"design": "Run the suite.", "verification": "go test ./..."}`, "--db", db)

	// 3. The file: a new task, a Work Log entry and a blocker, each naming 1.2 by number.
	s := read()
	end := strings.Index(s, "| 1.1 | First")
	end += strings.Index(s[end:], "\n") + 1
	s = s[:end] + "| 1.2 | Second | ⬜ TODO | Medium | |\n" + s[end:]
	log := strings.Index(s, "## Work Log")
	log += strings.Index(s[log:], "\n") + 1
	s = s[:log] + "\n### Task 1.2\n- started\n" + s[log:]
	s = strings.Replace(s, "|------|----------|------|------|-------|\n", "|------|----------|------|------|-------|\n| 1.2 | user | user | approve | open |\n", 1)
	write(s)
	runGad(t, bin, nil, "sync", "push", md, "--db", db)
	got := idComment.ReplaceAllString(read(), "")
	for _, want := range []string{
		"|| **Phase 2: Verify** ||||",            // from the command
		"| 2.1 | Check it | ⬜ TODO | Medium | |", // from the command
		"### Task 2.1 — Check it\n\n**Design**: Run the suite.\n**Verification**: go test ./...",
		"| 1.2 | Second | 🚫 Blocked | Medium | Waits on B1 |", // from the file
		"### Task 1.2\n\n- started",
		"### B1 — approve", "**State**: open\n**Holds up**: 1.2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("after the second push, the file lacks %q:\n%s", want, got)
		}
	}

	// 4. Renumber phase 1 to 3 with a command; an unchanged push brings it into the file.
	phase1 := string(uuidRe.Find([]byte(s[strings.Index(s, "**Phase 1: Build**"):])))
	runGad(t, bin, nil, "phases", "update", phase1, `{"slug": "3"}`, "--db", db)
	runGad(t, bin, nil, "sync", "push", md, "--db", db)
	got = idComment.ReplaceAllString(read(), "")
	for _, want := range []string{"|| **Phase 3: Build** ||||", "| 3.1 | First |", "| 3.2 | Second |", "### Task 3.2\n\n- started", "**Holds up**: 3.2"} {
		if !strings.Contains(got, want) {
			t.Errorf("after renumbering, the file lacks %q:\n%s", want, got)
		}
	}

	// 5. The file converts to the stored plan, and pushing it again changes nothing.
	if conv, stored := runGad(t, bin, nil, "plans", "convert", md), runGad(t, bin, nil, "plans", "get", "--json", planID, "--db", db); asStored(string(conv)) != string(stored) {
		t.Errorf("convert of the file differs from the stored plan:\n%s\n---\n%s", conv, stored)
	}
	if out := runGad(t, bin, nil, "sync", "push", md, "--db", db); !bytes.Contains(out, []byte(`"created": 0,
  "updated": 0,
  "deleted": 0`)) {
		t.Errorf("last push: %s", out)
	}
}

var idComment = regexp.MustCompile(` <!-- gad:[a-z0-9:-]+( [0-9TZ:.-]+)? -->`)

// TestCLIOnlyPlan builds a plan with commands only, on the built binary: plans create from a title, a phase, tasks
// with Task Breakdown fields, a Background note, a Work Log entry, a to-do, a blocker and a link.
// The pulled file has every section of the /plan-create template, and pushing it changes nothing.
func TestCLIOnlyPlan(t *testing.T) {
	t.Parallel()
	bin := buildGad(t)
	dir := t.TempDir()
	db := filepath.Join(dir, "gad.db")
	gad := func(args ...string) string {
		t.Helper()
		return string(runGad(t, bin, nil, append(args, "--db", db)...))
	}
	field := func(out, re string) string {
		t.Helper()
		m := regexp.MustCompile(re).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("no %s in:\n%s", re, out)
		}
		return m[1]
	}
	idOf := func(out, key string) string { return field(out, `"`+key+`": "([0-9a-f-]{36})"`) }

	planID := idOf(gad("plans", "create", `{"title": "CLI only", "objective": "Built from commands."}`), "id")
	slug := field(gad("plans", "get", "--json", planID), `"slug": "([^"]+)"`)
	phase := idOf(gad("phases", "create", `{"plan_id": "`+planID+`", "title": "Build"}`), "id")
	t11 := idOf(gad("tasks", "create", `{"phase_id": "`+phase+`", "title": "Write the schema", "priority": "high",
		"design": "One table.", "verification": "The migration applies."}`), "id")
	t12 := idOf(gad("tasks", "create", `{"phase_id": "`+phase+`", "title": "Build on it"}`), "id")
	gad("notes", "create", `{"plan_id": "`+planID+`", "kind": "background", "body": "Context known up front."}`)
	gad("notes", "create", `{"plan_id": "`+planID+`", "kind": "log", "task_id": "`+t11+`", "body": "- started"}`)
	gad("tasks", "create", `{"kind": "todo", "plan_id": "`+planID+`", "title": "Later, maybe"}`)
	gad("blockers", "create", `{"task_id": "`+t12+`", "kind": "task", "blocking_task_id": "`+t11+`"}`)
	gad("links", "create", `{"plan_id": "`+planID+`", "kind": "related", "to_ref": "PR #4"}`)

	gad("sync", "pull", planID, "--dir", dir)
	path := filepath.Join(dir, slug+".md")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	md := regexp.MustCompile(` ?<!-- gad:[a-z0-9:-]+( [0-9TZ:.-]+)? -->`).ReplaceAllString(string(src), "")

	// Every H2 of the template, in its order, and nothing else.
	tmpl, err := os.ReadFile("internal/mdplan/template.md")
	if err != nil {
		t.Fatal(err)
	}
	h2 := regexp.MustCompile(`(?m)^## .*$`)
	if got, want := h2.FindAllString(md, -1), h2.FindAllString(string(tmpl), -1); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("sections:\n got %q\nwant %q", got, want)
	}
	for _, want := range []string{
		"# CLI only\n\nBuilt from commands.\n",
		"\n- **Origin**: (none)\n- **Related Plans**: PR #4\n",
		"`gad tasks next <plan>` says what to work on", // the Task Update Workflow's text
		"|| **Phase 1: Build** ||||",
		"| 1.1 | Write the schema | ⬜ TODO | High |",
		"| 1.2 | Build on it | 🚫 Blocked | Medium | Waits on 1.1 |",
		"Context known up front.",
		"### Task 1.1 — Write the schema\n\n**Design**: One table.\n",
		"**Verification**: The migration applies.",
		"### Task 1.1\n\n- started\n",
		"- [ ] Later, maybe",
		"| 1.2 | 1.1 | task | | open |",
		"| plan | related | PR #4 | |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("pulled file has no %q", want)
		}
	}
	if t.Failed() {
		t.Logf("pulled file:\n%s", src)
	}

	pushed := gad("sync", "push", path)
	for _, want := range []string{`"created": 0`, `"updated": 0`, `"deleted": 0`} {
		if !strings.Contains(pushed, want) {
			t.Errorf("push of the pulled file changed the plan: %s", pushed)
			break
		}
	}
	if again, _ := os.ReadFile(path); !bytes.Equal(again, src) {
		t.Errorf("push rewrote the file:\n%s", again)
	}
}

// asStored is a plan document as gad prints a stored plan: with the plan's status and the priority of it and its blockers,
// which a document from markdown or a fixture leaves out.
func asStored(doc string) string {
	if d, err := plan.Decode(strings.NewReader(doc)); err == nil { // its notes as the store keeps them
		var b strings.Builder
		if err := plan.Encode(&b, mdplan.AsKept(d)); err == nil {
			doc = b.String()
		}
	}
	doc = blockerRe.ReplaceAllString(doc, "$1,\n      \"priority\": \"medium\"$2")
	return statusRe.ReplaceAllString(doc, "$1,\n    \"status\": \"active\",\n    \"priority\": \"medium\"\n  },")
}

var statusRe = regexp.MustCompile(`(?m)^(    "created_at": (?:"[0-9-]+"|null))\n  },`)

// blockerRe is the last field that every blocker in a document has; its priority comes after it, unless it's there already.
var blockerRe = regexp.MustCompile(`(?m)^(      "resolved_at": (?:"[^"]+"|null))(,\n      "blocking_|\n    })`)

// TestHandover runs the built gad as if installed, in a repo whose .config/gad/config.toml names its own
// binary (a script) and also has a key this gad doesn't know.
// Trusted, gad hands over to the script anyway, passing args, exit code and GAD_DELEGATED_FROM.
// Untrusted, it runs itself, warns, and ignores everything but an in-repo db.path.
func TestHandover(t *testing.T) {
	t.Parallel()
	bin := buildGad(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil { //nolint:gosec // test fixtures
			t.Fatal(err)
		}
	}
	write(filepath.Join(repo, "fake"), "#!/bin/sh\necho \"fake: $* from=$GAD_DELEGATED_FROM\"\nexit 7\n", 0o755)
	write(filepath.Join(repo, ".config", "gad", "config.toml"),
		"[binary]\npath = \"fake\"\n[db]\npath = \".config/gad/gad.db\"\n[log]\nlevel = \"debug\"\n[future]\nkey = 1\n", 0o644)
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(globalConfig string) (string, string, int) {
		t.Helper()
		home := filepath.Join(t.TempDir(), "gadhome")
		write(filepath.Join(home, "config.toml"), globalConfig, 0o644)
		cmd := exec.Command(bin, "plans", "list", "--status", "active")
		cmd.Dir = filepath.Join(repo, "sub")
		cmd.Env = append(noAgentEnv(), "HOME="+base, "GAD_HOME="+home, "GAD_DB=", "GAD_DELEGATED=", "XDG_CONFIG_HOME=", "GAD_SESSION=human")
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return out.String(), errb.String(), code
	}

	// Trusted: handed over before the strict load, so the unknown [future] table doesn't matter.
	out, stderr, code := run(fmt.Sprintf("[delegation]\ntrusted_dirs = [%q]\n", base))
	if code != 7 || out != "fake: plans list --status active from="+bin+"\n" {
		t.Fatalf("trusted: exit %d, stdout %q, stderr %q", code, out, stderr)
	}

	// Untrusted: gad runs itself. The repo's unknown key still fails the strict load, as it should.
	_, stderr, code = run("")
	if code != 1 || !strings.Contains(stderr, "unknown key future") {
		t.Fatalf("untrusted with an unknown key: exit %d, stderr %q", code, stderr)
	}
	write(filepath.Join(repo, ".config", "gad", "config.toml"), "[binary]\npath = \"fake\"\n[db]\npath = \".config/gad/gad.db\"\n[log]\nlevel = \"debug\"\n", 0o644)
	out, stderr, code = run("")
	if code != 0 || !strings.Contains(out, `"plans": []`) || !strings.Contains(stderr, "is untrusted") ||
		!strings.Contains(stderr, "ignores log.level, binary.path") {
		t.Fatalf("untrusted: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
}

// TestMoveTasksRoundTrip moves two tasks, one waiting on the other, from plan a to plan b in one
// `gad tasks move` body, then pulls both plans and validates both files. It then asks the questions across plans (counts, staleness, list, next, supporting files)
// about the result, and pushes both files back.
func TestMoveTasksRoundTrip(t *testing.T) {
	t.Parallel()
	bin := buildGad(t)
	dir := filepath.Join(t.TempDir(), "plans")
	db := filepath.Join(filepath.Dir(dir), "gad.db")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	planMD := func(name, rows, blockers string) string {
		return `# Plan ` + name + `

Moving tasks.

- **Created**: 2026-12-02
- **Origin**: (none)
- **Related Plans**: (none)

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: Build** ||||
` + rows + `
## Task Breakdown

## Work Log

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|
` + blockers + `
## Links

| From | Kind | To | Note |
|------|------|----|------|
`
	}
	files := map[string]string{
		"a": planMD("a", "| 1.1 | Base | ⬜ TODO | High | |\n| 1.2 | On top | 🚫 Blocked | Medium | Waits on 1.1 |\n| 1.3 | Stays | ⬜ TODO | Low | |\n",
			"| 1.2 | 1.1 | task | | open |\n"),
		"b": planMD("b", "| 1.1 | Existing | ⬜ TODO | Medium | |\n", ""),
	}
	for name, s := range files {
		if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		runGad(t, bin, nil, "sync", "push", filepath.Join(dir, name+".md"), "--db", db)
	}

	// The dependent task first: its blocker comes along, then is repointed when 1.1 moves.
	runGad(t, bin, []byte(`{"tasks": [{"id": "a:1.2", "phase_id": "b:1"}, {"id": "a:1.1", "phase_id": "b:1"}]}`),
		"tasks", "move", "--db", db)

	for _, name := range []string{"a", "b"} {
		runGad(t, bin, nil, "sync", "pull", name, "--dir", dir, "--db", db)
	}
	out := runGad(t, bin, nil, "plans", "validate", filepath.Join(dir, "a.md"), filepath.Join(dir, "b.md"), "--db", db)
	var v struct {
		Plans []struct {
			OK       bool     `json:"ok"`
			Errors   []string `json:"errors"`
			Warnings []string `json:"warnings"`
		} `json:"plans"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	for _, p := range v.Plans {
		if !p.OK || len(p.Errors)+len(p.Warnings) > 0 {
			t.Errorf("validate: %s", out)
		}
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name+".md"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	a, b := read("a"), read("b")
	for _, want := range []string{
		"| 1.1 | Base | ⏩ Skipped | High | Moved to b:1.3",
		"| 1.2 | On top | ⏩ Skipped | Medium | Moved to b:1.2",
		"| 1.3 | Stays | ⬜ TODO | Low |",
	} {
		if !strings.Contains(a, want) {
			t.Errorf("a.md lacks %q:\n%s", want, a)
		}
	}
	// The moved task's wait on 1.1 went with it: resolving a wait on a task ends it.
	if strings.Contains(a, "| 1.2 | 1.1 | task |") {
		t.Errorf("a.md still has 1.2's wait on 1.1:\n%s", a)
	}
	for _, want := range []string{
		"| 1.2 | On top | 🚫 Blocked | Medium | Waits on 1.3; Moved from a:1.2",
		"| 1.3 | Base | ⬜ TODO | High | Moved from a:1.1",
		"| 1.2 | 1.3 | task | | open",
		"- **Moved in (",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("b.md lacks %q:\n%s", want, b)
		}
	}

	get := func(v any, args ...string) {
		t.Helper()
		out := runGad(t, bin, nil, append(args, "--db", db)...)
		if err := json.Unmarshal(out, v); err != nil {
			t.Fatalf("gad %v: %v\n%s", args, err, out)
		}
	}
	type counts struct{ Todo, Blocked, Skipped, Done, Total int }
	for _, tc := range []struct {
		args  []string
		stale bool
	}{{[]string{"plans", "list"}, false}, {[]string{"plans", "list", "--stale", "--stale-days", "0"}, true}} {
		var l struct {
			Plans []struct {
				Slug   string
				Counts counts
				Stale  bool
			}
		}
		get(&l, tc.args...)
		got := map[string]counts{}
		for _, p := range l.Plans {
			got[p.Slug] = p.Counts
			if p.Stale != tc.stale {
				t.Errorf("%v: %s stale = %v", tc.args, p.Slug, p.Stale)
			}
		}
		if len(got) != 2 || got["a"] != (counts{Todo: 1, Skipped: 2, Done: 2, Total: 3}) || got["b"] != (counts{Todo: 2, Blocked: 1, Total: 3}) {
			t.Errorf("%v: counts %+v", tc.args, got)
		}
	}
	var ready struct{ Tasks []struct{ Title string } }
	get(&ready, "tasks", "list", "--ready")
	var titles []string
	for _, x := range ready.Tasks {
		titles = append(titles, x.Title)
	}
	slices.Sort(titles)
	if !slices.Equal(titles, []string{"Base", "Existing", "Stays"}) {
		t.Errorf("tasks list --ready: %v, want Base, Existing and Stays", titles)
	}
	var next struct {
		Plans []struct {
			Slug string
			Task struct{ Title string }
		}
	}
	get(&next, "tasks", "next")
	picks := map[string]string{}
	for _, p := range next.Plans {
		picks[p.Slug] = p.Task.Title
	}
	if len(picks) != 2 || picks["a"] != "Stays" || picks["b"] != "Base" {
		t.Errorf("tasks next: %v", picks)
	}

	if err := os.MkdirAll(filepath.Join(dir, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a-notes-x.md", "stray.md"} {
		if err := os.WriteFile(filepath.Join(dir, "notes", name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var one struct{ Files []struct{ Folder string } }
	get(&one, "plans", "files", "a", "--dir", dir)
	var all struct{ Orphans []struct{ Reason string } }
	get(&all, "plans", "files", "--dir", dir)
	if len(one.Files) != 1 || len(all.Orphans) != 2 || all.Orphans[0].Reason != "unlinked" || all.Orphans[1].Reason != "no_plan" {
		t.Errorf("plans files: %+v, %+v", one, all)
	}
	for _, name := range []string{"a", "b"} {
		runGad(t, bin, nil, "sync", "push", filepath.Join(dir, name+".md"), "--db", db)
	}
}

// noAgentEnv is this process's environment without the variables that show an agent is running
// (CLAUDE_CODE_SESSION_ID, CLAUDECODE, AI_AGENT): a command run as GAD_SESSION=human is refused while
// one is set, as it is when the tests run inside an agent's terminal.
func noAgentEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CLAUDE_CODE_SESSION_ID=") && !strings.HasPrefix(kv, "CLAUDECODE=") && !strings.HasPrefix(kv, "AI_AGENT=") {
			env = append(env, kv)
		}
	}
	return env
}
