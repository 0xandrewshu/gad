package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/config"
	"gad/internal/ops"
	"gad/internal/plan"
	"gad/schema"
)

// started and finished run the commands, and check what they print against their schemas.
func (u undoDB) started(session, ref string, flags ...string) ops.StartedTask {
	return outputOf[ops.StartedTask](u.t, "tasks-start.v1.json", u.run(session, append([]string{"tasks", "start", ref}, flags...)...))
}

func (u undoDB) finished(session, ref string, flags ...string) ops.FinishedTask {
	return outputOf[ops.FinishedTask](u.t, "tasks-finish.v1.json", u.run(session, append([]string{"tasks", "finish", ref}, flags...)...))
}

func outputOf[T any](t *testing.T, file, out string) T {
	t.Helper()
	sch, err := schema.Compile(file)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(v); err != nil {
		t.Errorf("output: %v\n%s", err, out)
	}
	return decode[T](t, out)
}

func TestStartAndFinish(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.started("a", "p:1.1", "--dry-run")
	if got := u.runs(); len(got) != 0 {
		t.Fatalf("a dry run logged %v", got)
	}
	s := u.started("a", "p:1.1")
	if s.Task.Status != plan.StatusInProgress || s.Task.Design == nil || *s.Task.Design != "design A" || len(s.Notes) != 0 ||
		!strings.HasPrefix(s.Steps[len(s.Steps)-1], "gad tasks finish p:1.1 --log ") {
		t.Errorf("started: %+v", s)
	}
	if again := u.started("a", "p:1.1"); again.Task.UpdatedAt != s.Task.UpdatedAt {
		t.Error("starting one's own task again changed it")
	}

	// Refused, saving nothing: another session has it, it's blocked, it's a question, or there's no log.
	u.refuses("b", "another agent started on this", "tasks", "start", "p:1.1")
	u.refuses("b", "another agent started on this", "tasks", "finish", "p:1.1", "--log", "done")
	u.refuses("a", "p:1.2 can't start yet", "tasks", "start", "p:1.2")
	u.refuses("a", "p:1.2 is blocked", "tasks", "finish", "p:1.2", "--log", "done")
	u.refuses("a", "gad runs start p:B1", "tasks", "start", "p:B1")
	u.refuses("a", "headings", "tasks", "finish", "p:1.1", "--log", "- done\n\n### Task 1.3\n\n- and this")
	for _, args := range [][]string{{"p:1.1"}, {"p:1.1", "--log", " "}, {"p:1.1", "--log", "x", "--commit", "HEAD", "--no-code"}} {
		if code, _, errOut := u.try("a", append([]string{"tasks", "finish"}, args...)...); code != ExitUsage || !strings.Contains(errOut, "tasks finish: ") {
			t.Errorf("finish %v: exit %d: %s", args, code, errOut)
		}
	}
	if got := u.started("a", "p:1.1"); got.Task.UpdatedAt != s.Task.UpdatedAt || len(got.Notes) != 0 {
		t.Errorf("a refused command changed the task: %+v", got)
	}

	f := u.finished("a", "p:1.1", "--log", "It works.\n\nTested.")
	if f.Task.Status != plan.StatusCompleted || f.Log.Slug != "log_task_1.1" || !strings.HasSuffix(f.Log.Body, ": It works.\n\n  Tested.") {
		t.Errorf("finished: %+v", f)
	}
	if f.Next.Task == nil || f.Next.Task.Slug != "1.2" || f.Next.Task.Design != nil { // it waited on 1.1
		t.Errorf("next: %+v", f.Next.Task)
	}
	u.refuses("a", "completed already", "tasks", "finish", "p:1.1", "--log", "again")

	// One that was never started, with bullets as they are. The log says who did it.
	f = u.finished("b", "p:1.3", "--log", "- one\n- two")
	if f.Log.Body != "- one\n- two" || f.Task.Status != plan.StatusCompleted {
		t.Errorf("finished without a start: %+v", f)
	}
	if got := u.runs(); got[0] != "b started p:1.3" {
		t.Errorf("runs: %v", got)
	}

	// Put back, it has its entry. A second one is added to the log.
	u.run("b", "tasks", "update", "p:1.3", `{"status":"todo"}`)
	if s := u.started("b", "p:1.3"); len(s.Notes) != 1 || s.Notes[0].Body != "- one\n- two" {
		t.Errorf("notes of 1.3: %+v", s.Notes)
	}
	if f := u.finished("b", "p:1.3", "--log", "more"); f.Log.Slug != "log_task_1.3_2" {
		t.Errorf("second entry: %+v", f.Log)
	}

	u.finished("a", "p:1.2", "--log", "x")
	code, out, errOut := u.try("a", "tasks", "finish", "p:1.4", "--log", "last")
	if code != ExitOK || !strings.Contains(errOut, "no tasks left") || !strings.Contains(out, `"task": null`) {
		t.Errorf("the last task: exit %d: %s%s", code, out, errOut)
	}
}

