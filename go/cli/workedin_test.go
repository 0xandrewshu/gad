package cli

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gad/internal/plan"
	"gad/internal/store"
)

// TestTasksUpdateWorkedIn: tasks update records where a task was worked when gad didn't see it, get prints it as
// recorded, get's output goes back in unchanged, null clears it, and a later change of status clears it too.
func TestTasksUpdateWorkedIn(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	conn, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close() //nolint:errcheck // test cleanup
	if _, err := conn.Exec(`INSERT INTO machines (id, slug, title, host, created_at, updated_at)
		VALUES ('01a25d14-0000-7000-8000-00000000000a', 'build-box', 'build-box', 'build-box', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	workedIn := func(out string) *plan.WorkedIn {
		t.Helper()
		var d struct {
			Task struct {
				WorkedIn *plan.WorkedIn `json:"worked_in"`
			} `json:"task"`
		}
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatal(err)
		}
		return d.Task.WorkedIn
	}

	for _, tc := range []struct{ in, want string }{
		{`{"status": "todo", "worked_in": {"machine": "build-box", "repo": "github.com/acme/shop", "directory": "~/x"}}`, "only a task in progress or completed"},
		{`{"status": "completed", "worked_in": {"machine": "nope", "repo": "github.com/acme/shop", "directory": "~/x"}}`, `no such machine "nope"`},
		{`{"status": "completed", "worked_in": {"machine": "build-box", "directory": "~/x"}}`, "worked_in.repo: the plan has no repo"},
		{`{"status": "completed", "worked_in": {"machine": "build-box", "repo": "r", "directory": "~/x", "pc": 1}}`, `unknown field "pc"`},
		{`{"status": "completed", "worked_in": {"directory": "~/x"}}`, "worked_in.machine: required"},
		{`{"status": "completed", "worked_in": {"machine": "build-box", "repo": "r", "directory": "~/x", "at": "soon"}}`, `at "soon"`},
	} {
		code, _, stderr := runWith("", "tasks", "update", task12ID, "--db", db, tc.in)
		if code != ExitError || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, stderr %q, want %q", tc.in, code, stderr, tc.want)
		}
	}

	out := mustRun(t, "tasks", "update", task12ID, "--db", db, `{"status": "completed", "worked_in": {"machine": "build-box",
		"repo": "github.com/acme/shop", "directory": "~/work/x", "branch": "feat/x", "at": "2026-11-25"}}`)
	w := workedIn(out)
	if w == nil || !w.Recorded || w.Directory != "~/work/x" || w.Branch == nil || *w.Branch != "feat/x" ||
		!strings.HasPrefix(w.At, "2026-11-25T00:00:00") || w.Machine == nil || w.Machine.Name != "build-box" || w.Session != "" || w.Commit != nil {
		t.Fatalf("recorded: %+v", w)
	}
	// get's output, as printed, goes back in and changes nothing.
	got := mustRun(t, "tasks", "get", task12ID, "--db", db)
	var d map[string]json.RawMessage
	if err := json.Unmarshal([]byte(got), &d); err != nil {
		t.Fatal(err)
	}
	if w := workedIn(mustRunIn(t, string(d["task"]), "tasks", "update", task12ID, "--db", db)); w == nil || !w.Recorded {
		t.Errorf("after get's output went back in: %+v", w)
	}
	// Changed, it's refused: gad works it out, and the input to record one has another shape.
	changed := strings.Replace(string(d["task"]), `"~/work/x"`, `"~/elsewhere"`, 1)
	if code, _, stderr := runWith(changed, "tasks", "update", task12ID, "--db", db); code != ExitError ||
		!strings.Contains(stderr, "worked_in is set by gad, so an update can't change it") {
		t.Errorf("a changed printed worked_in: exit %d, %s", code, stderr)
	}
	// The workspace is the VM's, so the plan's machines include it.
	var ws string
	if err := conn.QueryRow(`SELECT w.directory || ' ' || m.slug FROM tasks t JOIN workspaces w ON w.id = t.worked_in_workspace_id
		JOIN machines m ON m.id = w.machine_id WHERE t.id = ?`, task12ID).Scan(&ws); err != nil || ws != "~/work/x build-box" {
		t.Errorf("workspace %q, %v", ws, err)
	}
	// It's among the plan's workspaces, which the Plans page counts and filters by machine.
	st, err := store.Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	var states map[string]*store.PlanState
	err = st.View(context.Background(), func(tx *store.Tx) (err error) {
		states, err = tx.PlanStates(context.Background(), time.Now(), time.Hour)
		return err
	})
	st.Close() //nolint:errcheck // test cleanup after reads
	if err != nil || states[basicID] == nil || len(states[basicID].Workspaces) != 1 ||
		!strings.HasPrefix(states[basicID].Workspaces[0].LastAt, "2026-11-25") {
		t.Errorf("plan workspaces %+v, %v", states[basicID], err)
	}
	// It's history: undoing the change that recorded it takes it back.
	var recordedBy string
	if err := conn.QueryRow(`SELECT c.id FROM changes c JOIN change_items i ON i.change_id = c.id
		WHERE i.row_id = ? AND json_extract(i.row, '$.worked_in_workspace_id') IS NOT NULL ORDER BY c.id LIMIT 1`, task12ID).Scan(&recordedBy); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "changes", "undo", recordedBy, "--db", db)
	if w := workedIn(mustRun(t, "tasks", "get", task12ID, "--db", db)); w != nil && w.Recorded {
		t.Errorf("after undo: %+v", w)
	}
	mustRun(t, "tasks", "update", task12ID, "--db", db, `{"status": "completed", "worked_in": {"machine": "build-box",
		"repo": "github.com/acme/shop", "directory": "~/work/x"}}`)

	// null clears it: the worked_in is then the history's, of the update that completed it.
	if w := workedIn(mustRun(t, "tasks", "update", task12ID, "--db", db, `{"worked_in": null}`)); w == nil || w.Recorded {
		t.Errorf("after null: %+v", w)
	}
	// A change of status clears a recorded one.
	mustRun(t, "tasks", "update", task12ID, "--db", db, `{"worked_in": {"machine": "build-box", "repo": "github.com/acme/shop", "directory": "~/work/x"}}`)
	if w := workedIn(mustRun(t, "tasks", "update", task12ID, "--db", db, `{"status": "in_progress"}`)); w == nil || w.Recorded {
		t.Errorf("after a status change: %+v", w)
	}

	// Recorded with no time, it prints an empty at, which the schema takes; the plan's updated_at moves with it.
	before := storedPlan(t, db, basicID).UpdatedAt
	out = mustRun(t, "tasks", "update", task12ID, "--db", db, `{"worked_in": {"machine": "build-box", "repo": "github.com/acme/shop", "directory": "~/work/y"}}`)
	checkSchema(t, "task.v1.json", out)
	if w := workedIn(out); w == nil || !w.Recorded || w.At != "" {
		t.Errorf("recorded with no time: %+v", w)
	}
	if after := storedPlan(t, db, basicID).UpdatedAt; after <= before {
		t.Errorf("the plan's updated_at didn't move: %s, then %s", before, after)
	}
	// A blocker that holds the task makes it blocked, which clears the record as a save's status change does.
	mustRun(t, "blockers", "create", "--db", db, `{"kind": "user_action", "holds": ["basic:1.2"], "title": "Check it", "body": "Look."}`)
	if w := workedIn(mustRun(t, "tasks", "get", task12ID, "--db", db)); w != nil && w.Recorded {
		t.Errorf("after the task was blocked: %+v", w)
	}
}
