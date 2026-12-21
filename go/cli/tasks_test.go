package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gad/internal/plan"
	"gad/schema"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// basicDB returns a new database holding testdata/plans/basic.json.
func basicDB(t *testing.T) string {
	t.Helper()
	db := filepath.Join(t.TempDir(), "gad.db")
	if code, _, stderr := runWith(basicJSON, "plans", "create", "--db", db); code != ExitOK {
		t.Fatalf("create: exit %d: %s", code, stderr)
	}
	return db
}

// mustRun runs gad and fails the test unless it exits 0. It returns stdout.
func mustRun(t *testing.T, args ...string) string {
	t.Helper()
	code, out, stderr := runWithIDs("", plan.NewID, args...)
	if code != ExitOK {
		t.Fatalf("gad %v: exit %d: %s", args, code, stderr)
	}
	return out
}

// checkSchema fails the test unless out matches the named schema.
func checkSchema(t *testing.T, name, out string) {
	t.Helper()
	s, err := schema.Compile(name)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(v); err != nil {
		t.Errorf("output doesn't match schema/%s: %v\n%s", name, err, out)
	}
}

func decodeTask(t *testing.T, out string) plan.StoredTask {
	t.Helper()
	checkSchema(t, "task.v1.json", out)
	var d plan.TaskDocument
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	return d.Task
}

func taskSlugs(t *testing.T, out string) string {
	t.Helper()
	checkSchema(t, "tasks.v1.json", out)
	var l plan.TaskList
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatal(err)
	}
	var s []string
	for _, task := range l.Tasks {
		s = append(s, task.Slug)
	}
	return strings.Join(s, " ")
}

// IDs in testdata/plans/basic.json.
const (
	phase1ID  = "00000000-0000-7000-8000-000000000002"
	phase2BID = "00000000-0000-7000-8000-000000000005"
	task11ID  = "00000000-0000-7000-8000-000000000003"
	task12ID  = "00000000-0000-7000-8000-000000000004"
	task2B1ID = "00000000-0000-7000-8000-000000000006"
)

func TestTasksList(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{nil, "1.1 1.2 2B.1 2B.1B"},
		{[]string{"--phase", phase2BID}, "2B.1 2B.1B"},
		{[]string{"--status", "todo"}, "2B.1"},
		{[]string{"--phase", phase1ID, "--status", "todo"}, ""},
	} {
		out := mustRun(t, append([]string{"tasks", "list", basicID, "--db", db}, tc.flags...)...)
		if got := taskSlugs(t, out); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.flags, got, tc.want)
		}
	}
	// A phase's slug works where the plan is known.
	if out := mustRun(t, "tasks", "list", basicID, "--db", db, "--phase", "2B"); taskSlugs(t, out) != "2B.1 2B.1B" {
		t.Errorf("--phase 2B: got %q", taskSlugs(t, out))
	}
	if code, _, stderr := runWith("", "tasks", "list", basicID, "--db", db, "--phase", "9"); code != ExitError ||
		!strings.Contains(stderr, "no phase 9 in plan basic") {
		t.Errorf("unknown phase slug: exit %d, stderr %q", code, stderr)
	}
}

func TestTasksGet(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	task := decodeTask(t, mustRun(t, "tasks", "get", "--db", db, task2B1ID))
	if task.Slug != "2B.1" || task.Title != "Handle a | pipe" || task.Status != plan.StatusTodo || task.Comments == nil {
		t.Errorf("got %+v", task)
	}
	if code, _, stderr := runWith("", "tasks", "get", "--db", db, basicID); code != ExitError || strings.TrimSpace(stderr) != "gad: task not found: "+basicID {
		t.Errorf("a plan's ID: exit %d, stderr %q", code, stderr)
	}
	// A bare slug needs its plan; <plan-slug>:<slug> works.
	if code, _, stderr := runWith("", "tasks", "get", "--db", db, "2B.1"); code != ExitError || !strings.Contains(stderr, "want an ID or <plan-slug>:2B.1") {
		t.Errorf("bare slug: exit %d, stderr %q", code, stderr)
	}
	if got := decodeTask(t, mustRun(t, "tasks", "get", "--db", db, "basic:2B.1")); got.ID != task2B1ID {
		t.Errorf("basic:2B.1: got %s", got.ID)
	}
	missing := filepath.Join(t.TempDir(), "missing.db")
	if code, _, _ := runWith("", "tasks", "get", "--db", missing, task2B1ID); code != ExitError {
		t.Errorf("no database: exit %d", code)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("tasks get created a database")
	}
}

