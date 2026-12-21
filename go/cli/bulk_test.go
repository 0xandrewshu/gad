package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"gad/internal/plan"
)

// twoPlanDB returns a database holding basic.json and a second plan converted from basic.md
// (slug "other", new IDs), and the second plan as stored.
func twoPlanDB(t *testing.T) (string, plan.Document) {
	t.Helper()
	db := basicDB(t)
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	conv := mustRunIn(t, string(src), "plans", "convert", "--slug", "other")
	other, err := plan.Decode(strings.NewReader(mustRunIn(t, conv, "plans", "create", "--db", db)))
	if err != nil {
		t.Fatal(err)
	}
	return db, other
}

// snapshot returns both plans as `plans get` prints them, to check that a failed batch changed
// nothing.
func snapshot(t *testing.T, db string, other plan.Document) string {
	t.Helper()
	return mustRun(t, "plans", "get", "--json", basicID, "--db", db) + mustRun(t, "plans", "get", "--json", other.Plan.ID, "--db", db)
}

// unlinked returns plan documents (one or more, one after another) with every note's task_id and slug
// resolved. Deleting a task unlinks its notes (ON DELETE SET NULL), and restoring the task from
// delete output doesn't link them again, so restore checks compare plans without the links.
func unlinked(t *testing.T, docs string) string {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(docs))
	var b strings.Builder
	for dec.More() {
		var d plan.Document
		if err := dec.Decode(&d); err != nil {
			t.Fatal(err)
		}
		for i := range d.Notes {
			d.Notes[i].TaskID = ""
			d.Notes[i].Slug = "" // derived from the task, so it changes with task_id
		}
		var w bytes.Buffer
		if err := plan.Encode(&w, d); err != nil {
			t.Fatal(err)
		}
		b.WriteString(w.String())
	}
	return b.String()
}

func otherTask(t *testing.T, other plan.Document, slug string) plan.Task {
	t.Helper()
	for _, tk := range other.Tasks {
		if tk.Slug == slug {
			return tk
		}
	}
	t.Fatalf("other plan has no task %s", slug)
	return plan.Task{}
}

func decodeTasks(t *testing.T, out string) []plan.StoredTask {
	t.Helper()
	checkSchema(t, "tasks.v1.json", out)
	var l plan.TaskList
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatal(err)
	}
	return l.Tasks
}

var stampRe = regexp.MustCompile(`"(created_at|updated_at)": "[^"]*T[^"]*"`)

// noStamps blanks the row timestamps in task output, for comparing two runs.
func noStamps(out string) string { return stampRe.ReplaceAllString(out, `"$1": "…"`) }

func body(items ...string) string {
	return `{"tasks": [` + strings.Join(items, ", ") + `]}`
}

