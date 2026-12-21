package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/plan"
)

func nextOf(t *testing.T, out string) plan.NextTask {
	t.Helper()
	checkSchema(t, "next.v1.json", out)
	var n plan.NextTask
	if err := json.Unmarshal([]byte(out), &n); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return n
}

func nextSlug(n plan.NextTask) string {
	if n.Task == nil {
		return "<none>"
	}
	return n.Task.Slug
}

func TestTasksNext(t *testing.T) {
	t.Parallel()
	db := storedDB(t)

	// basic: 1.1 ✅, 1.2 ⌛ Medium, 2B.1 ⬜ Low, 2B.1B ⏩. In progress comes first.
	if n := nextOf(t, mustRun(t, "tasks", "next", basicID, "--db", db)); nextSlug(n) != "1.2" || len(n.Skipped) != 0 {
		t.Fatalf("next: %+v", n)
	}

	// A blocker on 1.2: it's passed over, listed with its blocker; then ⬜ by priority, not order.
	b := blockerOf(t, mustRun(t, "blockers", "create", `{"holds": ["`+task12ID+`"], "kind": "user_action", "title": "approve"}`, "--db", db))
	mustRun(t, "tasks", "create", `{"phase_id": "`+phase2BID+`", "title": "Urgent", "priority": "high"}`, "--db", db)
	n := nextOf(t, mustRun(t, "tasks", "next", basicID, "--db", db))
	if nextSlug(n) != "2B.2" || len(n.Skipped) != 1 || n.Skipped[0].Task.Slug != "1.2" || n.Skipped[0].Reason != "blocked" ||
		len(n.Skipped[0].Blockers) != 1 || n.Skipped[0].Blockers[0].ID != b.ID {
		t.Fatalf("next: %+v", n)
	}

	// Paused tasks are passed over too; with nothing ready, task is null.
	for _, id := range []string{task2B1ID, taskID(planOf(t, db), "2B.2")} {
		mustRun(t, "tasks", "update", id, `{"status": "paused"}`, "--db", db)
	}
	n = nextOf(t, mustRun(t, "tasks", "next", basicID, "--db", db))
	if n.Task != nil || len(n.Skipped) != 3 || n.Skipped[1].Reason != "paused" {
		t.Fatalf("next: %+v", n)
	}

	// tasks next brings statuses up to date: a 🚫 forced past a resolved blocker unblocks.
	mustRun(t, "blockers", "update", b.ID, `{"outcome": "approved", "review": "Checked."}`, "--db", db)
	mustRun(t, "tasks", "update", task12ID, `{"status": "blocked"}`, "--force", "--db", db)
	code, out, stderr := runWithIDs("", plan.NewID, "tasks", "next", basicID, "--db", db)
	if code != ExitOK || !strings.Contains(stderr, "basic:1.2: 🚫 → ⌛: its blockers have closed") || nextSlug(nextOf(t, out)) != "1.2" {
		t.Fatalf("exit %d: %s\n%s", code, out, stderr)
	}

	// A blocker satisfied only because its task was skipped is flagged.
	mustRun(t, "tasks", "update", task2B1ID, `{"status": "todo"}`, "--db", db)
	mustRun(t, "blockers", "create", `{"task_id": "`+task2B1ID+`", "kind": "task", "blocking_task_id": "00000000-0000-7000-8000-000000000007"}`, "--db", db)
	_, _, stderr = runWithIDs("", plan.NewID, "tasks", "next", basicID, "--db", db)
	if !strings.Contains(stderr, "basic 2B.1: task_2B.1_2B.1B waits on 2B.1B, which was skipped (⏩)") {
		t.Errorf("stderr: %s", stderr)
	}
}