func TestTasksCreate(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	// Defaults; the slug is the phase's next number, past 2B.1B's. Inline JSON.
	task := decodeTask(t, mustRun(t, "tasks", "create", "--db", db, `{"phase_id": "`+phase2BID+`", "title": "New `+"`task`"+`"}`))
	if task.Slug != "2B.2" || task.PlanID != basicID || task.Status != plan.StatusTodo ||
		task.Priority != plan.PriorityMedium || task.Comments != nil || !plan.ValidID(task.ID) {
		t.Errorf("got %+v", task)
	}
	// Every field, including the ID, from stdin.
	const newID = "00000000-0000-7000-8000-0000000000aa"
	in := `{"id": "` + newID + `", "plan_id": "` + basicID + `", "phase_id": "` + phase1ID + `", "slug": "1.1B",
		"title": "Squeezed in", "status": "blocked", "priority": "high", "comments": "Waits on 1.1"}`
	// blocked with no blocker is refused, unless --force.
	if code, _, stderr := runWithIDs(in, plan.NewID, "tasks", "create", "--db", db); code != ExitError ||
		!strings.Contains(stderr, "1.1B: status blocked is invalid: it has no open blocker") {
		t.Fatalf("blocked with no blocker: exit %d: %s", code, stderr)
	}
	code, out, stderr := runWithIDs(in, plan.NewID, "tasks", "create", "--db", db, "--force")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	task = decodeTask(t, out)
	if task.ID != newID || task.Slug != "1.1B" || task.Status != plan.StatusBlocked || task.Priority != plan.PriorityHigh ||
		task.Comments == nil || *task.Comments != "Waits on 1.1" {
		t.Errorf("got %+v", task)
	}
	if got := taskSlugs(t, mustRun(t, "tasks", "list", basicID, "--db", db)); got != "1.1 1.1B 1.2 2B.1 2B.1B 2B.2" {
		t.Errorf("after create: %q", got)
	}

	for _, tc := range []struct{ in, want string }{
		{`{"phase_id": "` + phase1ID + `", "slug": "1.2", "title": "x"}`, "slug 1.2 is taken by task " + task12ID},
		{`{"phase_id": "` + basicID + `", "title": "x"}`, "phase not found: " + basicID},
		{`{"phase_id": "` + phase1ID + `", "slug": "bad", "title": "x"}`, `slug "bad" doesn't look like 1.1`},
		{`{"id": "` + task12ID + `", "phase_id": "` + phase1ID + `", "title": "x"}`, "task " + task12ID + " already exists"},
		{`{"plan_id": "` + phase1ID + `", "phase_id": "` + phase1ID + `", "title": "x"}`, "doesn't match phase"},
		{`{"phase_id": "` + phase1ID + `", "title": "x", "status": "done"}`, `unknown status "done"`},
		{`{"phase_id": "` + phase1ID + `", "title": "x", "owner": "me"}`, `unknown field "owner"`},
		{`{"phase_id": "` + phase1ID + `", "title": ""}`, "title is empty"},
		{`{"title": "x"}`, "phase_id and title are required"},
		{`[1]`, "want a JSON object, not an array"},
	} {
		code, _, stderr := runWith("", "tasks", "create", "--db", db, tc.in)
		if code != ExitError || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, stderr %q, want %q", tc.in, code, stderr, tc.want)
		}
	}
}