// TestBulkRefusals: each refusal names the item by index and ID, and leaves both
// plans as they were.
func TestBulkRefusals(t *testing.T) {
	t.Parallel()
	db, other := twoPlanDB(t)
	before := snapshot(t, db, other)
	o11 := otherTask(t, other, "1.1")
	ok := `{"id": "` + task12ID + `", "title": "fine"}`
	for _, tc := range []struct {
		name, op, body, want string
	}{
		{
			"unknown field", "update", body(ok, `{"id": "`+task2B1ID+`", "owner": "me"}`),
			"tasks[1] (" + task2B1ID + `): unknown field "owner" (want id,`,
		},
		{"duplicate id", "update", body(ok, ok), "tasks[1] (" + task12ID + "): id given twice (also tasks[0])"},
		{
			"wrong plan_id on create", "create", body(`{"plan_id": "` + other.Plan.ID + `", "phase_id": "` + phase1ID + `", "title": "x"}`),
			"tasks[0] (null): plan_id " + other.Plan.ID + " doesn't match phase " + phase1ID,
		},
		{
			"wrong plan_id on update", "update", body(ok, `{"id": "`+o11.ID+`", "plan_id": "`+basicID+`"}`),
			"tasks[1] (" + o11.ID + "): plan_id can't be updated",
		},
		{
			"phase from another plan", "update", body(ok, `{"id": "`+task2B1ID+`", "phase_id": "`+other.Phases[0].ID+`"}`),
			"tasks[1] (" + task2B1ID + "): phase_id " + other.Phases[0].ID + " is not a phase of plan " + basicID,
		},
		{
			"unknown id", "update", body(ok, `{"id": "00000000-0000-7000-8000-0000000000ff", "title": "x"}`),
			"tasks[1] (00000000-0000-7000-8000-0000000000ff): task not found",
		},
		{
			"existing id on create", "create", body(`{"phase_id": "`+phase1ID+`", "title": "new"}`, `{"id": "`+o11.ID+`", "phase_id": "`+phase1ID+`", "title": "x"}`),
			"tasks[1] (" + o11.ID + "): task " + o11.ID + " already exists",
		},
		{
			"bad status", "create", body(`{"phase_id": "` + phase1ID + `", "title": "x", "status": "done"}`),
			`tasks[0] (null): unknown status "done"`,
		},
		{
			"stale updated_at", "update", body(ok, `{"id": "`+task2B1ID+`", "updated_at": "2026-01-01T00:00:00Z", "title": "x"}`),
			"tasks[1] (" + task2B1ID + "): changed since you read it (updated_at stored ",
		},
		{"bare array", "create", `[{"phase_id": "` + phase1ID + `", "title": "x"}]`, `want a JSON object, not an array. For several tasks, wrap them: {"tasks": [...]}`},
		{"schema_version, now dropped", "delete", `{"schema_version": 1, "tasks": []}`, `unknown field "schema_version" (want tasks)`},
		{
			"delete with wrong phase", "delete", body(`{"id": "` + task12ID + `", "phase_id": "` + phase2BID + `"}`),
			"tasks[0] (" + task12ID + "): phase_id " + phase2BID + " doesn't match the stored task's " + phase1ID,
		},
	} {
		code, out, stderr := runWith(tc.body, "tasks", tc.op, "--db", db)
		if code != ExitError || out != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, want %q", tc.name, code, out, stderr, tc.want)
		}
	}
	if after := snapshot(t, db, other); after != before {
		t.Error("a refused batch changed a plan")
	}
}