func planOf(t *testing.T, db string) plan.Document {
	t.Helper()
	var d plan.Document
	if err := json.Unmarshal([]byte(mustRun(t, "plans", "get", "--json", basicID, "--db", db)), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestTasksListBlockedReady(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	mustRun(t, "blockers", "create", `{"holds": ["`+task12ID+`"], "kind": "user_action", "title": "approve"}`, "--db", db)
	slugs := func(out string) string {
		var l plan.TaskList
		if err := json.Unmarshal([]byte(out), &l); err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, x := range l.Tasks {
			s = append(s, x.Slug)
		}
		return strings.Join(s, ",")
	}
	if got := slugs(mustRun(t, "tasks", "list", basicID, "--blocked", "--db", db)); got != "1.2" {
		t.Errorf("--blocked: %s", got)
	}
	if got := slugs(mustRun(t, "tasks", "list", basicID, "--ready", "--db", db)); got != "2B.1" {
		t.Errorf("--ready: %s", got)
	}
	if code, _, _ := runWith("", "tasks", "list", basicID, "--ready", "--status", "todo", "--db", db); code != ExitUsage {
		t.Errorf("--ready with --status: exit %d", code)
	}
}

// tasks next prints the picked task's Task Breakdown fields, and leaves them out of the tasks it
// passed over.
func TestTasksNextFields(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	// basic: 1.2 ⌛ is next. Give it and 2B.1 fields, then block 1.2 so 2B.1 is picked.
	mustRun(t, "tasks", "update", task12ID, `{"design": "Two.", "verification": "Check two."}`, "--db", db)
	n := nextOf(t, mustRun(t, "tasks", "next", basicID, "--db", db))
	if nextSlug(n) != "1.2" || n.Task.Design == nil || *n.Task.Design != "Two." || *n.Task.Verification != "Check two." {
		t.Fatalf("next: %+v", n.Task)
	}
	mustRun(t, "tasks", "update", task2B1ID, `{"verification": "Check 2B.1."}`, "--db", db)
	mustRun(t, "blockers", "create", `{"holds": ["`+task12ID+`"], "kind": "user_action", "title": "approve"}`, "--db", db)
	out := mustRun(t, "tasks", "next", basicID, "--db", db)
	n = nextOf(t, out)
	if nextSlug(n) != "2B.1" || n.Task.Verification == nil || *n.Task.Verification != "Check 2B.1." || n.Task.Design != nil {
		t.Fatalf("next: %+v", n.Task)
	}
	if len(n.Skipped) != 1 || n.Skipped[0].Task.Slug != "1.2" || n.Skipped[0].Task.HasFields() {
		t.Errorf("skipped: %+v", n.Skipped)
	}
	if strings.Contains(out, "Check two.") {
		t.Errorf("a skipped task's fields are printed:\n%s", out)
	}
}

// tasks next --dry-run reports the status moves and the pick, and saves neither.
func TestTasksNextDryRun(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	b := blockerOf(t, mustRun(t, "blockers", "create", `{"holds": ["`+task12ID+`"], "kind": "user_action", "title": "approve"}`, "--db", db))
	// Resolve it behind gad's back, so 1.2 stays 🚫 until a write or tasks next unblocks it.
	mustRun(t, "blockers", "update", b.ID, `{"outcome": "approved", "review": "Checked."}`, "--db", db)
	mustRun(t, "tasks", "update", task12ID, `{"status": "blocked"}`, "--force", "--db", db)
	code, out, stderr := runWithIDs("", plan.NewID, "tasks", "next", basicID, "--dry-run", "--db", db)
	if code != ExitOK || !strings.Contains(stderr, "🚫 → ⌛") || !strings.Contains(stderr, "dry run: nothing saved") || nextSlug(nextOf(t, out)) != "1.2" {
		t.Fatalf("exit %d: %s\n%s", code, out, stderr)
	}
	if got := decodeTask(t, mustRun(t, "tasks", "get", task12ID, "--db", db)).Status; got != plan.StatusBlocked {
		t.Errorf("dry run saved the unblock: %s", got)
	}
}

// TestAcrossPlans covers `tasks list` and `tasks next` with no <plan-id>: active plans only by default, --plan-status to widen, one pick per plan,
// plans with nothing to report left out, and list output that pipes into `tasks update`.
func TestAcrossPlans(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := filepath.Join(dir, "gad.db")
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	// Five copies of basic.md (1.1 ✅, 1.2 ⌛, 2B.1 ⬜, 2B.1B ⏩), each with its own IDs.
	ids := map[string]map[string]string{} // plan slug -> task slug -> task ID
	planID := map[string]string{}
	for i, name := range []string{"a-working", "b-todo-only", "c-done", "d-completed", "e-paused"} {
		file := filepath.Join(dir, name+".md")
		if err := os.WriteFile(file, src, 0o644); err != nil {
			t.Fatal(err)
		}
		n := 0x100 * (i + 1)
		_, conv, _ := runWithIDs("", func() string { n++; return "00000000-0000-7000-8000-" + strings.Repeat("0", 9) + hex3(n) }, "plans", "convert", file)
		mustRunIn(t, conv, "plans", "create", "--db", db)
		var l plan.TaskList
		if err := json.Unmarshal([]byte(mustRun(t, "tasks", "list", name, "--db", db)), &l); err != nil {
			t.Fatal(err)
		}
		ids[name] = map[string]string{}
		for _, tk := range l.Tasks {
			ids[name][tk.Slug], planID[name] = tk.ID, tk.PlanID
		}
	}
	set := func(name, slug, status string) {
		mustRun(t, "tasks", "update", ids[name][slug], `{"status": "`+status+`"}`, "--db", db)
	}
	set("b-todo-only", "1.2", "completed")
	set("c-done", "1.2", "completed")
	set("c-done", "2B.1", "completed")
	mustRun(t, "plans", "update", planID["d-completed"], `{"status": "completed"}`, "--db", db)
	mustRun(t, "plans", "update", planID["e-paused"], `{"status": "paused"}`, "--db", db) // with 1.2 in progress

	slugs := func(out string) string {
		var l plan.TaskList
		if err := json.Unmarshal([]byte(out), &l); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		var s []string
		for _, tk := range l.Tasks {
			s = append(s, tk.PlanID[len(tk.PlanID)-3:]+":"+tk.Slug)
		}
		return strings.Join(s, " ")
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--status", "in_progress"}, "101:1.2"},
		{[]string{"--status", "in_progress", "--plan-status", "all"}, "101:1.2 401:1.2 501:1.2"},
		{[]string{"--status", "in_progress", "--plan-status", "paused"}, "501:1.2"},
		{[]string{"--status", "in_progress", "--plan-status", "completed"}, "401:1.2"},
		{[]string{"--ready"}, "101:1.2 101:2B.1 201:2B.1"},
	} {
		out := mustRun(t, append([]string{"tasks", "list", "--db", db}, tc.args...)...)
		if got := slugs(out); got != tc.want {
			t.Errorf("tasks list %v = %s, want %s", tc.args, got, tc.want)
		}
		checkSchema(t, "tasks.v1.json", out)
	}
	// The output goes back in: a dry-run update of every listed task passes.
	all := mustRun(t, "tasks", "list", "--db", db)
	if code, _, stderr := runWith(all, "tasks", "update", "--dry-run", "--db", db); code != ExitOK {
		t.Errorf("tasks list piped to tasks update --dry-run: exit %d: %s", code, stderr)
	}
	for _, bad := range [][]string{
		{"tasks", "list", "--phase", "00000000-0000-7000-8000-000000000102"},
		{"tasks", "list", "a-working", "--plan-status", "all"},
		{"tasks", "list", "--plan-status", "done"},
		{"tasks", "list", "a-working", "b-todo-only"},
		{"tasks", "next", "--plan-status", "done"},
		{"tasks", "next", "a-working", "--plan-status", "all"},
	} {
		if code, _, _ := runWith("", append(bad, "--db", db)...); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", bad, code, ExitUsage)
		}
	}

	out := mustRun(t, "tasks", "next", "--db", db)
	checkSchema(t, "next-all.v1.json", out)
	var next plan.NextAll
	if err := json.Unmarshal([]byte(out), &next); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range next.Plans {
		pick := "none"
		if p.Task != nil {
			pick = p.Task.Slug
		}
		got = append(got, p.Slug+":"+pick)
	}
	if want := "a-working:1.2 b-todo-only:2B.1"; strings.Join(got, " ") != want {
		t.Errorf("tasks next = %v, want %s (c-done has nothing; d-completed and e-paused aren't active)", got, want)
	}
	if out := mustRun(t, "tasks", "next", "--plan-status", "completed", "--db", db); !strings.Contains(out, `"slug": "d-completed"`) {
		t.Errorf("--plan-status completed: %s", out)
	}
	// A paused plan's tasks don't start, so even asked for, it has no pick.
	if out := mustRun(t, "tasks", "next", "--plan-status", "paused", "--dry-run", "--db", db); strings.Contains(out, `"slug": "e-paused"`) || strings.Contains(out, `"slug": "a-working"`) {
		t.Errorf("--plan-status paused: %s", out)
	}
	// No database: empty results, and no database created.
	none := filepath.Join(dir, "none.db")
	if out := mustRun(t, "tasks", "next", "--db", none); strings.TrimSpace(out) != `{
  "plans": []
}` {
		t.Errorf("no database: %s", out)
	}
	if out := mustRun(t, "tasks", "list", "--db", none); !strings.Contains(out, `"tasks": []`) {
		t.Errorf("no database: %s", out)
	}
	if _, err := os.Stat(none); !os.IsNotExist(err) {
		t.Errorf("a database was created at %s", none)
	}
}
