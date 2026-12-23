package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gad/internal/config"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/schema"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestCreateThenGet(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	want, err := os.ReadFile("../testdata/plans/basic.json")
	if err != nil {
		t.Fatal(err)
	}
	code, out, stderr := runWith(basicJSON, "plans", "create", "--db", db)
	if code != ExitOK || strings.TrimSpace(stderr) != "saved basic ("+basicID+"): 2 phases, 4 tasks" || out != asStored(string(want)) {
		t.Fatalf("create: exit %d, stderr %q, output:\n%s", code, stderr, out)
	}
	code, out, stderr = runWith("", "plans", "get", "--json", "--db", db, basicID)
	if code != ExitOK || out != asStored(string(want)) {
		t.Fatalf("get: exit %d, stderr %q, output:\n%s", code, stderr, out)
	}
	// Same document again: create refuses and points to update, which changes nothing.
	code, _, stderr = runWith(string(want), "plans", "create", "--db", db)
	if code != ExitError || !strings.Contains(stderr, "plan "+basicID+" already exists; to change it:\n  gad plans update "+basicID) {
		t.Fatalf("create again: exit %d, stderr %q", code, stderr)
	}
	code, _, stderr = runWith(string(want), "plans", "update", "--db", db, basicID)
	if code != ExitOK || !strings.Contains(stderr, "(no changes)") {
		t.Fatalf("update: exit %d, stderr %q", code, stderr)
	}
}

// basicID is the plan ID in testdata/plans/basic.json.
const basicID = "00000000-0000-7000-8000-000000000001"

func TestUpdateReimportKeepsIDs(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	runWith(basicJSON, "plans", "create", "--db", db)
	// Converting again with a different ID sequence gives all-new IDs.
	src, _ := os.ReadFile("../testdata/plans/basic.md")
	_, converted, _ := runWithIDs(string(src), func() func() string {
		n := 0x100
		return func() string { n++; return "00000000-0000-7000-8000-" + strings.Repeat("0", 9) + hex3(n) }
	}(), "plans", "convert", "--slug", "basic")
	// create refuses the taken slug and suggests update.
	code, _, stderr := runWith(converted, "plans", "create", "--db", db)
	if code != ExitError || !strings.Contains(stderr, "a plan with slug basic already exists ("+basicID+")") ||
		!strings.Contains(stderr, "gad plans update "+basicID+" < plan.json") {
		t.Fatalf("create: exit %d, stderr %q", code, stderr)
	}
	// update keeps the plan's ID, and the phases' and tasks' by slug.
	code, _, stderr = runWith(converted, "plans", "update", "--db", db, basicID)
	if code != ExitOK || !strings.Contains(stderr, "(6 existing IDs kept) (no changes)") {
		t.Fatalf("re-import: exit %d, stderr %q", code, stderr)
	}
	_, out, _ := runWith("", "plans", "get", "--json", "--db", db, basicID)
	want, _ := os.ReadFile("../testdata/plans/basic.json")
	if out != asStored(string(want)) {
		t.Fatalf("read after re-import isn't the original:\n%s", out)
	}
}

func hex3(n int) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[n>>8&15], digits[n>>4&15], digits[n&15]})
}

// basicJSON is testdata/plans/basic.json, for giving to commands inline or on stdin.
var basicJSON = func() string {
	b, err := os.ReadFile("../testdata/plans/basic.json")
	if err != nil {
		panic(err)
	}
	return string(b)
}()

