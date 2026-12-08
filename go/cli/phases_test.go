package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/plan"
)

func phaseOf(t *testing.T, out string) plan.StoredPhase {
	t.Helper()
	var d plan.PhaseDocument
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return d.Phase
}

func phasesOf(t *testing.T, out string) []plan.StoredPhase {
	t.Helper()
	var l plan.PhaseList
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return l.Phases
}

func slugsOf(phases []plan.StoredPhase) []string {
	s := make([]string, len(phases))
	for i, p := range phases {
		s[i] = p.Slug
	}
	return s
}

func TestPhasesListAndGet(t *testing.T) {
	t.Parallel()
	db := storedDB(t)

	out := mustRun(t, "phases", "list", basicID, "--db", db)
	checkSchema(t, "phases.v1.json", out)
	got := phasesOf(t, out)
	if len(got) != 2 || got[0].ID != phase1ID || got[1].ID != phase2BID || got[0].Title != "Contract" {
		t.Fatalf("list: %+v", got)
	}
	if got[0].PlanID != basicID || got[0].CreatedAt == "" || got[0].UpdatedAt == "" {
		t.Errorf("list: missing plan_id or timestamps: %+v", got[0])
	}

	// One ID prints phase.v1.json; several print a list, in argument order.
	out = mustRun(t, "phases", "get", phase2BID, "--db", db)
	checkSchema(t, "phase.v1.json", out)
	if p := phaseOf(t, out); p.Slug != "2B" || p.Title != "Inserted phase" {
		t.Errorf("get: %+v", p)
	}
	out = mustRun(t, "phases", "get", phase2BID, phase1ID, "--db", db)
	checkSchema(t, "phases.v1.json", out)
	if s := slugsOf(phasesOf(t, out)); len(s) != 2 || s[0] != "2B" || s[1] != "1" {
		t.Errorf("get two: %v", s)
	}

	// Errors.
	missing := "00000000-0000-7000-8000-0000000000ff"
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"phases", "get", missing}, "gad: phase not found: " + missing},
		{[]string{"phases", "get", "1"}, "gad: 1: want an ID or <plan-slug>:1 (the plan isn't known here)"},
		{[]string{"phases", "get", phase1ID, phase1ID}, "gad: phase " + phase1ID + " given twice"},
		{[]string{"phases", "list", missing}, "gad: plan not found: " + missing},
	} {
		args := append(c.args, "--db", db)
		if got := runErr(t, "", args...); got != c.want {
			t.Errorf("gad %v:\n got %s\nwant %s", c.args, got, c.want)
		}
	}
	for _, args := range [][]string{{"phases", "list"}, {"phases", "list", basicID, basicID}, {"phases", "get"}} {
		if code, _, _ := runWith("", append(args, "--db", db)...); code != ExitUsage {
			t.Errorf("gad %v: exit %d, want %d", args, code, ExitUsage)
		}
	}
}

// TestPhasesListOrder: the Task List's order, by label, not text: 2, 2B, 10.
func TestPhasesListOrder(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	p := "00000000-0000-7000-8000-000000000001"
	mustRunIn(t, `{"plan": {"id": "`+p+`", "slug": "o", "title": "O", "objective": null, "created_at": null},
		"phases": [
			{"id": "00000000-0000-7000-8000-000000000002", "plan_id": "`+p+`", "slug": "10", "title": "Ten"},
			{"id": "00000000-0000-7000-8000-000000000003", "plan_id": "`+p+`", "slug": "2B", "title": "Two B"},
			{"id": "00000000-0000-7000-8000-000000000004", "plan_id": "`+p+`", "slug": "2", "title": "Two"}],
		"tasks": []}`, "plans", "create", "--db", db)
	if s := slugsOf(phasesOf(t, mustRun(t, "phases", "list", p, "--db", db))); len(s) != 3 || s[0] != "2" || s[1] != "2B" || s[2] != "10" {
		t.Errorf("order: %v", s)
	}
}

