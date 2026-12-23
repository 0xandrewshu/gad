package cli

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

// backgroundID is the note that holds the Project Background of testdata/plans/basic.json, as stored.
var backgroundID = plan.SectionNoteID(basicID, plan.NoteBackground)

func storedDB(t *testing.T) string {
	t.Helper()
	db := filepath.Join(t.TempDir(), "gad.db")
	mustRunIn(t, basicJSON, "plans", "create", "--db", db)
	return db
}

func noteOf(t *testing.T, out string) plan.StoredNote {
	t.Helper()
	var d plan.NoteDocument
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return d.Note
}

func notesOf(t *testing.T, out string) []plan.StoredNote {
	t.Helper()
	var l plan.NoteList
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return l.Notes
}

func TestNotesSingle(t *testing.T) {
	t.Parallel()
	db := storedDB(t)

	// list, with filters.
	out := mustRun(t, "notes", "list", basicID, "--db", db)
	checkSchema(t, "notes.v1.json", out)
	if got := notesOf(t, out); len(got) != 1 || got[0].ID != backgroundID || got[0].Slug != "background" { // Project Background, as one text
		t.Fatalf("notes: %+v", got)
	}
	if n := noteOf(t, mustRun(t, "notes", "get", "basic:background", "--db", db)); n.ID != backgroundID { // named by its section
		t.Errorf("basic:background: %+v", n)
	}
	if got := notesOf(t, mustRun(t, "notes", "list", basicID, "--kind", "log", "--db", db)); len(got) != 0 {
		t.Errorf("--kind log: %+v", got)
	}
	if code, _, stderr := runWith("", "notes", "list", basicID, "--kind", "breakdown", "--db", db); code != ExitUsage || !strings.Contains(stderr, "isn't kept") {
		t.Errorf("--kind breakdown: exit %d, %s", code, stderr)
	}

	// create: a log note about a task, log_task_1.2, last in its section.
	out = mustRun(t, "notes", "create", `{"plan_id": "`+basicID+`", "kind": "log", "task_id": "`+task12ID+`", "body": "- **1.2**: reviewed"}`, "--db", db)
	checkSchema(t, "note.v1.json", out)
	n := noteOf(t, out)
	if n.Slug != "log_task_1.2" || n.Kind != plan.NoteLog || string(n.TaskID) != task12ID || n.CreatedAt == "" {
		t.Fatalf("created: %+v", n)
	}
	mustRun(t, "notes", "create", `{"plan_id": "`+basicID+`", "kind": "log", "body": "- second"}`, "--db", db)
	logs := notesOf(t, mustRun(t, "notes", "list", basicID, "--kind", "log", "--db", db))
	if len(logs) != 2 || logs[0].ID != n.ID || logs[1].Slug != "log_1" {
		t.Fatalf("log order: %+v", logs)
	}
	if got := notesOf(t, mustRun(t, "notes", "list", basicID, "--task", task12ID, "--db", db)); len(got) != 1 || got[0].ID != n.ID {
		t.Errorf("--task: %+v", got)
	}

	// The note shows up in the rendered markdown, under Work Log.
	if md := mustRun(t, "plans", "render", basicID, "--db", db); !strings.Contains(md, "## Work Log\n\n<!-- gad:log:"+n.ID+" -->\n- **1.2**: reviewed") &&
		!strings.Contains(md, "- **1.2**: reviewed <!-- gad:log:"+n.ID+" -->") {
		t.Errorf("render:\n%s", md)
	}

	// get output goes back into update; unlink the task; move it to Project Background, whose text it joins. Additional
	// Notes are gone: a note is an artifact.
	got := mustRun(t, "notes", "get", n.ID, "--db", db)
	mustRunIn(t, got, "notes", "update", n.ID, "--db", db)
	if code, _, stderr := runWith("", "notes", "update", n.ID, `{"kind": "additional"}`, "--db", db); code != ExitError || !strings.Contains(stderr, "gad artifacts create") {
		t.Errorf("update to kind additional: exit %d, %s", code, stderr)
	}
	n = noteOf(t, mustRun(t, "notes", "update", n.ID, `{"task_id": null, "kind": "background"}`, "--db", db))
	if n.ID != backgroundID || n.TaskID != "" || n.Kind != plan.NoteBackground || !strings.HasSuffix(n.Body, "- **1.2**: reviewed") {
		t.Errorf("updated: %+v", n)
	}

	// Errors.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"notes", "update", n.ID, `{"slug": "log-9"}`}, "slug can't be updated"},
		{[]string{"notes", "update", n.ID, `{"updated_at": "2000-01-01T00:00:00Z"}`}, "changed since you read it"},
		{[]string{"notes", "update", n.ID, `{"task_id": "` + plan.NewID() + `"}`}, "is not a task of plan"},
		{[]string{"notes", "update", n.ID, `{"title": "", "body": " "}`}, "title and body are both empty"},
		{[]string{"notes", "update", n.ID, `{"kind": "section"}`}, `kind "section" isn't kept`},
		{[]string{"notes", "update", n.ID, `{"kind": "misc"}`}, `unknown kind "misc"`},
		{[]string{"notes", "create", `{"kind": "log", "body": "x"}`}, "plan_id is required"},
		{[]string{"notes", "create", `{"plan_id": "` + basicID + `", "kind": "log", "title": "a\nb"}`}, "title has a line break"},
		{[]string{"notes", "create", `{"plan_id": "` + basicID + `", "kind": "log", "body": "x", "status": "todo"}`}, "status"},
		{[]string{"notes", "get", plan.NewID()}, "note not found"},
		{[]string{"notes", "delete", n.ID, n.ID}, "given twice"},
	} {
		code, _, stderr := runWith("", append(tc.args, "--db", db)...)
		if code != ExitError || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: exit %d, %q; want %q", tc.args, code, stderr, tc.want)
		}
	}

	// delete prints the note; create restores it, ID and all.
	del := mustRun(t, "notes", "delete", n.ID, "--db", db)
	if code, _, _ := runWith("", "notes", "get", n.ID, "--db", db); code != ExitError {
		t.Fatal("deleted note still there")
	}
	back := noteOf(t, mustRunIn(t, del, "notes", "create", "--db", db))
	if back.ID != n.ID || back.Slug != n.Slug || back.Body != n.Body {
		t.Errorf("restored %+v, want %+v", back, n)
	}
}

