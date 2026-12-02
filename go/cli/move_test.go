package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/plan"
)

// basicPair stores two copies of testdata/plans/basic.md (1.1 ✅, 1.2 ⌛, 2B.1 ⬜, 2B.1B ⏩),
// named pa and pb, each with its own IDs.
func basicPair(t *testing.T) string { return basicCopies(t, "pa", "pb") }

// basicCopies stores a copy of testdata/plans/basic.md under each name, each with its own IDs.
func basicCopies(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	db := filepath.Join(dir, "gad.db")
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		file := filepath.Join(dir, name+".md")
		if err := os.WriteFile(file, src, 0o644); err != nil {
			t.Fatal(err)
		}
		_, conv, _ := runWithIDs("", plan.NewID, "plans", "convert", file)
		mustRunIn(t, conv, "plans", "create", "--db", db)
	}
	return db
}

func TestTasksMove(t *testing.T) {
	db := basicPair(t)
	fields := `{"design": "D", "relevant_files": "F", "unknowns": "U", "verification": "V", "priority": "high"}`
	mustRun(t, "tasks", "update", "pa:2B.1", fields, "--db", db)

	code, out, stderr := runWithIDs("", plan.NewID, "tasks", "move", "pa:2B.1", `{"phase_id": "pb:1"}`, "--db", db)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(stderr, "moved pa:2B.1 to pb:1.3") {
		t.Errorf("stderr: %s", stderr)
	}
	checkSchema(t, "tasks.v1.json", out)
	var l plan.TaskList
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatal(err)
	}
	if len(l.Tasks) != 2 {
		t.Fatalf("want the original and the copy: %s", out)
	}
	orig, cp := l.Tasks[0], l.Tasks[1]
	if orig.Slug != "2B.1" || orig.Status != plan.StatusSkipped || orig.Comments == nil || *orig.Comments != "Cell with an escaped pipe" {
		t.Errorf("original: %+v", orig.Task)
	}
	if cp.Slug != "1.3" || cp.PlanID == orig.PlanID || cp.Title != orig.Title || cp.Status != plan.StatusTodo ||
		cp.Priority != plan.PriorityHigh || cp.Comments == nil || *cp.Comments != "Moved from pa:2B.1" {
		t.Errorf("copy: %+v", cp.Task)
	}
	for i, f := range cp.Fields() {
		if f == nil || *f != []string{"D", "F", "U", "V"}[i] {
			t.Errorf("copy's %s = %v", plan.FieldNames[i], f)
		}
	}

	// The replaced_by link, from the original to the copy.
	var links plan.LinkList
	if err := json.Unmarshal([]byte(mustRun(t, "links", "list", "pa", "--kind", "replaced_by", "--db", db)), &links); err != nil {
		t.Fatal(err)
	}
	if len(links.Links) != 1 || string(links.Links[0].FromTaskID) != orig.ID || string(links.Links[0].ToTaskID) != cp.ID ||
		links.Links[0].Slug != "replaced_by_2B.1_pb:1.3" {
		t.Errorf("links: %+v", links.Links)
	}

	// One change covers both plans.
	last := func(p string) string {
		var c ChangeList
		if err := json.Unmarshal([]byte(mustRun(t, "changes", "list", p, "--db", db)), &c); err != nil {
			t.Fatal(err)
		}
		return c.Changes[len(c.Changes)-1].ID + " " + c.Changes[len(c.Changes)-1].Command
	}
	if a, b := last("pa"), last("pb"); a != b || !strings.HasSuffix(a, " tasks move") {
		t.Errorf("last changes: pa %s, pb %s", a, b)
	}

	// The original renders "Moved to pb:1.3" once, from the link.
	md := mustRun(t, "plans", "render", "pa", "--db", db)
	if !strings.Contains(md, "| ⏩ Skipped | High | Moved to pb:1.3; Cell with an escaped pipe <!--") {
		t.Errorf("render:\n%s", md)
	}

	// Refused, changing nothing: a ✅ task, the ⏩ original, a phase of its own plan, a
	// taken slug, a slug outside the phase, no phase_id and an unknown key.
	before := mustRun(t, "plans", "get", "pb", "--db", db)
	for _, tc := range []struct{ id, body, want string }{
		{"pa:1.1", `{"phase_id": "pb:1"}`, "pa 1.1 is completed: only open work moves"},
		{"pa:2B.1", `{"phase_id": "pb:1"}`, "pa 2B.1 is skipped"},
		{"pa:1.2", `{"phase_id": "pa:2B"}`, "is in the task's own plan; to move a task within its plan: gad tasks update"},
		{"pa:1.2", `{"phase_id": "pb:1", "slug": "1.1"}`, "slug 1.1 is taken in pb"},
		{"pa:1.2", `{"phase_id": "pb:1", "slug": "2B.9"}`, "slug 2B.9 isn't in phase 1"},
		{"pa:1.2", `{}`, "phase_id is required"},
		{"pa:1.2", `{"phase_id": "pb:1", "title": "x"}`, "title"},
	} {
		code, _, stderr := runWithIDs("", plan.NewID, "tasks", "move", tc.id, tc.body, "--db", db)
		if code != ExitError || !strings.Contains(stderr, tc.want) {
			t.Errorf("move %s %s: exit %d: %s", tc.id, tc.body, code, stderr)
		}
	}
	if after := mustRun(t, "plans", "get", "pb", "--db", db); after != before {
		t.Error("a refused move changed plan pb")
	}

	// --dry-run shows the result and saves nothing; a given slug is used.
	code, out, stderr = runWithIDs("", plan.NewID, "tasks", "move", "pa:1.2", `{"phase_id": "pb:2B", "slug": "2B.7"}`, "--dry-run", "--db", db)
	if code != ExitOK || !strings.Contains(out, `"slug": "2B.7"`) || !strings.Contains(stderr, "dry run: nothing saved") {
		t.Errorf("dry run: exit %d: %s\n%s", code, out, stderr)
	}
	if after := mustRun(t, "plans", "get", "pb", "--db", db); after != before {
		t.Error("a dry run changed plan pb")
	}
}