func TestPhasesCreate(t *testing.T) {
	t.Parallel()
	db := storedDB(t)

	// The default label is the next whole number after the highest: 3 after 2B.
	out := mustRun(t, "phases", "create", `{"plan_id": "`+basicID+`", "title": "Verify"}`, "--db", db)
	checkSchema(t, "phase.v1.json", out)
	p3 := phaseOf(t, out)
	if p3.Slug != "3" || p3.Title != "Verify" || p3.PlanID != basicID || p3.CreatedAt == "" {
		t.Fatalf("create: %+v", p3)
	}
	// An inserted label is given explicitly, and lands in label order.
	out = mustRun(t, "phases", "create", `{"phases": [{"plan_id": "`+basicID+`", "title": "Before 2B", "slug": "2A"}]}`, "--db", db)
	checkSchema(t, "phases.v1.json", out)
	if s := slugsOf(phasesOf(t, mustRun(t, "phases", "list", basicID, "--db", db))); strings.Join(s, " ") != "1 2A 2B 3" {
		t.Errorf("order after create: %v", s)
	}

	// --dry-run saves nothing.
	mustRun(t, "phases", "create", `{"plan_id": "`+basicID+`", "title": "Dry"}`, "--dry-run", "--db", db)
	if n := len(phasesOf(t, mustRun(t, "phases", "list", basicID, "--db", db))); n != 4 {
		t.Errorf("--dry-run saved: %d phases", n)
	}

	for _, c := range []struct{ body, want string }{
		{`{"plan_id": "` + basicID + `", "title": "X", "slug": "2B"}`, "slug 2B is taken by phase " + phase2BID},
		{`{"plan_id": "` + basicID + `", "title": "X", "slug": "2.1"}`, `slug "2.1" isn't a phase label such as 3 or 2B`},
		{`{"plan_id": "` + basicID + `"}`, "plan_id and title are required"},
		{`{"plan_id": "` + basicID + `", "title": " "}`, "title is empty"},
		{`{"plan_id": "` + basicID + `", "title": "X", "status": "todo"}`, `unknown field "status"`},
		{`{"id": "` + phase1ID + `", "plan_id": "` + basicID + `", "title": "X"}`, "phase " + phase1ID + " already exists; to change it: gad phases update " + phase1ID},
	} {
		if got := runErr(t, "", "phases", "create", c.body, "--db", db); !strings.Contains(got, c.want) {
			t.Errorf("create %s:\n got %s\nwant …%s", c.body, got, c.want)
		}
	}
}

func TestPhasesUpdateRenumbers(t *testing.T) {
	t.Parallel()
	db := storedDB(t)

	// A title only.
	if p := phaseOf(t, mustRun(t, "phases", "update", phase2BID, `{"title": "Renamed"}`, "--db", db)); p.Title != "Renamed" || p.Slug != "2B" {
		t.Errorf("title: %+v", p)
	}

	// A new label renumbers the phase's tasks and the headings of notes about them, and warns.
	code, out, stderr := runWithIDs("", plan.NewID, "phases", "update", phase1ID, `{"slug": "3"}`, "--db", db)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	checkSchema(t, "phase.v1.json", out)
	if !strings.Contains(stderr, "gad: warning: basic: phase 1 is now 3: renumbered 1.1 → 3.1, 1.2 → 3.2") {
		t.Errorf("warning: %s", stderr)
	}
	tasks := decodeTasks(t, mustRun(t, "tasks", "list", basicID, "--db", db))
	slugs := map[string]string{}
	for _, tk := range tasks {
		slugs[tk.ID] = tk.Slug
	}
	if slugs[task11ID] != "3.1" || slugs[task12ID] != "3.2" || slugs["00000000-0000-7000-8000-000000000006"] != "2B.1" {
		t.Errorf("task slugs: %v", slugs)
	}
	if n := noteOf(t, mustRun(t, "notes", "get", breakdown1ID, "--db", db)); n.Title != "Task 3.1 — Write the schema" {
		t.Errorf("heading: %q", n.Title)
	}

	// Two phases swap labels in one body; each one's tasks follow.
	out = mustRun(t, "phases", "update", `{"phases": [{"id": "`+phase1ID+`", "slug": "2B"}, {"id": "`+phase2BID+`", "slug": "3"}]}`, "--db", db)
	checkSchema(t, "phases.v1.json", out)
	for _, tk := range decodeTasks(t, mustRun(t, "tasks", "list", basicID, "--db", db)) {
		slugs[tk.ID] = tk.Slug
	}
	if slugs[task11ID] != "2B.1" || slugs["00000000-0000-7000-8000-000000000006"] != "3.1" || slugs["00000000-0000-7000-8000-000000000007"] != "3.1B" {
		t.Errorf("after swap: %v", slugs)
	}
	if got := mustRun(t, "plans", "render", basicID, "--db", db); !strings.Contains(got, "| 2B.1 | Write the schema |") {
		t.Errorf("render after swap:\n%s", got)
	}

	// Errors: a stale updated_at, a changed plan_id, a taken label.
	for _, c := range []struct{ body, want string }{
		{`{"updated_at": "2020-01-01T00:00:00Z"}`, "changed since you read it"},
		{`{"plan_id": "00000000-0000-7000-8000-0000000000ff"}`, "plan_id"},
		{`{"slug": "3"}`, "slug 3 is taken by phase " + phase2BID},
	} {
		if got := runErr(t, "", "phases", "update", phase1ID, c.body, "--db", db); !strings.Contains(got, c.want) {
			t.Errorf("update %s:\n got %s\nwant …%s", c.body, got, c.want)
		}
	}
}