// TestFinishCommit: the change that finishes a task has the commit with its work.
func TestFinishCommit(t *testing.T) {
	w := newWSWorld(t)
	w.run(w.main, "plans", "create", `{"title":"P","slug":"p"}`)
	w.run(w.main, "phases", "create", `{"plan_id":"p","title":"One","slug":"1"}`)
	for _, s := range []string{"A", "B", "C", "D"} {
		w.run(w.main, "tasks", "create", `{"phase_id":"p:1","title":"`+s+`"}`)
	}
	recorded := func() string {
		t.Helper()
		l := decode[ChangeList](t, w.run(w.main, "changes", "list", "p"))
		if c := l.Changes[len(l.Changes)-1]; c.CommitHash != nil {
			return *c.CommitHash
		}
		return ""
	}
	refuses := func(want string, args ...string) {
		t.Helper()
		env, _, errb := w.env(w.tree, "mac")
		if code := Run(env, append(append([]string{"tasks", "finish"}, args...), "--log", "x", "--db", w.db)); code != ExitError || !strings.Contains(errb.String(), want) {
			t.Errorf("finish %v: exit %d: %s, want %q", args, code, errb, want)
		}
	}
	one := w.git(w.tree, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(w.tree, "új fix.go"), []byte("package x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refuses("uncommitted changes (új fix.go)", "p:1.1")
	refuses(`no commit "nope"`, "p:1.1", "--commit", "nope")
	refuses(`no commit "--all"`, "p:1.1", "--commit=--all")
	w.run(w.tree, "tasks", "finish", "p:1.1", "--log", "x", "--commit", one[:8])
	if got := recorded(); got != one {
		t.Errorf("--commit recorded %q, want %s", got, one)
	}
	w.run(w.tree, "tasks", "finish", "p:1.2", "--log", "x", "--no-code")
	if got := recorded(); got != "" {
		t.Errorf("--no-code recorded %q", got)
	}
	w.git(w.tree, "add", ".")
	refuses("uncommitted", "p:1.3") // staged isn't committed
	w.git(w.tree, "commit", "-q", "-m", "fix")
	w.run(w.tree, "tasks", "finish", "p:1.3", "--log", "x")
	if got, want := recorded(), w.git(w.tree, "rev-parse", "HEAD"); got != want || got == one {
		t.Errorf("recorded %q, want %s", got, want)
	}
	// Outside a repo there's nothing to look at.
	w.run(w.home, "tasks", "finish", "p:1.4", "--log", "x")
	if got := recorded(); got != "" {
		t.Errorf("outside a repo: recorded %q", got)
	}
}

// TestAgentLines: this repo's AGENTS.md tells agents to use the commands that the lines for other repos name.
func TestAgentLines(t *testing.T) {
	t.Parallel()
	own, err := os.ReadFile("../../AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"`gad plans list`", "`gad tasks next <plan>`", "`gad tasks start <plan>:<number>`", "`gad tasks finish <plan>:<number> --log \"…\"`"} {
		if !strings.Contains(string(own), cmd) || !strings.Contains(config.AgentLines, cmd) {
			t.Errorf("%s isn't in both AGENTS.md and go/internal/config/agents.md", cmd)
		}
	}
}

// TestStartShowsAgentInstructions: tasks start prints the plan's Agent Instructions, and makes following them the
// first step; a plan without them prints "" and no such step.
func TestStartShowsAgentInstructions(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	if s := u.started("a", "p:1.1"); s.PlanInstructions != "" || strings.Contains(strings.Join(s.Steps, "\n"), "Agent Instructions") {
		t.Errorf("no instructions: %q, steps %q", s.PlanInstructions, s.Steps)
	}
	u.run("setup", "notes", "create", `{"plan_id": "p", "kind": "instructions", "body": "Run make check before each commit."}`, "--user-asked", "run make check first")
	s := u.started("a", "p:1.1")
	if s.PlanInstructions != "Run make check before each commit." || !strings.HasPrefix(s.Steps[0], "Follow this plan's Agent Instructions") {
		t.Errorf("with instructions: %q, steps %q", s.PlanInstructions, s.Steps)
	}
	if md := u.run("a", "plans", "render", "p"); !strings.Contains(md, "## Agent Instructions") || strings.Index(md, "## Agent Instructions") > strings.Index(md, "## Task List") {
		t.Errorf("render: want the section before the Task List:\n%s", md)
	}
}

// TestAgentInstructionsNeedUserWords: an agent's change to a plan's Agent Instructions (adding, changing or deleting
// one) is refused unless --user-asked gives the user's words, at least two of them. The user's own session needs none,
// and an agent's change to the rest of the plan leaves them alone.
func TestAgentInstructionsNeedUserWords(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	create := `{"plan_id": "p", "kind": "instructions", "body": "Never push."}`
	refused := func(what string, args ...string) {
		t.Helper()
		code, _, errOut := u.try("a", args...)
		if code == ExitOK || !strings.Contains(errOut, "Agent Instructions are the user's") || !strings.Contains(errOut, "--user-asked") {
			t.Errorf("%s: want refused, naming --user-asked; exit %d: %s", what, code, errOut)
		}
	}
	refused("create without words", "notes", "create", create)
	refused("create with one word", "notes", "create", create, "--user-asked", "yes")
	var n struct{ Note struct{ ID string } }
	if err := json.Unmarshal([]byte(u.run("a", "notes", "create", create, "--user-asked", "add a rule: never push")), &n); err != nil || n.Note.ID == "" {
		t.Fatalf("create with words: %v", err)
	}
	u.run("a", "notes", "create", `{"plan_id": "p", "kind": "background", "body": "Some context."}`)
	refused("update without words", "notes", "update", n.Note.ID, `{"body": "Push when you like."}`)
	refused("delete without words", "notes", "delete", n.Note.ID)
	u.run("human", "notes", "update", n.Note.ID, `{"body": "Never push to main."}`)
	if md := u.run("a", "plans", "render", "p"); !strings.Contains(md, "Never push to main.") || !strings.Contains(md, "Some context.") {
		t.Errorf("render: want both notes:\n%s", md)
	}
	u.run("a", "notes", "delete", n.Note.ID, "--user-asked", "drop that rule")

	// Text right under the heading renders as the instructions, so it's held alike, and tasks start shows it.
	var sections struct{ Notes []struct{ ID, Title string } }
	if err := json.Unmarshal([]byte(u.run("a", "notes", "list", "p", "--kind", "section")), &sections); err != nil {
		t.Fatal(err)
	}
	head := ""
	for _, n := range sections.Notes {
		if n.Title == "Agent Instructions" {
			head = n.ID
		}
	}
	if head == "" {
		t.Fatalf("no Agent Instructions heading: %+v", sections.Notes)
	}
	refused("text under the heading", "notes", "update", head, `{"body": "Ask before deleting."}`)
	refused("another heading with text", "notes", "create", `{"plan_id": "p", "kind": "section", "title": "Agent Instructions", "body": "Push."}`)
	u.run("a", "notes", "update", head, `{"body": "Ask before deleting."}`, "--user-asked", "ask before deleting anything")
	if s := u.started("a", "p:1.3"); s.PlanInstructions != "Ask before deleting." {
		t.Errorf("tasks start: %q; want the text under the heading", s.PlanInstructions)
	}

	// An undo writes rows itself: undoing a change to the instructions needs the words too.
	c := u.do("a", "notes", "create", create, "--user-asked", "add it back please")
	refused("undo without words", "changes", "undo", c)
	u.run("a", "changes", "undo", c, "--user-asked", "undo that rule")
}