func TestNotesBulk(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	body := `{"notes": [
		{"plan_id": "` + basicID + `", "kind": "background", "body": "Why we do this."},
		{"plan_id": "` + basicID + `", "kind": "background", "body": "And more.", "slug": "background-7"}
	]}`
	out := mustRunIn(t, body, "notes", "create", "--db", db)
	checkSchema(t, "notes.v1.json", out)
	// Both join Project Background, which is one text.
	made := notesOf(t, out)
	if len(made) != 2 || made[0].ID != backgroundID || made[1].ID != backgroundID || !strings.HasSuffix(made[1].Body, "Why we do this.\n\nAnd more.") {
		t.Fatalf("created %+v", made)
	}

	// An error names the item, and nothing is saved.
	log := noteOf(t, mustRun(t, "notes", "create", `{"plan_id": "`+basicID+`", "kind": "log", "body": "- did it"}`, "--db", db))
	code, _, stderr := runWith(`{"notes": [{"id": "`+backgroundID+`", "body": "ok"}, {"id": "`+log.ID+`", "body": ""}]}`, "notes", "update", "--db", db)
	if code != ExitError || !strings.Contains(stderr, "notes[1] ("+log.ID+"): title and body are both empty") {
		t.Fatalf("exit %d %q", code, stderr)
	}
	if n := noteOf(t, mustRun(t, "notes", "get", backgroundID, "--db", db)); n.Body != made[1].Body {
		t.Errorf("a failed batch saved item 0: %q", n.Body)
	}

	// --dry-run prints the result and saves nothing.
	code, out, stderr = runWith(`{"notes": [{"id": "`+backgroundID+`", "body": "dry"}]}`, "notes", "update", "--db", db, "--dry-run")
	if code != ExitOK || !strings.Contains(out, `"body": "dry"`) || !strings.Contains(stderr, "dry run") {
		t.Fatalf("dry run: exit %d %s %s", code, out, stderr)
	}

	// list output, piped into delete, deletes them all; their history is recorded.
	list := mustRun(t, "notes", "list", basicID, "--db", db)
	if n := len(notesOf(t, mustRunIn(t, list, "notes", "delete", "--db", db))); n != 2 {
		t.Fatalf("deleted %d", n)
	}
	if got := notesOf(t, mustRun(t, "notes", "list", basicID, "--db", db)); len(got) != 0 {
		t.Fatalf("left %+v", got)
	}
	var h ChangeList
	if err := json.Unmarshal([]byte(mustRun(t, "changes", "list", basicID, "--db", db)), &h); err != nil {
		t.Fatal(err)
	}
	last := h.Changes[len(h.Changes)-1]
	if last.Command != "notes delete" {
		t.Errorf("last change %+v", last)
	}
}