func TestTasksMoveBlockers(t *testing.T) {
	db := basicCopies(t, "pa", "pb", "pc")
	blocker := func(body string) plan.StoredBlocker {
		return blockerOf(t, mustRun(t, "blockers", "create", body, "--db", db))
	}
	open := blocker(`{"task_id": "pa:2B.1", "kind": "user", "title": "approve it"}`)
	done := blocker(`{"task_id": "pa:2B.1", "kind": "user", "title": "old", "outcome": "done"}`)
	inSrc := blocker(`{"task_id": "pa:1.2", "kind": "task", "blocking_task_id": "pa:2B.1"}`)
	inC := blocker(`{"task_id": "pc:2B.1", "kind": "task", "blocking_task_id": "pa:2B.1"}`)

	code, out, stderr := runWithIDs("", plan.NewID, "tasks", "move", "pa:2B.1", `{"phase_id": "pb:1"}`, "--db", db)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	// No status flips on the way: pc's 2B.1 waits throughout.
	if strings.Contains(stderr, "→") || !strings.Contains(stderr, "carried 1 open blocker; repointed 2 blockers waiting on it, in pa, pc") {
		t.Errorf("stderr: %s", stderr)
	}
	var l plan.TaskList
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatal(err)
	}
	cp := l.Tasks[1]
	if cp.Status != plan.StatusBlocked {
		t.Errorf("copy: %s, want blocked (its blocker came with it)", cp.Status)
	}

	get := func(id string) plan.StoredBlocker {
		return blockerOf(t, mustRun(t, "blockers", "get", id, "--db", db))
	}
	// The original's open blocker is cleared, its cleared one untouched; the copy has the open one.
	if b := get(open.ID); b.ClearedAt == nil || b.Outcome == nil || *b.Outcome != "moved to pb:1.3" {
		t.Errorf("original's open blocker: %+v", b)
	}
	if b := get(done.ID); b.Outcome == nil || *b.Outcome != "done" {
		t.Errorf("original's cleared blocker: %+v", b)
	}
	var bl plan.BlockerList
	if err := json.Unmarshal([]byte(mustRun(t, "blockers", "list", "pb", "--db", db)), &bl); err != nil {
		t.Fatal(err)
	}
	if len(bl.Blockers) != 1 || bl.Blockers[0].TaskID != cp.ID || bl.Blockers[0].Title != "approve it" || bl.Blockers[0].ClearedAt != nil {
		t.Errorf("pb's blockers: %+v", bl.Blockers)
	}
	// Blockers waiting on the original, in its plan and in a third, wait on the copy.
	for _, b := range []plan.StoredBlocker{inSrc, inC} {
		if got := get(b.ID); string(got.BlockingTaskID) != cp.ID || got.ClearedAt != nil {
			t.Errorf("blocker %s: waits on %s, want the copy %s", got.Slug, got.BlockingTaskID, cp.ID)
		}
	}
	// tasks next on the target honors the carried blocker.
	n := nextOf(t, mustRun(t, "tasks", "next", "pb", "--db", db))
	if len(n.Skipped) == 0 || n.Skipped[len(n.Skipped)-1].Task.Slug != "1.3" {
		t.Errorf("next on pb: %+v", n)
	}
	// The change covers all three plans.
	last := func(p string) string {
		var c ChangeList
		if err := json.Unmarshal([]byte(mustRun(t, "changes", "list", p, "--db", db)), &c); err != nil {
			t.Fatal(err)
		}
		return c.Changes[len(c.Changes)-1].ID
	}
	if a, b, c := last("pa"), last("pb"), last("pc"); a != b || b != c {
		t.Errorf("last changes differ: %s %s %s", a, b, c)
	}
	// One Work Log entry each side; the target's isn't keyed to the copy.
	for _, tc := range []struct{ plan, want string }{
		{"pa", "- **2B.1 ⏩ ("},
		{"pb", "- **Moved in ("},
	} {
		md := mustRun(t, "plans", "render", tc.plan, "--db", db)
		if !strings.Contains(md, tc.want) || !strings.Contains(md, "; open blockers carried: 1, blockers repointed to pb:1.3: 2.") {
			t.Errorf("%s Work Log:\n%s", tc.plan, md)
		}
	}
	var notes plan.NoteList
	if err := json.Unmarshal([]byte(mustRun(t, "notes", "list", "pb", "--task", cp.ID, "--db", db)), &notes); err != nil {
		t.Fatal(err)
	}
	for _, x := range notes.Notes {
		if x.Kind == plan.NoteLog {
			t.Errorf("a Work Log entry is keyed to the copy: %+v", x)
		}
	}
}