func TestTasksUpdate(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	before := decodeTask(t, mustRun(t, "tasks", "get", task12ID, "--db", db))
	task := decodeTask(t, mustRun(t, "tasks", "update", task12ID, "--db", db, `{"status": "completed", "comments": "Approved"}`))
	if task.ID != before.ID || task.Status != plan.StatusCompleted || *task.Comments != "Approved" ||
		task.Title != before.Title || task.Priority != before.Priority {
		t.Errorf("got %+v", task)
	}
	// Clear comments; move to another phase with a new slug. id and plan_id equal to the stored
	// values are accepted.
	task = decodeTask(t, mustRun(t, "tasks", "update", task12ID, "--db", db,
		`{"id": "`+task12ID+`", "plan_id": "`+basicID+`", "comments": null, "phase_id": "`+phase2BID+`", "slug": "2B.5"}`))
	if task.ID != before.ID || task.Comments != nil || task.Slug != "2B.5" || string(task.PhaseID) != phase2BID {
		t.Errorf("got %+v", task)
	}
	if got := taskSlugs(t, mustRun(t, "tasks", "list", basicID, "--db", db, "--phase", phase2BID)); got != "2B.1 2B.1B 2B.5" {
		t.Errorf("after move: %q", got)
	}
	// get output, edited, goes back in.
	edited := mustRun(t, "tasks", "get", task12ID, "--db", db)
	var d plan.TaskDocument
	if err := json.Unmarshal([]byte(edited), &d); err != nil {
		t.Fatal(err)
	}
	d.Task.Title = "Edited"
	b, _ := json.Marshal(d)
	if task = decodeTask(t, mustRunIn(t, string(b), "tasks", "update", task12ID, "--db", db)); task.Title != "Edited" {
		t.Errorf("round trip: %+v", task)
	}

	for _, tc := range []struct{ in, want string }{
		{`{"slug": "1.1"}`, "slug 1.1 is taken by task"},
		{`{"id": "` + task2B1ID + `"}`, "id can't be updated"},
		{`{"plan_id": "` + phase1ID + `"}`, "plan_id can't be updated"},
		{`{"created_at": "2026-01-01"}`, "created_at can't be updated"},
		{`{"phase_id": "` + basicID + `"}`, "is not a phase of plan"},
		{`{"title": null}`, "title: want a string"},
		{`{"priority": "urgent"}`, `unknown priority "urgent"`},
	} {
		code, _, stderr := runWith("", "tasks", "update", task12ID, "--db", db, tc.in)
		if code != ExitError || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, stderr %q, want %q", tc.in, code, stderr, tc.want)
		}
	}
	// The plan still validates.
	if code, _, stderr := runWith("", "plans", "get", "--json", basicID, "--db", db); code != ExitOK {
		t.Errorf("plans get: exit %d: %s", code, stderr)
	}
}

func TestPlansUpdatePartial(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	out := mustRun(t, "plans", "update", basicID, "--db", db, `{"title": "Renamed", "objective": null, "slug": "basic-2"}`)
	checkSchema(t, "plan.v1.json", out)
	doc, err := plan.Decode(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Plan.ID != basicID || doc.Plan.Slug != "basic-2" || doc.Plan.Title != "Renamed" || doc.Plan.Objective != nil ||
		doc.Plan.CreatedAt == nil || len(doc.Tasks) != 4 {
		t.Errorf("got %+v", doc.Plan)
	}

	// A second plan, with its own IDs, to collide with.
	src, _ := os.ReadFile("../testdata/plans/basic.md")
	_, conv, _ := runWithIDs(string(src), plan.NewID, "plans", "convert", "--slug", "other")
	if code, _, stderr := runWith(conv, "plans", "create", "--db", db); code != ExitOK {
		t.Fatalf("create second plan: exit %d: %s", code, stderr)
	}
	for _, tc := range []struct {
		id, in, want string
	}{
		{basicID, `{"slug": "other"}`, "a plan with slug other already exists"},
		{basicID, `{"created_at": null}`, "created_at can't be cleared"},
		{basicID, `{"id": "` + task12ID + `"}`, "id can't be updated"},
		{basicID, `{"phases": []}`, `unknown field "phases"`},
		{"nope", `{"title": "x"}`, "plan not found: nope"},
	} {
		code, _, stderr := runWith("", "plans", "update", "--db", db, tc.id, tc.in)
		if code != ExitError || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, stderr %q, want %q", tc.in, code, stderr, tc.want)
		}
	}
	// Unchanged id and created_at are fine.
	mustRun(t, "plans", "update", basicID, "--db", db, `{"id": "`+basicID+`", "created_at": "2026-11-01", "title": "Again"}`)
}

