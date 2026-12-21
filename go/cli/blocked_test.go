package cli

import (
	"strings"
	"testing"
)

// TestBlockedStatusRefusedAndForced: 🚫 with no open blocker is refused, naming the input item
// (not the task's place in its plan); --force saves it; plans get then warns.
func TestBlockedStatusRefusedAndForced(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	body := `{"tasks": [{"id": "` + task12ID + `", "status": "blocked"}]}`
	code, _, stderr := runWith(body, "tasks", "update", "--db", db)
	if code != ExitError || !strings.Contains(stderr, "tasks[0] ("+task12ID+"): 1.2: status blocked is invalid: it has no open blocker") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if code, _, stderr := runWith(body, "tasks", "update", "--db", db, "--force"); code != ExitOK {
		t.Fatalf("--force: exit %d: %s", code, stderr)
	}
	code, _, stderr = runWith("", "plans", "get", "--json", basicID, "--db", db)
	want := "gad: warning: tasks[1] (" + task12ID + "): 1.2: status blocked is invalid: it has no open blocker"
	if code != ExitOK || !strings.Contains(stderr, want) {
		t.Errorf("plans get: exit %d, stderr %q", code, stderr)
	}
}