func TestTasksMoveBulk(t *testing.T) {
	db := basicPair(t)
	id := func(ref string) string { return decodeTask(t, mustRun(t, "tasks", "get", ref, "--db", db)).ID }
	a12, a2B1 := id("pa:1.2"), id("pa:2B.1")
	before := mustRun(t, "plans", "get", "pb", "--db", db)

	// All or none: the second item fails, so the first isn't saved either; the error names it.
	body := `{"tasks": [{"id": "pa:2B.1", "phase_id": "pb:2B"}, {"id": "pa:1.1", "phase_id": "pb:1"}]}`
	code, _, stderr := runWithIDs(body, plan.NewID, "tasks", "move", "--db", db)
	if code != ExitError || !strings.Contains(stderr, "tasks[1] (") || !strings.Contains(stderr, "pa 1.1 is completed") {
		t.Errorf("exit %d: %s", code, stderr)
	}
	if after := mustRun(t, "plans", "get", "pb", "--db", db); after != before {
		t.Error("a failed bulk move changed plan pb")
	}

	for _, tc := range []struct {
		args []string
		body string
		code int
		want string
	}{
		{
			nil, `{"tasks": [{"id": "pa:1.2", "phase_id": "pb:1"}, {"id": "pa:1.2", "phase_id": "pb:2B"}]}`, ExitError,
			"tasks[1] (pa:1.2): id given twice",
		},
		{
			nil, `{"tasks": [{"id": "pa:1.2", "phase_id": "pb:1"}, {"id": "` + a12 + `", "phase_id": "pb:2B"}]}`, ExitError,
			"tasks[1] (" + a12 + "): this task is moved by an earlier item too",
		},
		{nil, `{"tasks": [{"phase_id": "pb:1"}]}`, ExitError, "tasks[0] (null): id is required"},
		{[]string{"pa:1.2"}, `{"tasks": []}`, ExitUsage, "takes no <task-id>"},
		{nil, `{"phase_id": "pb:1"}`, ExitUsage, "want <task-id> [json]"},
		{[]string{"pa:1.2"}, `{"id": "` + a2B1 + `", "phase_id": "pb:1"}`, ExitError, "id"},
	} {
		args := append(append([]string{"tasks", "move"}, tc.args...), "--db", db)
		code, _, stderr := runWithIDs(tc.body, plan.NewID, args...)
		if code != tc.code || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v %s: exit %d: %s", tc.args, tc.body, code, stderr)
		}
	}

	// Two tasks into one phase take its next numbers in body order; output is original, copy, ….
	body = `{"tasks": [{"id": "pa:2B.1", "phase_id": "pb:1"}, {"id": "pa:1.2", "phase_id": "pb:1"}]}`
	code, out, stderr := runWithIDs(body, plan.NewID, "tasks", "move", "--db", db)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if got := taskSlugs(t, out); got != "2B.1 1.3 1.2 1.4" {
		t.Errorf("output slugs: %s", got)
	}
	if strings.Count(stderr, "moved pa:") != 2 {
		t.Errorf("stderr: %s", stderr)
	}
}