// TestFileArgumentRejected: gad reads JSON inline or from stdin, never a file path.
func TestFileArgumentRejected(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	for _, args := range [][]string{
		{"plans", "create", "../testdata/plans/basic.json"},
		{"tasks", "create", "task.json"},
		{"tasks", "update", "body.json"},
		{"tasks", "update", task12ID, "edit.json"},
		{"plans", "update", basicID, "plan.json"},
	} {
		code, out, stderr := runWith(basicJSON, append(args, "--db", db)...)
		if code != ExitError || out != "" || !strings.Contains(stderr, "isn't JSON: give JSON inline") {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
	if _, err := os.Stat(db); err == nil {
		// plans create opens (and creates) the database only after reading its input.
		t.Error("a rejected file argument created the database")
	}
}

func TestCreateMarkdownHint(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	code, _, stderr := runWith("", "plans", "create", "--db", db, "../testdata/plans/basic.md")
	if code != ExitError || !strings.Contains(stderr, "gad sync push ../testdata/plans/basic.md") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestCreateInvalidJSON(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	bad, _ := os.ReadFile("../testdata/invalid/bad-status.json")
	code, _, stderr := runWith(string(bad), "plans", "create", "--db", db)
	if code != ExitError || !strings.Contains(stderr, "<stdin>: ") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestGetNotFound(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	code, _, stderr := runWith("", "plans", "get", "--json", "--db", db, "nope")
	if code != ExitError || !strings.Contains(stderr, "plan not found: nope") {
		t.Fatalf("no db: exit %d, stderr %q", code, stderr)
	}
	if _, err := os.Stat(db); err == nil {
		t.Error("read created a database")
	}
	runWith(basicJSON, "plans", "create", "--db", db)
	code, _, stderr = runWith("", "plans", "get", "--json", "--db", db, "nope")
	if code != ExitError || strings.TrimSpace(stderr) != "gad: plan not found: nope" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	mustRun(t, "plans", "get", "--json", "--db", db, "basic") // a slug works
}

func TestDBFromEnv(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "env.db")
	env := map[string]string{"GAD_DB": db}
	if code, _, stderr := run(t, env, "plans", "create", basicJSON); code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if _, err := os.Stat(db); err != nil {
		t.Fatalf("GAD_DB not used: %v", err)
	}
}

func TestListPlans(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := filepath.Join(dir, "gad.db")

	// No database: an empty list, and no database is created.
	code, out, stderr := runWith("", "plans", "list", "--db", db)
	if code != ExitOK || out != "{\n  \"plans\": []\n}\n" {
		t.Fatalf("empty: exit %d, stderr %q, out %q", code, stderr, out)
	}
	if _, err := os.Stat(db); err == nil {
		t.Error("list created a database")
	}

	// Two plans, written newest first; list gives oldest first.
	newer := filepath.Join(dir, "2026-12-01-newer.md")
	src, _ := os.ReadFile("../testdata/plans/basic.md")
	if err := os.WriteFile(newer, []byte(strings.Replace(string(src), "2026-11-01", "2026-12-01", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, conv, _ := runWithIDs("", func() func() string {
		n := 0x100
		return func() string { n++; return "00000000-0000-7000-8000-" + strings.Repeat("0", 9) + hex3(n) }
	}(), "plans", "convert", newer)
	runWith(conv, "plans", "create", "--db", db)
	runWith(basicJSON, "plans", "create", "--db", db)

	code, out, stderr = runWith("", "plans", "list", "--db", db)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if i, j := strings.Index(out, `"slug": "basic"`), strings.Index(out, `"slug": "2026-12-01-newer"`); i < 0 || j < 0 || i > j {
		t.Fatalf("want basic (2026-11-01) before 2026-12-01-newer:\n%s", out)
	}
	if strings.Contains(out, `"phases"`) || strings.Contains(out, `"tasks"`) {
		t.Errorf("list includes phases or tasks:\n%s", out)
	}
	s, err := schema.Compile("plans.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(v); err != nil {
		t.Errorf("output doesn't match schema/plans.v1.json: %v", err)
	}

	if code, _, _ := runWith("", "plans", "list", "extra"); code != ExitUsage {
		t.Errorf("extra argument: exit %d, want %d", code, ExitUsage)
	}
	if code, _, _ := runWith("", "plan", "list"); code != ExitUsage {
		t.Errorf("`plan list` (singular): exit %d, want %d", code, ExitUsage)
	}
}

// TestCreateFromTitle starts a plan from a header object, pulls
// it, and checks the file is the /plan-create template filled in: the same lines, apart from ID
// comments and blank lines.
func TestCreateFromTitle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := filepath.Join(dir, "gad.db")
	code, out, stderr := runWithIDs("", plan.NewID, "plans", "create", "--db", db,
		`{"title": "Plan authoring, part 3!", "objective": "Try the template."}`)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	checkSchema(t, "plan.v1.json", out)
	var doc plan.Document
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	today := time.Now().UTC().Format("2006-01-02")
	if want := today + "-plan-authoring-part-3"; doc.Plan.Slug != want {
		t.Errorf("slug %q, want %q", doc.Plan.Slug, want)
	}
	if len(doc.Phases) != 0 || len(doc.Tasks) != 0 {
		t.Errorf("want an empty Task List: %d phases, %d tasks", len(doc.Phases), len(doc.Tasks))
	}
	if !strings.Contains(stderr, "to write the file: gad sync pull "+doc.Plan.ID) {
		t.Errorf("stderr %q: want the sync pull hint", stderr)
	}

	mustRun(t, "sync", "pull", doc.Plan.ID, "--dir", dir, "--db", db)
	md, err := os.ReadFile(filepath.Join(dir, doc.Plan.Slug+".md"))
	if err != nil {
		t.Fatal(err)
	}
	idRe := regexp.MustCompile(` ?<!-- gad:[a-z0-9:-]+( [0-9TZ:.-]+)? -->`)
	content := func(s string) []string {
		var out []string
		for _, l := range strings.Split(idRe.ReplaceAllString(s, ""), "\n") {
			if l != "" {
				out = append(out, l)
			}
		}
		return out
	}
	// The template's workflow is for plans kept without gad: a stored plan has gad's.
	tmpl := mdplan.Template("Plan authoring, part 3!", "Try the template.", today)
	before, rest, _ := strings.Cut(tmpl, "## Task Update Workflow\n")
	_, after, _ := strings.Cut(rest, "\n## ")
	got, want := content(string(md)), content(before+mustRun(t, "plans", "render", doc.Plan.ID, "--section", "Task Update Workflow", "--db", db)+"## "+after)
	if !slices.Equal(got, want) {
		t.Errorf("pulled file differs from the template:\n%s", strings.Join(got, "\n"))
	}

	// Pushing the pulled file back changes nothing.
	pushed := mustRun(t, "sync", "push", filepath.Join(dir, doc.Plan.Slug+".md"), "--db", db)
	if !strings.Contains(pushed, `"updated": 0`) || !strings.Contains(pushed, `"created": 0`) {
		t.Errorf("push after pull: %s", pushed)
	}
}

func TestCreateFromTitleErrors(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	mustRun(t, "plans", "create", "--db", db, `{"title": "Taken", "slug": "taken"}`)
	for body, want := range map[string]string{
		`{}`:                                   "title is required",
		`{"title": "  "}`:                      "title is required",
		`{"title": "X", "phases": []}`:         `unknown field "phases"`,
		`{"title": 3}`:                         "title: want a string",
		`{"title": "!!!"}`:                     `pass "slug"`,
		`{"title": "X", "slug": "a b"}`:        "with no spaces, slashes or colons",
		`{"title": "X", "slug": "plan-b:1.1"}`: "with no spaces, slashes or colons",
		`{"title": "X", "slug": "taken"}`:      `a plan with slug taken already exists`,
		`{"title": "Two\nlines"}`:              "title: want one line",
	} {
		code, out, stderr := runWith("", "plans", "create", "--db", db, body)
		if code != ExitError || out != "" || !strings.Contains(stderr, want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want %q", body, code, out, stderr, want)
		}
	}
	// --dry-run saves nothing.
	mustRun(t, "plans", "create", "--db", db, "--dry-run", `{"title": "Dry"}`)
	if list := mustRun(t, "plans", "list", "--db", db); strings.Contains(list, "dry") {
		t.Errorf("--dry-run saved the plan: %s", list)
	}
}

// TestCreateFillsDocument sends plans create a whole document that leaves out what gad can fill
// in: IDs, plan_id, created_at and lists. Items name each other
// by slug, and given IDs are kept.
func TestCreateFillsDocument(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	// The 2026-12-01 command-only test's first body, without the made-up ID, created_at and lists.
	out := mustRun(t, "plans", "create", "--db", db, `{"plan": {"slug": "2026-12-01-bare", "title": "Bare"}}`)
	checkSchema(t, "plan.v1.json", out)
	var bare plan.Document
	if err := json.Unmarshal([]byte(out), &bare); err != nil {
		t.Fatal(err)
	}
	if !plan.ValidID(bare.Plan.ID) || bare.Plan.CreatedAt == nil || *bare.Plan.CreatedAt != time.Now().UTC().Format("2006-01-02") {
		t.Errorf("plan header not filled in: %+v", bare.Plan)
	}

	keep := plan.NewID()
	out = mustRun(t, "plans", "create", "--db", db, `{
		"plan": {"slug": "2026-12-01-partial", "title": "Partial", "created_at": "2026-11-30"},
		"phases": [{"id": "`+keep+`", "slug": "1", "title": "Build"}],
		"tasks": [
			{"phase_id": "1", "slug": "1.1", "title": "Schema", "kind": "task", "status": "todo", "priority": "high", "comments": null},
			{"phase_id": "`+keep+`", "slug": "1.2", "title": "Handler", "kind": "task", "status": "todo", "priority": "medium", "comments": null}
		],
		"blockers": [{"task_id": "1.2", "kind": "task", "blocking_task_id": "1.1", "title": "", "outcome": null, "resolved_at": null}]
	}`)
	checkSchema(t, "plan.v1.json", out)
	var d plan.Document
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if *d.Plan.CreatedAt != "2026-11-30" {
		t.Errorf("created_at %q: a given one is kept", *d.Plan.CreatedAt)
	}
	if len(d.Phases) != 1 || d.Phases[0].ID != keep {
		t.Fatalf("phases %+v: want the given ID %s kept", d.Phases, keep)
	}
	if len(d.Tasks) != 2 || len(d.Blockers) != 1 {
		t.Fatalf("got %d tasks, %d blockers", len(d.Tasks), len(d.Blockers))
	}
	for _, task := range d.Tasks {
		if !plan.ValidID(task.ID) || task.PlanID != d.Plan.ID || string(task.PhaseID) != keep {
			t.Errorf("task %s: id %s, plan_id %s, phase_id %s", task.Slug, task.ID, task.PlanID, task.PhaseID)
		}
	}
	if b := d.Blockers[0]; string(b.TaskID) != d.Tasks[1].ID || string(b.BlockingTaskID) != d.Tasks[0].ID {
		t.Errorf("blocker %+v: want 1.2 waiting on 1.1, by ID", b)
	}

	// A slug that names nothing is an error naming the item.
	code, _, stderr := runWith("", "plans", "create", "--db", db, `{"plan": {"slug": "x", "title": "X"},
		"tasks": [{"phase_id": "9", "slug": "9.1", "title": "T", "kind": "task", "status": "todo", "priority": "high", "comments": null}]}`)
	if code != ExitError || !strings.Contains(stderr, `tasks[0]`) || !strings.Contains(stderr, `"9"`) {
		t.Errorf("unknown phase slug: exit %d, stderr %q", code, stderr)
	}
}

// TestRenderHeaderSlotsFromLinks builds a plan from commands, with no header: render writes the template's Created,
// Origin and Related Plans lines, fills them from its links once it has one, and the rendered file pushes back
// unchanged.
func TestRenderHeaderSlotsFromLinks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := filepath.Join(dir, "gad.db")
	out := mustRun(t, "plans", "create", "--db", db, `{"plan": {"slug": "2026-12-01-cmds", "title": "Commands", "created_at": "2026-12-01"}}`)
	var d plan.Document
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if md := mustRun(t, "plans", "render", d.Plan.ID, "--db", db); !strings.Contains(md, "\n- **Created**: 2026-12-01\n- **Origin**: (none)\n- **Related Plans**: (none)\n") {
		t.Errorf("a plan with no links has no header items:\n%s", md)
	}
	mustRun(t, "links", "create", "--db", db, `{"plan_id": "`+d.Plan.ID+`", "kind": "related", "to_ref": "PR #4"}`)
	md := mustRun(t, "plans", "render", d.Plan.ID, "--db", db)
	if want := "- **Created**: 2026-12-01\n"; !strings.Contains(md, want) {
		t.Errorf("render has no %q:\n%s", want, md)
	}
	for _, want := range []string{"\n- **Origin**: (none)\n", "\n- **Related Plans**: PR #4\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("render has no %q:\n%s", want, md)
		}
	}
	before := mustRun(t, "plans", "get", "--json", d.Plan.ID, "--db", db)
	mustRun(t, "sync", "pull", d.Plan.ID, "--dir", dir, "--db", db)
	// The header note and links come back as stored. (The push does add a note for the
	// "## Task List" heading, which render writes without an ID for a plan with no section
	// notes; that's Task 2.5's end-to-end check, not the header's.)
	pushed := mustRun(t, "sync", "push", filepath.Join(dir, "2026-12-01-cmds.md"), "--db", db)
	if !strings.Contains(pushed, `"updated": 0`) || !strings.Contains(pushed, `"deleted": 0`) {
		t.Errorf("push after pull changed the plan: %s", pushed)
	}
	var was, now plan.Document
	if err := json.Unmarshal([]byte(before), &was); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(mustRun(t, "plans", "get", "--json", d.Plan.ID, "--db", db)), &now); err != nil {
		t.Fatal(err)
	}
	header := func(d plan.Document) []plan.Note {
		var out []plan.Note
		for _, n := range d.Notes {
			if n.Kind == plan.NoteHeader {
				out = append(out, n)
			}
		}
		return out
	}
	if !reflect.DeepEqual(header(was), header(now)) || !reflect.DeepEqual(was.Links, now.Links) {
		t.Errorf("header or links changed by the round trip:\n was %+v %+v\n now %+v %+v", header(was), was.Links, header(now), now.Links)
	}
}

// TestPlanStatus: plans update sets a plan's status and refuses an
// unknown one; plans list --status filters; a sync push of the file keeps it; sync pull of an
// closed plan refuses without --dir and writes with it.
func TestPlanStatus(t *testing.T) {
	md, db := syncDir(t)
	f, _ := pushOK(t, md, db)
	got := mustRun(t, "plans", "get", "--json", f.PlanID, "--db", db)
	checkSchema(t, "plan.v1.json", got)
	if !strings.Contains(got, `"status": "active"`) {
		t.Errorf("a new plan isn't active:\n%s", got)
	}
	for _, s := range []string{"paused", "archived", "active", "completed"} { // a closed plan isn't paused
		out := mustRun(t, "plans", "update", f.PlanID, `{"status": "`+s+`"}`, "--db", db)
		checkSchema(t, "plan.v1.json", out)
		if !strings.Contains(out, `"status": "`+s+`"`) {
			t.Errorf("update to %s:\n%s", s, out)
		}
	}
	if code, _, stderr := runWith("", "plans", "update", f.PlanID, `{"status": "done"}`, "--db", db); code != ExitUsage || !strings.Contains(stderr, "want active, paused, completed or archived") {
		t.Errorf("unknown status: exit %d, %s", code, stderr)
	}
	mustRunIn(t, basicJSON, "plans", "create", "--db", db)
	for status, want := range map[string]string{"completed": "2026-12-01-demo", "active": "basic", "": "basic 2026-12-01-demo"} {
		args := []string{"plans", "list", "--db", db}
		if status != "" {
			args = append(args, "--status", status)
		}
		var list plan.List
		if err := json.Unmarshal([]byte(mustRun(t, args...)), &list); err != nil {
			t.Fatal(err)
		}
		var slugs []string
		for _, p := range list.Plans {
			slugs = append(slugs, p.Slug)
		}
		if strings.Join(slugs, " ") != want {
			t.Errorf("--status %q: got %v, want %s", status, slugs, want)
		}
	}
	if code, _, _ := runWith("", "plans", "list", "--status", "done", "--db", db); code != ExitUsage {
		t.Errorf("list --status done: exit %d", code)
	}

	// A push of the file (which has no status line) keeps it completed.
	editFile(t, md, "| 1.1 | First |", "| 1.1 | First, edited |")
	pushOK(t, md, db)
	if got := mustRun(t, "plans", "get", "--json", f.PlanID, "--db", db); !strings.Contains(got, `"status": "completed"`) {
		t.Errorf("push changed the status:\n%s", got)
	}
	// Pull refuses into the default plans/ directory, naming the archive; --dir writes it.
	t.Chdir(filepath.Dir(filepath.Dir(md)))
	if got := runErr(t, "", "sync", "pull", f.PlanID, "--db", db); !strings.Contains(got, "is completed, and isn't written to") {
		t.Errorf("pull of a completed plan: %s", got)
	}
	other := filepath.Join(t.TempDir(), "archive")
	if out := mustRun(t, "sync", "pull", f.PlanID, "--dir", other, "--db", db); filesOf(t, out).Markdown != filepath.Join(other, "2026-12-01-demo.md") {
		t.Errorf("pull --dir: %s", out)
	}
}

// TestPauseWarnsOfTasksInProgress: pausing a plan with a task in progress
// warns, naming the task and how to resume, since its agent goes on; pausing one with none, or a paused one again,
// doesn't.
func TestPauseWarnsOfTasksInProgress(t *testing.T) {
	md, db := syncDir(t)
	f, _ := pushOK(t, md, db)
	pause := func() string {
		code, out, stderr := runWith("", "plans", "update", f.PlanID, `{"status": "paused"}`, "--db", db)
		if code != ExitOK || !strings.Contains(out, `"status": "paused"`) {
			t.Fatalf("pause: exit %d\n%s\n%s", code, out, stderr)
		}
		return stderr
	}
	if stderr := pause(); strings.Contains(stderr, "in progress") {
		t.Errorf("paused with no task in progress, it warns: %s", stderr)
	}
	mustRun(t, "plans", "update", f.PlanID, `{"status": "active"}`, "--db", db)
	mustRun(t, "tasks", "update", f.PlanID+":1.1", `{"status": "in_progress"}`, "--db", db)
	want := `2026-12-01-demo is paused with tasks in progress: 1.1. Pausing doesn't stop the agents working them. ` +
		`To resume it: gad plans update 2026-12-01-demo '{"status": "active"}'`
	if stderr := pause(); !strings.Contains(stderr, want) {
		t.Errorf("pause with 1.1 in progress: want %q in\n%s", want, stderr)
	}
	if stderr := pause(); strings.Contains(stderr, "in progress") {
		t.Errorf("pausing a paused plan warns again: %s", stderr)
	}
	// Pausing a closed plan would reopen it unnoticed.
	mustRun(t, "plans", "update", f.PlanID, `{"status": "archived"}`, "--db", db)
	code, _, stderr := runWith("", "plans", "update", f.PlanID, `{"status": "paused"}`, "--db", db)
	if code == ExitOK || !strings.Contains(stderr, "plan 2026-12-01-demo is archived: only an open plan is paused. Reopen it first") {
		t.Errorf("an archived plan paused: exit %d, %s", code, stderr)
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

// TestListPlansCountsAndStale checks `plans list`'s read-only fields: counts by status, updated_at, and stale against plans.stale_after_days or
// --stale-days, with a fixed clock; and that an item still goes back in to `plans update`.
func TestListPlansCountsAndStale(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	mustRunIn(t, basicJSON, "plans", "create", "--db", db)
	// A Future to-do isn't counted; a paused task is.
	mustRun(t, "tasks", "create", `{"plan_id": "00000000-0000-7000-8000-000000000001", "kind": "todo", "title": "Later"}`, "--db", db)
	mustRun(t, "tasks", "update", "00000000-0000-7000-8000-000000000006", `{"status": "paused"}`, "--db", db)
	var stored plan.List
	if err := json.Unmarshal([]byte(mustRun(t, "plans", "list", "--db", db)), &stored); err != nil {
		t.Fatal(err)
	}
	updated, err := time.Parse(time.RFC3339Nano, stored.Plans[0].UpdatedAt)
	if err != nil {
		t.Fatalf("updated_at: %v", err)
	}

	// list runs `plans list` at the given age of the plan, with plans.stale_after_days = days.
	list := func(age time.Duration, days int, args ...string) (int, plan.List, string) {
		t.Helper()
		var out, errb bytes.Buffer
		env := Env{
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" },
			NewID: plan.NewID, Config: &config.Resolved{DBPath: db, StaleDays: days},
			Now: func() time.Time { return updated.Add(age) },
		}
		code := Run(env, append([]string{"plans", "list"}, args...))
		var l plan.List
		if code == ExitOK {
			if err := json.Unmarshal(out.Bytes(), &l); err != nil {
				t.Fatal(err)
			}
		}
		return code, l, errb.String()
	}

	_, l, _ := list(0, 14)
	want := plan.TaskCounts{InProgress: 1, Completed: 1, Skipped: 1, Paused: 1, Total: 4, Done: 2}
	if got := l.Plans[0].Counts; got != want {
		t.Errorf("counts = %+v, want %+v", got, want)
	}
	day := 24 * time.Hour
	for _, tc := range []struct {
		name      string
		age       time.Duration
		days      int
		args      []string
		wantStale bool
		wantN     int
	}{
		{"a minute short of the config's 14 days", 14*day - time.Minute, 14, nil, false, 1},
		{"exactly the config's 14 days", 14 * day, 14, nil, true, 1},
		{"--stale leaves out a fresh plan", 13 * day, 14, []string{"--stale"}, false, 0},
		{"--stale keeps a stale one", 20 * day, 14, []string{"--stale"}, true, 1},
		{"--stale-days beats the config", 2 * day, 14, []string{"--stale-days", "2"}, true, 1},
		{"0 makes every plan stale", 0, 0, nil, true, 1},
		{"more days than a Duration holds", 20 * day, 14, []string{"--stale-days", "200000"}, false, 1},
		{"more days than a Duration holds, from the config", 20 * day, 200000, nil, false, 1},
		{"--stale with --status that matches nothing", 20 * day, 14, []string{"--stale", "--status", "completed"}, false, 0},
	} {
		code, l, stderr := list(tc.age, tc.days, tc.args...)
		if code != ExitOK {
			t.Fatalf("%s: exit %d: %s", tc.name, code, stderr)
		}
		if len(l.Plans) != tc.wantN || (tc.wantN == 1 && l.Plans[0].Stale != tc.wantStale) {
			t.Errorf("%s: got %+v, want %d plans, stale %v", tc.name, l.Plans, tc.wantN, tc.wantStale)
		}
	}
	for _, bad := range [][]string{{"--stale-days", "-1"}, {"--stale-days", "x"}} {
		if code, _, _ := list(0, 14, bad...); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", bad, code, ExitUsage)
		}
	}

	// An item, read-only fields included, goes back in as a header update.
	item, err := json.Marshal(l.Plans[0])
	if err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runWith(string(item), "plans", "update", l.Plans[0].ID, "--db", db); code != ExitOK {
		t.Errorf("plans update with a list item: exit %d: %s", code, stderr)
	}
}