// TestLogEntryFromCommandGetsHeading creates a Work Log entry for a task with notes create
// : it's stored with the title "Task 1.1", renders under that
// heading like a parsed entry, and converts back to the same note. A bullet that names its task
// in a bold lead stays untitled, as the parser reads it.
func TestLogEntryFromCommandGetsHeading(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := filepath.Join(dir, "gad.db")
	out := mustRun(t, "plans", "create", "--db", db, `{"plan": {"slug": "2026-12-01-log", "title": "Log", "created_at": "2026-12-01"},
		"phases": [{"slug": "1", "title": "One"}],
		"tasks": [{"phase_id": "1", "slug": "1.1", "title": "Do it", "kind": "task", "status": "todo", "priority": "high", "comments": null}]}`)
	var d plan.Document
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	task := d.Tasks[0].ID
	note := func(body string) plan.Note {
		t.Helper()
		var res struct{ Note plan.Note }
		out := mustRun(t, "notes", "create", "--db", db, `{"plan_id": "`+d.Plan.ID+`", "kind": "log", "task_id": "`+task+`", "body": "`+body+`"}`)
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatal(err)
		}
		return res.Note
	}
	if n := note("- started"); n.Title != "Task 1.1" {
		t.Errorf("plain entry: title %q, want Task 1.1", n.Title)
	}
	if n := note("- **1.1 ✅** done"); n.Title != "" {
		t.Errorf("bold-lead entry: title %q, want none", n.Title)
	}
	md := mustRun(t, "plans", "render", d.Plan.ID, "--db", db)
	if !regexp.MustCompile(`(?m)^### Task 1\.1 <!-- gad:[a-z0-9:-]+ -->\n\n- started$`).MatchString(md) {
		t.Errorf("no ### Task 1.1 heading above the entry:\n%s", md)
	}

	// Pull and push keep both entries as they are. Render puts the untitled one first (an
	// untitled note after an H3 would read as part of it), so compare them in any order.
	logNotes := func() []string {
		var res struct{ Notes []plan.Note }
		if err := json.Unmarshal([]byte(mustRun(t, "notes", "list", d.Plan.ID, "--kind", "log", "--db", db)), &res); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, n := range res.Notes {
			out = append(out, n.ID+"|"+string(n.TaskID)+"|"+n.Title+"|"+n.Body)
		}
		slices.Sort(out)
		return out
	}
	before := logNotes()
	mustRun(t, "sync", "pull", d.Plan.ID, "--dir", dir, "--db", db)
	mustRun(t, "sync", "push", filepath.Join(dir, "2026-12-01-log.md"), "--db", db)
	if after := logNotes(); !slices.Equal(after, before) {
		t.Errorf("Work Log changed by pull and push:\n was %q\n now %q", before, after)
	}
}