// A Breakdown entry in free text stays with the original, and the move says so.
func TestTasksMoveFreeTextBreakdown(t *testing.T) {
	db := basicPair(t)
	mustRun(t, "notes", "create", `{"plan_id": "pa", "task_id": "2B.1", "kind": "breakdown", "title": "Task 2B.1", "body": "Just prose."}`, "--db", db)
	code, _, stderr := runWithIDs("", plan.NewID, "tasks", "move", "pa:2B.1", `{"phase_id": "pb:1"}`, "--db", db)
	if code != ExitOK || !strings.Contains(stderr, "pa:2B.1: its Task Breakdown entry is free text, which stays there") {
		t.Errorf("exit %d: %s", code, stderr)
	}
	if md := mustRun(t, "plans", "render", "pa", "--db", db); !strings.Contains(md, "Just prose.") {
		t.Error("the original lost its Breakdown entry")
	}
}

// TestTasksMoveSavedButOutputFailed: the move is saved, so stderr still names the copy, whose ID
// was in the output that couldn't be written; a dry run saved nothing and names nothing.
func TestTasksMoveSavedButOutputFailed(t *testing.T) {
	db := basicPair(t)
	code, stderr := runBroken("", "tasks", "move", "pa:2B.1", `{"phase_id": "pb:1"}`, "--db", db, "--dry-run")
	if code != ExitError || strings.Contains(stderr, "moved pa:2B.1") {
		t.Errorf("dry run: exit %d: %s", code, stderr)
	}
	code, stderr = runBroken("", "tasks", "move", "pa:2B.1", `{"phase_id": "pb:1"}`, "--db", db)
	if code != ExitSaved || !strings.Contains(stderr, "moved pa:2B.1 to pb:1.3") {
		t.Errorf("exit %d: %s", code, stderr)
	}
	mustRun(t, "tasks", "get", "pb:1.3", "--db", db)
}