// TestBulkGet.
func TestBulkGet(t *testing.T) {
	t.Parallel()
	db, other := twoPlanDB(t)
	o11 := otherTask(t, other, "1.1")
	if one := decodeTask(t, mustRun(t, "tasks", "get", "--db", db, task12ID)); one.ID != task12ID {
		t.Errorf("one ID: got %+v", one)
	}
	got := decodeTasks(t, mustRun(t, "tasks", "get", "--db", db, o11.ID, task12ID))
	if len(got) != 2 || got[0].ID != o11.ID || got[1].ID != task12ID {
		t.Errorf("two IDs from two plans, in argument order: got %+v", got)
	}
	code, out, stderr := runWith("", "tasks", "get", "--db", db, task12ID, "00000000-0000-7000-8000-0000000000ff")
	if code != ExitError || out != "" || !strings.Contains(stderr, "task not found: 00000000-0000-7000-8000-0000000000ff") {
		t.Errorf("unknown ID: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
}

// TestBulkDelete.
func TestBulkDelete(t *testing.T) {
	t.Parallel()
	db, other := twoPlanDB(t)
	before := snapshot(t, db, other)
	o11 := otherTask(t, other, "1.1")

	// Three tasks across two plans, by ID; the output restores them.
	out := mustRun(t, "tasks", "delete", "--db", db, task12ID, o11.ID, task2B1ID)
	deleted := decodeTasks(t, out)
	if len(deleted) != 3 || deleted[0].ID != task12ID || deleted[1].ID != o11.ID || deleted[2].ID != task2B1ID {
		t.Errorf("printed %+v", deleted)
	}
	if got := taskSlugs(t, mustRun(t, "tasks", "list", basicID, "--db", db)); got != "1.1 2B.1B" {
		t.Errorf("basic after delete: %q", got)
	}
	mustRunIn(t, out, "tasks", "create", "--db", db)
	if after := snapshot(t, db, other); unlinked(t, after) != unlinked(t, before) {
		t.Errorf("restore from delete output differs:\n%s", after)
	}

	// list | delete deletes exactly the listed tasks.
	listed := mustRun(t, "tasks", "list", basicID, "--db", db, "--phase", phase1ID)
	if got := decodeTasks(t, mustRunIn(t, listed, "tasks", "delete", "--db", db)); len(got) != 2 {
		t.Errorf("list | delete: deleted %d tasks, want 2", len(got))
	}
	if got := taskSlugs(t, mustRun(t, "tasks", "list", basicID, "--db", db)); got != "2B.1 2B.1B" {
		t.Errorf("after list | delete: %q", got)
	}

	// A mismatched plan_id deletes nothing.
	before = snapshot(t, db, other)
	bad := body(`{"id": "`+task2B1ID+`"}`, `{"id": "`+o11.ID+`", "plan_id": "`+basicID+`"}`)
	if code, _, stderr := runWith(bad, "tasks", "delete", "--db", db); code != ExitError ||
		!strings.Contains(stderr, "tasks[1] ("+o11.ID+"): plan_id "+basicID+" doesn't match") {
		t.Errorf("mismatched plan_id: exit %d, stderr %q", code, stderr)
	}
	if after := snapshot(t, db, other); after != before {
		t.Error("a refused delete removed tasks")
	}

	// An empty list does nothing; a repeated ID is an error.
	if got := decodeTasks(t, mustRunIn(t, body(), "tasks", "delete", "--db", db)); len(got) != 0 {
		t.Errorf("empty body deleted %+v", got)
	}
	if code, _, stderr := runWith("", "tasks", "delete", "--db", db, task2B1ID, task2B1ID); code != ExitError ||
		!strings.Contains(stderr, "given twice") {
		t.Errorf("repeated ID: exit %d, stderr %q", code, stderr)
	}
}

// TestBulkUpdate.
func TestBulkUpdate(t *testing.T) {
	t.Parallel()
	db, other := twoPlanDB(t)
	o11 := otherTask(t, other, "1.1")
	upd := body(
		`{"id": "`+task12ID+`", "status": "completed"}`,
		`{"id": "`+o11.ID+`", "priority": "low", "comments": "moved"}`,
		`{"id": "`+task2B1ID+`", "title": "Retitled"}`,
	)
	got := decodeTasks(t, mustRunIn(t, upd, "tasks", "update", "--db", db))
	if len(got) != 3 || got[0].Status != plan.StatusCompleted || got[1].Priority != plan.PriorityLow ||
		got[1].Comments == nil || *got[1].Comments != "moved" || got[2].Title != "Retitled" {
		t.Errorf("printed %+v", got)
	}

	// A bad status in the last item leaves all three unchanged.
	before := snapshot(t, db, other)
	bad := body(
		`{"id": "`+task12ID+`", "status": "todo"}`,
		`{"id": "`+o11.ID+`", "priority": "high"}`,
		`{"id": "`+task2B1ID+`", "status": "finished"}`,
	)
	if code, _, stderr := runWith(bad, "tasks", "update", "--db", db); code != ExitError || !strings.Contains(stderr, "tasks[2]") {
		t.Errorf("bad last item: exit %d, stderr %q", code, stderr)
	}
	if after := snapshot(t, db, other); after != before {
		t.Error("a refused update changed a plan")
	}

	// Swap two tasks' slugs in one body.
	swap := body(`{"id": "`+task12ID+`", "slug": "1.1"}`, `{"id": "00000000-0000-7000-8000-000000000003", "slug": "1.2"}`)
	got = decodeTasks(t, mustRunIn(t, swap, "tasks", "update", "--db", db))
	if got[0].Slug != "1.1" || got[1].Slug != "1.2" {
		t.Errorf("swap: %+v", got)
	}

	// Two items taking one slug: the second is blamed.
	clash := body(`{"id": "`+task12ID+`", "slug": "1.5"}`, `{"id": "00000000-0000-7000-8000-000000000003", "slug": "1.5"}`)
	if code, _, stderr := runWith(clash, "tasks", "update", "--db", db); code != ExitError ||
		!strings.Contains(stderr, "tasks[1] (00000000-0000-7000-8000-000000000003): slug 1.5 is taken by task "+task12ID) {
		t.Errorf("slug clash: exit %d, stderr %q", code, stderr)
	}

	// A body takes no <task-id>.
	if code, _, _ := runWith("", "tasks", "update", "--db", db, task12ID, upd); code != ExitUsage {
		t.Errorf("body with a task ID: exit %d", code)
	}
}

// TestBulkCreate.
func TestBulkCreate(t *testing.T) {
	t.Parallel()
	db, other := twoPlanDB(t)
	o11 := otherTask(t, other, "1.1")
	n := 0
	ids := func() string { n++; return fmt.Sprintf("00000000-0000-7000-8000-0000000001%02d", n) }
	in := body(
		`{"phase_id": "`+phase1ID+`", "title": "First"}`,
		`{"phase_id": "`+phase1ID+`", "title": "Second", "priority": "low"}`,
		`{"phase_id": "`+other.Phases[0].ID+`", "title": "Elsewhere"}`,
	)
	code, out, stderr := runWithIDs(in, ids, "tasks", "create", "--db", db)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	got := decodeTasks(t, out)
	if len(got) != 3 || got[0].Slug != "1.3" || got[1].Slug != "1.4" || got[1].Priority != plan.PriorityLow ||
		got[2].PlanID != other.Plan.ID || got[0].ID != "00000000-0000-7000-8000-000000000101" {
		t.Errorf("printed %+v", got)
	}

	// An item with an existing id: nothing is created.
	before := snapshot(t, db, other)
	bad := body(`{"phase_id": "`+phase1ID+`", "title": "New"}`, `{"id": "`+o11.ID+`", "phase_id": "`+phase1ID+`", "title": "Dup"}`)
	if code, _, stderr := runWith(bad, "tasks", "create", "--db", db); code != ExitError || !strings.Contains(stderr, "already exists") {
		t.Errorf("existing id: exit %d, stderr %q", code, stderr)
	}
	if after := snapshot(t, db, other); after != before {
		t.Error("a refused create added tasks")
	}

	// Restore: delete every task of basic, give the output back, and the plan is reproduced.
	want := mustRun(t, "plans", "get", "--json", basicID, "--db", db)
	all := mustRun(t, "tasks", "list", basicID, "--db", db)
	mustRunIn(t, mustRunIn(t, all, "tasks", "delete", "--db", db), "tasks", "create", "--db", db)
	if got := mustRun(t, "plans", "get", "--json", basicID, "--db", db); unlinked(t, got) != unlinked(t, want) {
		t.Errorf("after restore:\n%s", got)
	}
}

// TestBulkPlansDelete.
func TestBulkPlansDelete(t *testing.T) {
	t.Parallel()
	db, other := twoPlanDB(t)
	basic := mustRun(t, "plans", "get", "--json", basicID, "--db", db)
	second := mustRun(t, "plans", "get", "--json", other.Plan.ID, "--db", db)

	// An unknown ID deletes nothing.
	const unknown = "00000000-0000-7000-8000-0000000000ff"
	code, out, stderr := runWith("", "plans", "delete", "--db", db, basicID, unknown)
	if code != ExitError || out != "" || strings.TrimSpace(stderr) != "gad: plan not found: "+unknown {
		t.Errorf("unknown ID: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
	if code, _, stderr := runWith("", "plans", "delete", "--db", db, basicID, basicID); code != ExitError ||
		!strings.Contains(stderr, "given twice") {
		t.Errorf("repeated ID: exit %d, stderr %q", code, stderr)
	}
	if got := mustRun(t, "plans", "get", "--json", basicID, "--db", db); got != basic {
		t.Error("a refused delete changed basic")
	}

	// Two plans: both documents, in argument order, one stderr line each; each restores.
	code, out, stderr = runWith("", "plans", "delete", "--db", db, other.Plan.ID, basicID)
	if code != ExitOK || out != second+basic {
		t.Fatalf("exit %d, stderr %q, stdout:\n%s", code, stderr, out)
	}
	if lines := strings.Split(strings.TrimSpace(stderr), "\n"); len(lines) != 2 ||
		!strings.HasPrefix(lines[0], "deleted other (") || !strings.HasPrefix(lines[1], "deleted basic (") {
		t.Errorf("stderr %q", stderr)
	}
	if got := mustRun(t, "plans", "list", "--db", db); strings.Contains(got, `"id"`) {
		t.Errorf("plans left: %s", got)
	}
	mustRunIn(t, basic, "plans", "create", "--db", db)
	mustRunIn(t, second, "plans", "create", "--db", db)
	if got := mustRun(t, "plans", "get", "--json", basicID, "--db", db); got != basic {
		t.Error("restored basic differs")
	}
}

// TestDryRun: with --dry-run each command prints what a real run prints, says
// so on stderr, and saves nothing; errors still fail.
func TestDryRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		stdin func(other plan.Document) string
		args  func(other plan.Document) []string
	}{
		{
			"tasks create",
			func(plan.Document) string { return body(`{"phase_id": "` + phase1ID + `", "title": "New"}`) },
			func(plan.Document) []string { return []string{"tasks", "create"} },
		},
		{
			"tasks update",
			func(o plan.Document) string {
				return body(`{"id": "`+task12ID+`", "status": "completed"}`, `{"id": "`+o.Tasks[0].ID+`", "slug": "1.9"}`)
			},
			func(plan.Document) []string { return []string{"tasks", "update"} },
		},
		{
			"tasks update single",
			func(plan.Document) string { return `{"title": "Dry"}` },
			func(plan.Document) []string { return []string{"tasks", "update", task12ID} },
		},
		{
			"tasks delete",
			func(plan.Document) string { return "" },
			func(o plan.Document) []string { return []string{"tasks", "delete", task12ID, o.Tasks[0].ID} },
		},
		{
			"plans delete",
			func(plan.Document) string { return "" },
			func(o plan.Document) []string { return []string{"plans", "delete", basicID, o.Plan.ID} },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, other := twoPlanDB(t)
			before := snapshot(t, db, other)
			stdin, args := tc.stdin(other), append(tc.args(other), "--db", db)
			ids := func() func() string {
				n := 0
				return func() string { n++; return fmt.Sprintf("00000000-0000-7000-8000-0000000002%02d", n) }
			}
			code, dry, stderr := runWithIDs(stdin, ids(), append(args, "--dry-run")...)
			if code != ExitOK || !strings.HasSuffix(stderr, "dry run: nothing saved\n") {
				t.Errorf("exit %d, stderr %q", code, stderr)
			}
			if after := snapshot(t, db, other); after != before {
				t.Fatal("--dry-run changed a plan")
			}
			code, real, stderr := runWithIDs(stdin, ids(), args...)
			// The two runs write at different times; everything else must match.
			if code != ExitOK || noStamps(real) != noStamps(dry) {
				t.Errorf("real run (exit %d, %s) printed\n%s\nbut --dry-run printed\n%s", code, stderr, real, dry)
			}
		})
	}

	// An error still fails, with nothing on stdout.
	db, _ := twoPlanDB(t)
	code, out, _ := runWith(body(`{"id": "`+task12ID+`", "status": "nope"}`), "tasks", "update", "--db", db, "--dry-run")
	if code != ExitError || out != "" {
		t.Errorf("bad item: exit %d, stdout %q", code, out)
	}
}

// TestBulkConcurrent: concurrent bulk creates and updates on one plan, each with its
// own store as separate processes would have, all apply; none undoes another.
func TestBulkConcurrent(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	const n = 6
	var wg sync.WaitGroup
	outs := make(chan string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			in := body(
				fmt.Sprintf(`{"phase_id": "%s", "title": "batch %d a"}`, phase1ID, i),
				fmt.Sprintf(`{"phase_id": "%s", "title": "batch %d b"}`, phase2BID, i),
			)
			args := []string{"tasks", "create", "--db", db}
			if i%2 == 1 {
				// Odd batches also touch the existing tasks, interleaving with the creates.
				in = body(fmt.Sprintf(`{"id": "%s", "comments": "update %d"}`, task12ID, i),
					fmt.Sprintf(`{"id": "%s", "comments": "update %d"}`, task2B1ID, i))
				args[1] = "update"
			}
			code, out, stderr := runWithIDs(in, plan.NewID, args...)
			if code != ExitOK {
				t.Errorf("batch %d: exit %d: %s", i, code, stderr)
			}
			outs <- out
		}()
	}
	wg.Wait()
	close(outs)
	for out := range outs {
		decodeTasks(t, out)
	}
	slugs := strings.Fields(taskSlugs(t, mustRun(t, "tasks", "list", basicID, "--db", db)))
	if want := 4 + 2*(n/2); len(slugs) != want {
		t.Errorf("tasks: got %d %v, want %d", len(slugs), slugs, want)
	}
	seen := map[string]bool{}
	for _, s := range slugs {
		if seen[s] {
			t.Errorf("slug %s twice", s)
		}
		seen[s] = true
	}
	// The two updated tasks carry one batch's comments, both from the same batch: the last to commit.
	got := decodeTasks(t, mustRun(t, "tasks", "get", "--db", db, task12ID, task2B1ID))
	if got[0].Comments == nil || got[1].Comments == nil || *got[0].Comments != *got[1].Comments {
		t.Errorf("updated tasks' comments come from different batches: %v, %v", got[0].Comments, got[1].Comments)
	}
}

