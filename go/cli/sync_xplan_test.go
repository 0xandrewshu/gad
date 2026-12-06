package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/plan"
)

// A blocker on a task in another plan, which markdown holds only as "<plan>:<n>", keeps its task
// when its file is pushed, and follows the file when the file names another one.
func TestSyncPushCrossPlanBlocker(t *testing.T) {
	t.Parallel()
	db := basicPair(t)
	dir := t.TempDir()
	b := blockerOf(t, mustRun(t, "blockers", "create", `{"task_id": "pb:2B.1", "kind": "task", "blocking_task_id": "pa:1.2"}`, "--db", db))
	mustRun(t, "sync", "pull", "pb", "--dir", dir, "--db", db)
	file := filepath.Join(dir, "pb.md")
	push := func(old, repl string) plan.StoredBlocker {
		t.Helper()
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), old) {
			t.Fatalf("pb.md lacks %q:\n%s", old, src)
		}
		if err := os.WriteFile(file, []byte(strings.Replace(string(src), old, repl, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		mustRun(t, "sync", "push", file, "--db", db)
		return blockerOf(t, mustRun(t, "blockers", "get", b.ID, "--db", db))
	}
	if got := push("Cell with an escaped pipe", "Edited"); got.BlockingTaskID != b.BlockingTaskID {
		t.Errorf("after an unrelated edit, waits on %q, want %q", got.BlockingTaskID, b.BlockingTaskID)
	}
	want := decodeTask(t, mustRun(t, "tasks", "get", "pa:2B.1", "--db", db)).ID
	if got := push("| 2B.1 | pa:1.2 | task |", "| 2B.1 | pa:2B.1 | task |"); string(got.BlockingTaskID) != want {
		t.Errorf("after naming pa:2B.1, waits on %q, want %q", got.BlockingTaskID, want)
	}
}
