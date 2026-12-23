package cli

import (
	"regexp"
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestLogCreate: gad log create adds a Work Log entry about a task named by its number, or about none, and refuses a
// body without text or with fields it doesn't take.
func TestLogCreate(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	out := mustRun(t, "log", "create", "basic", `{"task": "1.2", "body": "- Tried it"}`, "--db", db)
	checkSchema(t, "note.v1.json", out)
	if n := noteOf(t, out); n.Kind != plan.NoteLog || string(n.TaskID) != task12ID || n.Slug != "log_task_1.2" || n.Title != "Task 1.2" || n.Body != "- Tried it" {
		t.Errorf("entry about 1.2: %+v", n)
	}
	if n := noteOf(t, mustRunIn(t, `{"title": "Meeting", "body": "Agreed on the schema."}`, "log", "create", basicID, "--db", db)); n.TaskID != "" || n.Slug != "log_1" || n.Title != "Meeting" {
		t.Errorf("entry about no task, from stdin: %+v", n)
	}
	if _, stderr := runOK(t, "", "log", "create", "basic", `{"body": "- not saved"}`, "--dry-run", "--db", db); !strings.Contains(stderr, "dry run") {
		t.Errorf("dry run: %s", stderr)
	}
	if got := notesOf(t, mustRun(t, "notes", "list", "basic", "--kind", "log", "--db", db)); len(got) != 2 {
		t.Errorf("Work Log after two entries and a dry run: %+v", got)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"log", "create", "basic", `{"task": "1.2"}`}, "body is required"},
		{[]string{"log", "create", "basic", `{"body": "x", "kind": "background"}`}, `unknown field "kind"`},
		{[]string{"log", "create", "basic", `{"task": "9.9", "body": "x"}`}, "no task 9.9"},
		{[]string{"log", "create", "nowhere", `{"body": "x"}`}, "nowhere"},
	} {
		code, _, stderr := runWith("", append(tc.args, "--db", db)...)
		if code == ExitOK || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: exit %d, %q; want %q", tc.args, code, stderr, tc.want)
		}
	}
	if code, _, stderr := runWith("", "log", "create", "--db", db); code != ExitUsage || !strings.Contains(stderr, "want <plan>") {
		t.Errorf("no plan: exit %d, %s", code, stderr)
	}
}

// TestPlansUpdateSections: plans update sets and clears Project Background and Agent Instructions by name, holds an
// agent's change to the instructions to the user's words, and refuses another section, naming the two.
func TestPlansUpdateSections(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	section := func(kind plan.NoteKind) string {
		t.Helper()
		var out []string
		for _, n := range notesOf(t, mustRun(t, "notes", "list", "basic", "--kind", string(kind), "--db", db)) {
			out = append(out, n.Body)
		}
		return strings.Join(out, "|")
	}
	mustRun(t, "plans", "update", "basic", `{"background": "New context.\n\n- one\n- two\n", "instructions": "Ask first."}`, "--db", db)
	if got := section(plan.NoteBackground); got != "New context.\n\n- one\n- two" {
		t.Errorf("background %q", got)
	}
	if got := section(plan.NoteInstructions); got != "Ask first." {
		t.Errorf("instructions %q", got)
	}
	if md := idComments.ReplaceAllString(mustRun(t, "plans", "render", "basic", "--db", db), ""); !strings.Contains(md, "## Project Background\n\nNew context.") {
		t.Errorf("render:\n%s", md)
	}
	mustRun(t, "plans", "update", "basic", `{"background": null, "title": "Basic"}`, "--db", db)
	if got := section(plan.NoteBackground); got != "" {
		t.Errorf("background after null: %q", got)
	}

	for _, tc := range []struct{ in, want string }{
		{`{"Work Log": "- did it"}`, "gad log create"},
		{`{"## Risks": "Few."}`, "background (Project Background) and instructions (Agent Instructions)"},
		{`{"log": "x"}`, "isn't a section a plan keeps by name"},
		{`{"risks": "x"}`, `unknown field "risks"`},
		{`{"background": 3}`, "background"},
	} {
		code, _, stderr := runWith("", "plans", "update", "basic", tc.in, "--db", db)
		if code == ExitOK || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, %q; want %q", tc.in, code, stderr, tc.want)
		}
	}

	// An agent changes the instructions only with the user's words.
	u := newUndoDB(t)
	if code, _, stderr := u.try("a", "plans", "update", "p", `{"instructions": "Push when you like."}`); code == ExitOK || !strings.Contains(stderr, "--user-asked") {
		t.Errorf("an agent's instructions: exit %d, %s", code, stderr)
	}
	u.run("a", "plans", "update", "p", `{"instructions": "Never push."}`, "--user-asked", "add a rule: never push")
	if md := u.run("a", "plans", "render", "p"); !strings.Contains(md, "Never push.") {
		t.Errorf("render after the user's words:\n%s", md)
	}
}

// TestNotesWarns: every gad notes command still runs, and says it's the old name.
func TestNotesWarns(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	if _, stderr := runOK(t, "", "notes", "list", "basic", "--db", db); !strings.Contains(stderr, "gad notes is the old name") || !strings.Contains(stderr, "gad log create") {
		t.Errorf("stderr %q", stderr)
	}
}

// idComments are the ID comments of a render, with the line they're alone on.
var idComments = regexp.MustCompile(`(?m)^<!-- gad:[^>]*-->\n| <!-- gad:[^>]*-->`)