func TestPlansUpdateWhole(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	src, _ := os.ReadFile("../testdata/plans/basic.md")
	edited := strings.Replace(string(src), "Review it", "Review it twice", 1)
	_, conv, _ := runWithIDs(edited, plan.NewID, "plans", "convert", "--slug", "basic")
	code, out, stderr := runWith(conv, "plans", "update", "--db", db, basicID)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	doc, _ := plan.Decode(strings.NewReader(out))
	if doc.Plan.ID != basicID || doc.Tasks[1].ID != task12ID || doc.Tasks[1].Title != "Review it twice" {
		t.Errorf("got %+v", doc)
	}
	// A whole document may change the plan's Created date.
	moved := strings.Replace(conv, "2026-11-01", "2026-12-01", 1)
	if out := mustRunIn(t, moved, "plans", "update", "--db", db, basicID); !strings.Contains(out, `"created_at": "2026-12-01"`) {
		t.Errorf("created_at in a whole document: %s", out)
	}
	// A document whose plan ID is another stored plan is refused.
	_, other, _ := runWithIDs(string(src), plan.NewID, "plans", "convert", "--slug", "other")
	mustRunIn(t, other, "plans", "create", "--db", db)
	otherDoc, _ := plan.Decode(strings.NewReader(other))
	if code, _, stderr := runWith(other, "plans", "update", "--db", db, basicID); code != ExitError ||
		!strings.Contains(stderr, "plan id "+otherDoc.Plan.ID+" is another stored plan") {
		t.Errorf("other plan's id: exit %d, stderr %q", code, stderr)
	}
}

func mustRunIn(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	code, out, stderr := runWithIDs(stdin, plan.NewID, args...)
	if code != ExitOK {
		t.Fatalf("gad %v: exit %d: %s", args, code, stderr)
	}
	return out
}

func TestTasksDelete(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	out := mustRun(t, "tasks", "delete", task12ID, "--db", db)
	if task := decodeTask(t, out); task.ID != task12ID || task.Slug != "1.2" {
		t.Errorf("printed %+v", task)
	}
	if got := taskSlugs(t, mustRun(t, "tasks", "list", basicID, "--db", db)); got != "1.1 2B.1 2B.1B" {
		t.Errorf("after delete: %q", got)
	}
	code, _, stderr := runWith("", "tasks", "delete", task12ID, "--db", db)
	if code != ExitError || strings.TrimSpace(stderr) != "gad: task not found: "+task12ID {
		t.Errorf("delete again: exit %d, stderr %q", code, stderr)
	}
	// The printed task restores it, with its ID.
	mustRunIn(t, out, "tasks", "create", "--db", db)
	want, _ := os.ReadFile("../testdata/plans/basic.json")
	if got := mustRun(t, "plans", "get", "--json", basicID, "--db", db); unlinked(t, got) != unlinked(t, asStored(string(want))) {
		t.Errorf("after restore:\n%s", got)
	}
	if code, _, _ := runWith("", "tasks", "delete", "--db", db); code != ExitUsage {
		t.Errorf("no id: exit %d", code)
	}
}

func TestPlansDelete(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	want, _ := os.ReadFile("../testdata/plans/basic.json")
	code, out, stderr := runWith("", "plans", "delete", basicID, "--db", db)
	if code != ExitOK || out != asStored(string(want)) || strings.TrimSpace(stderr) != "deleted basic ("+basicID+"): 2 phases, 4 tasks" {
		t.Fatalf("exit %d, stderr %q, out:\n%s", code, stderr, out)
	}
	if code, _, _ := runWith("", "plans", "get", "--json", basicID, "--db", db); code != ExitError {
		t.Error("plan still there")
	}
	if code, _, _ := runWith("", "tasks", "get", task12ID, "--db", db); code != ExitError {
		t.Error("task outlived its plan")
	}
	if got := mustRun(t, "plans", "list", "--db", db); strings.Contains(got, basicID) {
		t.Errorf("still listed:\n%s", got)
	}
	code, _, stderr = runWith("", "plans", "delete", basicID, "--db", db)
	if code != ExitError || strings.TrimSpace(stderr) != "gad: plan not found: "+basicID {
		t.Errorf("delete again: exit %d, stderr %q", code, stderr)
	}
	// The printed plan restores it.
	mustRunIn(t, out, "plans", "create", "--db", db)
	if got := mustRun(t, "plans", "get", "--json", basicID, "--db", db); got != asStored(string(want)) {
		t.Errorf("after restore:\n%s", got)
	}

	missing := filepath.Join(t.TempDir(), "missing.db")
	if code, _, _ := runWith("", "plans", "delete", basicID, "--db", missing); code != ExitError {
		t.Errorf("no database: exit %d", code)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("plans delete created a database")
	}
}

