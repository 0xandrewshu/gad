package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/config"
	"gad/internal/store"
)

func TestBackups(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	type list struct{ Backups []store.BackupFile }
	// The setup's second write made today's backup: before its first there was nothing to copy.
	u.run("a", "plans", "create", `{"title":"Q","slug":"q"}`)
	out := u.run("a", "db", "backup-ls")
	checkSchema(t, "backups.v1.json", out)
	all := decode[list](t, out).Backups
	if len(all) != 1 || all[0].Kind != "daily" {
		t.Fatalf("backups: %s", out)
	}
	name := all[0].Name

	out = u.run("a", "db", "backup-restore", name, "--dry-run")
	checkSchema(t, "restore.v1.json", out)
	if got := decode[restoreOut](t, out); got.Saved != nil || got.Restored != name {
		t.Errorf("dry run: %s", out)
	}
	if !strings.Contains(u.run("a", "plans", "list"), `"q"`) {
		t.Error("the dry run restored")
	}

	// Works with the database gone, too.
	out = u.run("a", "db", "backup-restore", name)
	checkSchema(t, "restore.v1.json", out)
	got := decode[restoreOut](t, out)
	if got.Saved == nil || !strings.HasPrefix(*got.Saved, "prerestore-") || strings.Contains(u.run("a", "plans", "list"), `"q"`) {
		t.Fatalf("restore: %s", out)
	}
	for _, f := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(u.db + f); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if out = u.run("a", "db", "backup-restore", *got.Saved); !strings.Contains(u.run("a", "plans", "list"), `"q"`) {
		t.Errorf("restore with no database: %s", out)
	}

	for _, args := range [][]string{
		{"backup-ls", "x"},
		{"backup-restore"},
		{"backup-restore", "day-19990101"},
		{"backup-restore", "a", "b"},
		{"backup", "a", "b"},
		{"backup", "a b"},
		{"backup", ""},
	} {
		if code, _, errOut := u.try("a", append([]string{"db"}, args...)...); code == ExitOK || !strings.HasPrefix(errOut, "gad: ") {
			t.Errorf("db %v: exit %d, %s", args, code, errOut)
		}
	}
}

// gad db backup warns from 60% of the limit, and names what the next one deletes once it's full.
func TestBackup(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	for i := 1; i <= 11; i++ {
		code, out, errOut := u.try("a", "db", "backup", fmt.Sprintf("n%d", i))
		if code != ExitOK {
			t.Fatalf("backup %d: exit %d, %s", i, code, errOut)
		}
		checkSchema(t, "backup.v1.json", out)
		got := decode[backupOut](t, out)
		if !strings.HasSuffix(got.Backup.Path, fmt.Sprintf("-n%d", i)) || got.Limit != 10 || got.Count != min(i, 10) || len(got.Deleted) != max(0, i-10) {
			t.Errorf("backup %d: %s", i, out)
		}
		want := ""
		switch {
		case i >= 10:
			want = "10 of 10 manual backups: the next one deletes the oldest, manual-"
		case i >= 6:
			want = fmt.Sprintf("%d of 10 manual backups: past 10", i)
		}
		if want == "" && errOut != "" || !strings.Contains(errOut, want) {
			t.Errorf("backup %d: stderr %q, want %q", i, errOut, want)
		}
	}
	list := u.run("a", "db", "backup-ls")
	out := u.run("a", "db", "backup", "--dry-run")
	checkSchema(t, "backup.v1.json", out)
	if got := decode[backupOut](t, out); len(got.Deleted) != 1 || strings.Contains(list, got.Backup.Name) {
		t.Errorf("dry run: %s", out)
	}
	if after := u.run("a", "db", "backup-ls"); after != list {
		t.Errorf("the dry run changed the backups from %s to %s", list, after)
	}
	checkSchema(t, "backups.v1.json", list)
	if n := strings.Count(list, `"kind": "manual"`); n != 10 {
		t.Errorf("%d manual backups: %s", n, list)
	}
}

// db.backup_folder is for the shared database alone, and a missing database isn't made.
func TestBackupFolderSetting(t *testing.T) {
	t.Parallel()
	home, folder := t.TempDir(), t.TempDir()
	global := filepath.Join(home, ".config", "gad")
	if err := os.MkdirAll(global, 0o700); err != nil {
		t.Fatal(err)
	}
	conf := fmt.Sprintf("[db]\nbackup_folder = %q\nmax_manual_backups = 1\n", folder)
	if err := os.WriteFile(filepath.Join(global, "config.toml"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string, string) {
		env, out, errOut := provEnv(map[string]string{"HOME": home, "GAD_SESSION": "s"}, t.TempDir())
		cfg, err := config.Load(env.Getenv, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		env.Config = cfg
		code := Run(env, args)
		return code, out.String(), errOut.String()
	}
	if code, _, errOut := run("db", "backup"); code == ExitOK || !strings.Contains(errOut, "no database to back up") {
		t.Errorf("no database: exit %d, %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(global, "gad.db")); !os.IsNotExist(err) {
		t.Errorf("it made a database: %v", err)
	}
	other := filepath.Join(t.TempDir(), "gad.db")
	for _, c := range []struct {
		dir  string
		args []string
	}{{folder, nil}, {filepath.Dir(other), []string{"--db", other}}} {
		if code, _, errOut := run(append([]string{"plans", "create", `{"title":"P"}`}, c.args...)...); code != ExitOK {
			t.Fatal(errOut)
		}
		code, out, errOut := run(append([]string{"db", "backup"}, c.args...)...)
		if code != ExitOK {
			t.Fatal(errOut)
		}
		if got := decode[backupOut](t, out); filepath.Dir(got.Backup.Path) != c.dir || got.Limit != 1 {
			t.Errorf("%v: %s, want it in %s", c.args, out, c.dir)
		}
	}
}

// With a server in effect, the database on this machine isn't the one in use, so it's backed up only when --db names it.
func TestBackupWithServer(t *testing.T) {
	t.Parallel()
	global := t.TempDir()
	writeCfg(t, filepath.Join(global, "config.toml"), "[server]\nname = \"x\"\n[servers.x]\nurl = \"https://x.example\"\n")
	env, _, errOut := configEnv(t, global, t.TempDir(), nil)
	if code := Run(env, []string{"db", "backup"}); code == ExitOK || !strings.Contains(errOut.String(), "isn't available through a server") {
		t.Errorf("exit %d, %s", code, errOut)
	}
}
