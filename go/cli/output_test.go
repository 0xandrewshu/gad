package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"gad/internal/plan"
)

// brokenStdout fails every write, as a closed pipe or a full disk would.
type brokenStdout struct{}

func (brokenStdout) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func runBroken(stdin string, args ...string) (int, string) {
	var errb bytes.Buffer
	code := Run(Env{
		Stdin: strings.NewReader(stdin), Stdout: brokenStdout{}, Stderr: &errb,
		Getenv: func(k string) string { return map[string]string{"GAD_SESSION": "human"}[k] }, NewID: plan.NewID,
	}, args)
	return code, errb.String()
}

// TestOutputFailureAfterSave: a change that was saved, but whose output couldn't
// be written, exits 3 and says so; nothing saved means exit 1.
func TestOutputFailureAfterSave(t *testing.T) {
	t.Parallel()
	db, other := twoPlanDB(t)
	o11 := otherTask(t, other, "1.1")
	const saved = "gad: saved, but couldn't write the output: broken pipe\n  "

	// tasks create: saved; the hint names the new task.
	code, stderr := runBroken(body(`{"phase_id": "`+phase1ID+`", "title": "Unseen"}`), "tasks", "create", "--db", db)
	if code != ExitSaved || !strings.HasPrefix(stderr, saved+"to see the result: gad tasks get ") {
		t.Errorf("create: exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(mustRun(t, "tasks", "list", basicID, "--db", db), `"title": "Unseen"`) {
		t.Error("create: task not stored")
	}

	// tasks update, single form.
	code, stderr = runBroken(`{"status": "paused"}`, "tasks", "update", task12ID, "--db", db)
	if code != ExitSaved || !strings.Contains(stderr, "gad tasks get "+task12ID) {
		t.Errorf("update: exit %d, stderr %q", code, stderr)
	}
	if decodeTask(t, mustRun(t, "tasks", "get", task12ID, "--db", db)).Status != plan.StatusPaused {
		t.Error("update: not stored")
	}

	// db backup: the file is there, so a caller mustn't make another. A dry run made none.
	code, stderr = runBroken("", "db", "backup", "--db", db)
	if code != ExitSaved || !strings.Contains(stderr, "gad db backup-ls") {
		t.Errorf("db backup: exit %d, stderr %q", code, stderr)
	}
	if code, stderr = runBroken("", "db", "backup", "--dry-run", "--db", db); code != ExitError {
		t.Errorf("db backup --dry-run: exit %d, stderr %q", code, stderr)
	}

	// tasks delete and plans update: saved, and say so.
	code, stderr = runBroken("", "tasks", "delete", o11.ID, "--db", db)
	if code != ExitSaved || !strings.Contains(stderr, "the deleted rows can't be printed again") {
		t.Errorf("tasks delete: exit %d, stderr %q", code, stderr)
	}
	code, stderr = runBroken(`{"title": "Renamed"}`, "plans", "update", basicID, "--db", db)
	if code != ExitSaved || !strings.Contains(stderr, "to see the result: gad plans render basic") {
		t.Errorf("plans update: exit %d, stderr %q", code, stderr)
	}

	// Nothing saved: a dry run, a read, a plans delete dry run. Plain write error, exit 1.
	before := snapshot(t, db, other)
	for _, args := range [][]string{
		{"tasks", "delete", task2B1ID, "--dry-run"},
		{"tasks", "get", task2B1ID},
		{"plans", "delete", basicID, "--dry-run"},
		{"plans", "list"},
	} {
		code, stderr := runBroken("", append(args, "--db", db)...)
		if code != ExitError || strings.TrimSpace(stderr) != "gad: write: broken pipe" &&
			!strings.HasSuffix(strings.TrimSpace(stderr), "gad: write: broken pipe") {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
	if snapshot(t, db, other) != before {
		t.Error("a dry run or read changed a plan")
	}

	// A plans delete that's really saved.
	code, stderr = runBroken("", "plans", "delete", other.Plan.ID, "--db", db)
	if code != ExitSaved || !strings.Contains(stderr, "deleted other (") || !strings.Contains(stderr, "can't be printed again") {
		t.Errorf("plans delete: exit %d, stderr %q", code, stderr)
	}
}