// TestTasksCreateConcurrent runs several `tasks create` at once on one plan, each with its own
// store as separate processes would have. Every task is kept, and each gets its own next slug.
// On a busy machine the last in line can wait longer than busy_timeout: that one saved nothing, so it tries again.
func TestTasksCreateConcurrent(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	before := len(strings.Fields(taskSlugs(t, mustRun(t, "tasks", "list", "--db", db, basicID))))
	const n = 8
	var wg sync.WaitGroup
	outs := make(chan string, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for try := 1; ; try++ {
				code, out, stderr := runWithIDs("", plan.NewID, "tasks", "create", "--db", db, `{"phase_id": "`+phase2BID+`", "title": "Concurrent"}`)
				if code == ExitOK {
					outs <- out
					return
				}
				if !strings.Contains(stderr, "database is locked") || try == 10 {
					t.Errorf("try %d: exit %d: %s", try, code, stderr)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(outs)
	seen := map[string]bool{}
	for out := range outs {
		s := decodeTask(t, out).Slug
		if seen[s] {
			t.Errorf("slug %s given twice", s)
		}
		seen[s] = true
	}
	if got := len(strings.Fields(taskSlugs(t, mustRun(t, "tasks", "list", "--db", db, basicID)))); got != before+n {
		t.Errorf("tasks: got %d, want %d", got, before+n)
	}
}

// Task Breakdown fields: update sets, changes and clears them; get and update print them; list
// leaves them out unless --fields; create takes them; the refusals name the problem.
func TestTasksBreakdownFields(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	task := decodeTask(t, mustRun(t, "tasks", "update", task12ID, "--db", db,
		`{"design": "Do it:\n\n- one\n- two", "verification": "go test ./..."}`))
	if task.Design == nil || *task.Design != "Do it:\n\n- one\n- two" || *task.Verification != "go test ./..." || task.Unknowns != nil {
		t.Fatalf("update: %+v", task)
	}
	if got := decodeTask(t, mustRun(t, "tasks", "get", task12ID, "--db", db)); *got.Verification != "go test ./..." {
		t.Errorf("get: %+v", got)
	}
	task = decodeTask(t, mustRun(t, "tasks", "update", task12ID, "--db", db, `{"design": null, "unknowns": "None."}`))
	if task.Design != nil || *task.Unknowns != "None." || *task.Verification != "go test ./..." {
		t.Errorf("clear and add: %+v", task)
	}

	out := mustRun(t, "tasks", "list", basicID, "--db", db)
	checkSchema(t, "tasks.v1.json", out)
	if strings.Contains(out, `"verification"`) {
		t.Errorf("list without --fields prints fields:\n%s", out)
	}
	out = mustRun(t, "tasks", "list", basicID, "--db", db, "--fields")
	checkSchema(t, "tasks.v1.json", out)
	if !strings.Contains(out, `"verification": "go test ./..."`) {
		t.Errorf("list --fields has no verification:\n%s", out)
	}

	created := decodeTask(t, mustRun(t, "tasks", "create", "--db", db,
		`{"phase_id": "`+phase1ID+`", "title": "New", "relevant_files": "`+"`a.go`"+`"}`))
	if created.RelevantFiles == nil || *created.RelevantFiles != "`a.go`" {
		t.Errorf("create: %+v", created)
	}
	// The store gave the new task and 1.2 Breakdown headings; the plan renders them.
	md := mustRun(t, "plans", "render", basicID, "--db", db)
	if !strings.Contains(md, "### Task 1.2 — ") || !strings.Contains(md, "**Relevant files**: `a.go`") {
		t.Errorf("render:\n%s", md)
	}

	for _, tc := range []struct{ id, in, want string }{
		{task12ID, `{"verification": " "}`, "verification is empty; send null to clear it"},
		{task12ID, `{"design": 1}`, "design"},
		// basic's 1.1 has a free-text Breakdown entry.
		{task11ID, `{"design": "x"}`, "Task Breakdown entry is free text"},
	} {
		code, _, stderr := runWith("", "tasks", "update", tc.id, "--db", db, tc.in)
		if code != ExitError || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, stderr %q, want %q", tc.in, code, stderr, tc.want)
		}
	}
	code, _, stderr := runWith("", "tasks", "create", "--db", db, `{"kind": "todo", "plan_id": "`+basicID+`", "title": "Later", "design": "x"}`)
	if code != ExitError || !strings.Contains(stderr, "a todo has no Task Breakdown fields") {
		t.Errorf("todo with a field: exit %d, stderr %q", code, stderr)
	}
}

func TestTodoTasks(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	mustRunIn(t, basicJSON, "plans", "create", "--db", db)
	out := mustRun(t, "tasks", "create", `{"kind": "todo", "plan_id": "`+basicID+`", "title": "Later"}`, "--db", db)
	var got plan.TaskDocument
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Task.Slug != "todo-1" || got.Task.PhaseID != "" || got.Task.Kind != plan.KindTodo || !strings.Contains(out, `"phase_id": null`) {
		t.Fatalf("create todo: %s", out)
	}
	if list := mustRun(t, "tasks", "list", basicID, "--kind", "todo", "--db", db); strings.Count(list, `"kind": "todo"`) != 1 || strings.Contains(list, `"kind": "task"`) {
		t.Errorf("list --kind todo: %s", list)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"tasks", "create", `{"kind": "todo", "title": "No plan"}`}, "plan_id and title are required for a todo"},
		{[]string{"tasks", "create", `{"kind": "todo", "plan_id": "` + basicID + `", "phase_id": "` + basicID + `", "title": "X"}`}, "a todo has no phase"},
		{[]string{"tasks", "update", got.Task.ID, `{"phase_id": "` + basicID + `"}`}, "a todo has no phase"},
		{[]string{"tasks", "update", got.Task.ID, `{"kind": "task"}`}, "to make a todo a task, give its phase_id too"},
		{[]string{"tasks", "update", got.Task.ID, `{"slug": "1.9"}`}, `a todo's slug "1.9" doesn't look like todo-1`},
	} {
		if code, _, stderr := runWith("", append(c.args, "--db", db)...); code != ExitError || !strings.Contains(stderr, c.want) {
			t.Errorf("%v: exit %d, %q; want %q", c.args, code, stderr, c.want)
		}
	}
	// get output goes back into update unchanged.
	mustRunIn(t, out, "tasks", "update", got.Task.ID, "--db", db)
	// The default list is Task List rows only.
	if list := mustRun(t, "tasks", "list", basicID, "--db", db); strings.Contains(list, `"kind": "todo"`) {
		t.Errorf("default list has the todo: %s", list)
	}
	if list := mustRun(t, "tasks", "list", basicID, "--kind", "all", "--db", db); strings.Count(list, `"kind"`) != 5 {
		t.Errorf("--kind all: %s", list)
	}

	// Promote the todo to a task in phase 2B: it takes the phase's next number.
	out = mustRun(t, "tasks", "update", got.Task.ID, `{"kind": "task", "phase_id": "`+phase2BID+`"}`, "--db", db)
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Task.Kind != plan.KindTask || got.Task.Slug != "2B.2" || string(got.Task.PhaseID) != phase2BID {
		t.Fatalf("promoted: %s", out)
	}
	// And back.
	out = mustRun(t, "tasks", "update", got.Task.ID, `{"kind": "todo"}`, "--db", db)
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Task.Kind != plan.KindTodo || got.Task.Slug != "todo-1" || got.Task.PhaseID != "" {
		t.Fatalf("demoted: %s", out)
	}
}