func TestPhasesDelete(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	empty := phaseOf(t, mustRun(t, "phases", "create", `{"plan_id": "`+basicID+`", "title": "Empty"}`, "--db", db))

	// An empty phase goes, and its output restores it.
	out := mustRun(t, "phases", "delete", empty.ID, "--db", db)
	checkSchema(t, "phase.v1.json", out)
	mustRunIn(t, out, "phases", "create", "--db", db)

	// A phase with tasks is refused, naming them; --dry-run --force shows what would go.
	want := "phase 1 has tasks 1.1, 1.2; move or delete them first, or pass --force to delete them with the phase"
	if got := runErr(t, "", "phases", "delete", phase1ID, "--db", db); got != "gad: "+want {
		t.Errorf("refused:\n got %s\nwant gad: %s", got, want)
	}
	mustRun(t, "phases", "delete", phase1ID, "--force", "--dry-run", "--db", db)
	if n := len(decodeTasks(t, mustRun(t, "tasks", "list", basicID, "--db", db))); n != 4 {
		t.Errorf("--dry-run deleted tasks: %d left", n)
	}

	// --force deletes the tasks too, and prints them beside the phase.
	out = mustRun(t, "phases", "delete", phase1ID, "--force", "--db", db)
	checkSchema(t, "phases.v1.json", out)
	var l plan.PhaseList
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatal(err)
	}
	if len(l.Phases) != 1 || l.Phases[0].ID != phase1ID || len(l.Tasks) != 2 || l.Tasks[0].ID != task11ID {
		t.Fatalf("--force output: %+v", l)
	}
	if n := len(decodeTasks(t, mustRun(t, "tasks", "list", basicID, "--db", db))); n != 2 {
		t.Errorf("after --force: %d tasks, want 2", n)
	}

	// Restore: the phase, then its tasks, IDs and all.
	phases, _ := json.Marshal(map[string]any{"phases": l.Phases})
	tasks, _ := json.Marshal(map[string]any{"tasks": l.Tasks})
	mustRunIn(t, string(phases), "phases", "create", "--db", db)
	mustRunIn(t, string(tasks), "tasks", "create", "--db", db)
	if got := mustRun(t, "plans", "render", basicID, "--db", db); !strings.Contains(got, "| 1.1 | Write the schema |") {
		t.Errorf("not restored:\n%s", got)
	}

	// Every write is in the history.
	var ch struct {
		Changes []struct {
			Command string `json:"command"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(mustRun(t, "changes", "list", basicID, "--db", db)), &ch); err != nil {
		t.Fatal(err)
	}
	var cmds []string
	for _, c := range ch.Changes {
		cmds = append(cmds, c.Command)
	}
	if got := strings.Join(cmds, ","); !strings.Contains(got, "phases create,phases delete,phases create,phases delete,phases create,tasks create") {
		t.Errorf("changes: %s", got)
	}
}

// TestPhasesCreateHugeLabel: after a phase labeled with the largest number, a
// phase without a slug is refused instead of getting a negative label.
func TestPhasesCreateHugeLabel(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	mustRun(t, "phases", "create", `{"plan_id": "`+basicID+`", "slug": "9223372036854775807", "title": "Huge"}`, "--db", db)
	got := runErr(t, "", "phases", "create", `{"plan_id": "`+basicID+`", "title": "Next"}`, "--db", db)
	if !strings.Contains(got, "too large a number to count past") {
		t.Errorf("got %q", got)
	}
}

// TestPhasesSwapNoStaleHeadings: when two phases swap numbers, a Task Breakdown heading the renumber rewrote names the
// other phase's old number, but isn't stale text.
func TestPhasesSwapNoStaleHeadings(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	code, _, stderr := runWithIDs("", nil, "phases", "update", `{"phases": [{"id": "`+phase1ID+`", "slug": "2B"}, {"id": "`+phase2BID+`", "slug": "1"}]}`, "--db", db)
	if code != ExitOK || !strings.Contains(stderr, "renumbered 2B.1 → 1.1") || strings.Contains(stderr, "still name an old number") {
		t.Errorf("exit %d: %s", code, stderr)
	}
}