// TestStaleWriteCheck: an item's updated_at must still be the stored one.
func TestStaleWriteCheck(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	fetched := decodeTasks(t, mustRun(t, "tasks", "get", "--db", db, task12ID, task2B1ID))
	if fetched[0].CreatedAt == "" || fetched[0].UpdatedAt == "" {
		t.Fatalf("no timestamps in output: %+v", fetched[0])
	}
	edit := func(f []plan.StoredTask, title string) string {
		items := make([]string, len(f))
		for i, tk := range f {
			items[i] = fmt.Sprintf(`{"id": %q, "updated_at": %q, "title": %q}`, tk.ID, tk.UpdatedAt, title)
		}
		return body(items...)
	}

	// Matching updated_at: applies, and updated_at moves on.
	got := decodeTasks(t, mustRunIn(t, edit(fetched, "First"), "tasks", "update", "--db", db))
	if got[0].Title != "First" || got[0].UpdatedAt == fetched[0].UpdatedAt || got[0].CreatedAt != fetched[0].CreatedAt {
		t.Errorf("after update: %+v (fetched %+v)", got[0], fetched[0])
	}

	// The same body again is now stale (written within the same second, too): nothing changes.
	before := mustRun(t, "plans", "get", "--json", basicID, "--db", db)
	code, out, stderr := runWith(edit(fetched, "Second"), "tasks", "update", "--db", db)
	if code != ExitError || out != "" || !strings.Contains(stderr, "tasks[0] ("+task12ID+"): changed since you read it") {
		t.Errorf("stale update: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
	if mustRun(t, "plans", "get", "--json", basicID, "--db", db) != before {
		t.Error("a stale update changed the plan")
	}

	// A stale delete fails too; a fresh one works. `tasks get` output with its timestamps is a
	// valid single update.
	stale := body(fmt.Sprintf(`{"id": %q, "updated_at": %q}`, task12ID, fetched[0].UpdatedAt))
	if code, _, stderr := runWith(stale, "tasks", "delete", "--db", db); code != ExitError || !strings.Contains(stderr, "changed since you read it") {
		t.Errorf("stale delete: exit %d, stderr %q", code, stderr)
	}
	current := mustRun(t, "tasks", "get", "--db", db, task12ID)
	mustRunIn(t, current, "tasks", "update", task12ID, "--db", db)
	mustRunIn(t, body(strings.TrimSuffix(strings.SplitN(current, `"task": `, 2)[1], "}\n")), "tasks", "delete", "--db", db)

	// Without updated_at there's no check.
	mustRunIn(t, body(fmt.Sprintf(`{"id": %q, "title": "Unchecked"}`, task2B1ID)), "tasks", "update", "--db", db)
}

// TestSameMessageSingleAndBulk: each mistake gives the same error as a single
// object and as the one item of a bulk body (both inline, so even the input name matches), and
// the error names the item's index and id, or null.
func TestSameMessageSingleAndBulk(t *testing.T) {
	t.Parallel()
	db, other := twoPlanDB(t)
	stale := `"updated_at": "2026-01-01T00:00:00Z"`
	create := []struct{ fields, want string }{
		{`"phase_id": "` + phase1ID + `", "title": "x", "owner": "me"`, `tasks[0] (null): unknown field "owner"`},
		{`"phase_id": "` + phase1ID + `", "title": "x", "status": "done"`, `tasks[0] (null): unknown status "done"`},
		{`"phase_id": "` + phase1ID + `", "title": "x", "priority": "urgent"`, `tasks[0] (null): unknown priority "urgent"`},
		{`"phase_id": "` + phase1ID + `", "title": ""`, `tasks[0] (null): title is empty`},
		{`"phase_id": "` + phase1ID + `", "title": "x", "slug": "bad"`, `tasks[0] (null): slug "bad" doesn't look like 1.1`},
		{`"phase_id": "` + phase1ID + `", "title": "x", "slug": "1.2"`, `tasks[0] (null): slug 1.2 is taken by task ` + task12ID},
		{`"phase_id": "` + phase1ID + `", "title": "x", "comments": 3`, `tasks[0] (null): comments: want a string or null`},
		{`"id": "x", "phase_id": "` + phase1ID + `", "title": "x"`, `tasks[0] (x): id "x" isn't a lowercase UUIDv7`},
		{`"plan_id": "` + other.Plan.ID + `", "phase_id": "` + phase1ID + `", "title": "x"`, `tasks[0] (null): plan_id ` + other.Plan.ID + ` doesn't match`},
		{`"title": "x"`, `tasks[0] (null): phase_id and title are required`},
		{`"phase_id": "` + phase1ID + `", "title": "x", "created_at": "yesterday"`, `tasks[0] (null): doesn't match schema/tasks-create.v1.json: created_at: `},
	}
	for _, tc := range create {
		single := runErr(t, "", "tasks", "create", "--db", db, `{`+tc.fields+`}`)
		bulk := runErr(t, "", "tasks", "create", "--db", db, body(`{`+tc.fields+`}`))
		if single != bulk || !strings.Contains(single, "gad: <argument>: "+tc.want) {
			t.Errorf("create {%s}:\n  single: %s\n  bulk:   %s\n  want:   %s", tc.fields, single, bulk, tc.want)
		}
	}
	update := []struct{ fields, want string }{
		{`"owner": "me"`, `unknown field "owner"`},
		{`"status": "done"`, `unknown status "done"`},
		{`"slug": "1.1"`, `slug 1.1 is taken by task 00000000-0000-7000-8000-000000000003`},
		{`"phase_id": "` + other.Phases[0].ID + `"`, `phase_id ` + other.Phases[0].ID + ` is not a phase of plan ` + basicID},
		{`"plan_id": "` + other.Plan.ID + `"`, `plan_id can't be updated`},
		{`"created_at": "2026-01-01T00:00:00Z"`, `created_at can't be updated`},
		{stale, `changed since you read it`},
		{`"title": null`, `title: want a string`},
	}
	for _, tc := range update {
		single := runErr(t, "", "tasks", "update", task12ID, "--db", db, `{`+tc.fields+`}`)
		bulk := runErr(t, "", "tasks", "update", "--db", db, body(`{"id": "`+task12ID+`", `+tc.fields+`}`))
		want := "gad: <argument>: tasks[0] (" + task12ID + "): " + tc.want
		if single != bulk || !strings.Contains(single, want) {
			t.Errorf("update {%s}:\n  single: %s\n  bulk:   %s\n  want:   %s", tc.fields, single, bulk, want)
		}
	}
	// An unknown task, by object and by argument.
	const unknown = "00000000-0000-7000-8000-0000000000ff"
	if got := runErr(t, "", "tasks", "update", unknown, "--db", db, `{"title": "x"}`); !strings.Contains(got,
		"gad: <argument>: tasks[0] ("+unknown+"): task not found: "+unknown) {
		t.Errorf("unknown id in an object: %s", got)
	}
	if got := runErr(t, "", "tasks", "delete", unknown, "--db", db); got != "gad: task not found: "+unknown {
		t.Errorf("unknown id as an argument: %s", got)
	}
}

// runErr runs a command that must fail with exit 1 and nothing on stdout, and returns stderr.
func runErr(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	code, out, stderr := runWith(stdin, args...)
	if code != ExitError || out != "" {
		t.Errorf("gad %v: exit %d, stdout %q", args, code, out)
	}
	return strings.TrimSpace(stderr)
}

// TestNonObjectInput: an array, or any other non-object, gets a plain message
// saying what was wanted, never a Go type name.
func TestNonObjectInput(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	wrap := `want a JSON object, not an array. For several tasks, wrap them: {"tasks": [...]}`
	for _, tc := range []struct {
		args  []string
		stdin string
		want  string
	}{
		{[]string{"tasks", "create"}, `[{"title": "x"}]`, "gad: <stdin>: " + wrap},
		{[]string{"tasks", "update"}, `[]`, "gad: <stdin>: " + wrap},
		{[]string{"tasks", "delete"}, ` [{"id": "` + task12ID + `"}]`, "gad: <stdin>: " + wrap},
		{[]string{"tasks", "update", task12ID}, `"done"`, "gad: <stdin>: want a JSON object, not a string"},
		{[]string{"tasks", "create"}, `{"tasks": [[1]]}`, "gad: <stdin>: tasks[0] (null): want a JSON object, not an array"},
		{[]string{"plans", "create"}, `[]`, "gad: <stdin>: want a JSON object (a plan document, or {\"title\": …}), not an array"},
		{[]string{"plans", "update", basicID}, `[]`, "gad: <stdin>: want a JSON object, not an array (a plan document, or plan header fields)"},
	} {
		if got := runErr(t, tc.stdin, append(tc.args, "--db", db)...); got != tc.want {
			t.Errorf("%v %s:\n  got  %s\n  want %s", tc.args, tc.stdin, got, tc.want)
		}
	}
}
