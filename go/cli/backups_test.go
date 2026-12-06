package cli

import (
	"os"
	"strings"
	"testing"

	"gad/internal/store"
)

func TestBackups(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	type list struct{ Backups []store.BackupFile }
	// The setup's second write made today's backup: before its first there was nothing to copy.
	u.run("a", "plans", "create", `{"title":"Q","slug":"q"}`)
	out := u.run("a", "backups", "list")
	checkSchema(t, "backups.v1.json", out)
	all := decode[list](t, out).Backups
	if len(all) != 1 || all[0].Kind != "daily" {
		t.Fatalf("backups: %s", out)
	}
	name := all[0].Name

	out = u.run("a", "backups", "restore", name, "--dry-run")
	checkSchema(t, "restore.v1.json", out)
	if got := decode[restoreOut](t, out); got.Saved != nil || got.Restored != name {
		t.Errorf("dry run: %s", out)
	}
	if !strings.Contains(u.run("a", "plans", "list"), `"q"`) {
		t.Error("the dry run restored")
	}

	// Works with the database gone, too.
	out = u.run("a", "backups", "restore", name)
	checkSchema(t, "restore.v1.json", out)
	got := decode[restoreOut](t, out)
	if got.Saved == nil || strings.Contains(u.run("a", "plans", "list"), `"q"`) {
		t.Fatalf("restore: %s", out)
	}
	for _, f := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(u.db + f); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if out = u.run("a", "backups", "restore", *got.Saved); !strings.Contains(u.run("a", "plans", "list"), `"q"`) {
		t.Errorf("restore with no database: %s", out)
	}

	for _, args := range [][]string{{"list", "x"}, {"restore"}, {"restore", "day-19990101"}, {"restore", "a", "b"}} {
		if code, _, errOut := u.try("a", append([]string{"backups"}, args...)...); code == ExitOK || !strings.HasPrefix(errOut, "gad: ") {
			t.Errorf("backups %v: exit %d, %s", args, code, errOut)
		}
	}
}
