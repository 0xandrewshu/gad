package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/store"
)

// dbRepo makes a global dir with a shared database holding one plan, and a repo with config, and
// returns them with an Env run in the repo.
func dbRepo(t *testing.T, cfg string) (global, repo string) {
	t.Helper()
	base := t.TempDir()
	global, repo = filepath.Join(base, "g"), filepath.Join(base, "repo")
	writeCfg(t, filepath.Join(repo, ".config", "gad", "config.toml"), cfg)
	if err := os.MkdirAll(global, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), filepath.Join(global, "gad.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return global, repo
}

func runDB(t *testing.T, global, repo string, want int, args ...string) map[string]any {
	t.Helper()
	env, out, errb := configEnv(t, global, repo, nil)
	if code := Run(env, append([]string{"db"}, args...)); code != want {
		t.Fatalf("%v: exit %d, want %d: %s", args, code, want, errb)
	}
	got := map[string]any{}
	if want == ExitOK {
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}
	return got
}

// TestDBRepo: copy-global refuses an existing database without --force, and clear deletes it.
func TestDBRepoCommands(t *testing.T) {
	t.Parallel()
	global, repo := dbRepo(t, "[log]\nlevel = \"warn\"\n")
	db := filepath.Join(repo, ".config", "gad", "gad.db")

	got := runDB(t, global, repo, ExitOK, "copy-global")
	if got["db"] != db || got["copied"] != filepath.Join(global, "gad.db") {
		t.Errorf("copy-global = %v", got)
	}
	if _, err := os.Stat(db); err != nil {
		t.Fatal(err)
	}
	runDB(t, global, repo, ExitError, "copy-global")
	runDB(t, global, repo, ExitOK, "copy-global", "--force")

	got = runDB(t, global, repo, ExitOK, "clear-repo")
	if r, _ := got["removed"].([]any); len(r) == 0 || r[0] != db {
		t.Errorf("clear = %v", got)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("after clear: %v", err)
	}
	got = runDB(t, global, repo, ExitOK, "clear-repo") // nothing left: still fine
	if r, _ := got["removed"].([]any); len(r) != 0 {
		t.Errorf("second clear = %v", got)
	}
	runDB(t, global, repo, ExitUsage, "drop")
	runDB(t, global, repo, ExitUsage, "set-config", "elsewhere")
}

// TestDBRepoSetConfig: repo and global each write their key and default takes it out, leaving the rest of the file.
func TestDBRepoSetConfig(t *testing.T) {
	t.Parallel()
	const start = "# gad repo config\n\n[binary]\npath = \"bin/gad\"\n\n# No [db] path: see\n#   [db]\n#   path = \".config/gad/gad.db\"\n\n[log]\nlevel = \"debug\"\n"
	global, repo := dbRepo(t, start)
	file := filepath.Join(repo, ".config", "gad", "config.toml")
	read := func() string {
		b, err := os.ReadFile(file) //nolint:gosec // test file
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	got := runDB(t, global, repo, ExitOK, "set-config", "repo")
	if got["db_path"] != filepath.Join(repo, ".config", "gad", "gad.db") || got["source"] != "repo" || got["changed"] != true {
		t.Errorf("set-config repo = %v", got)
	}
	if s := read(); !strings.HasPrefix(s, start) || !strings.HasSuffix(s, "\n[db]\npath = \".config/gad/gad.db\"\n") {
		t.Errorf("after repo:\n%s", s)
	}
	if got := runDB(t, global, repo, ExitOK, "set-config", "repo"); got["changed"] != false {
		t.Errorf("again = %v", got)
	}

	got = runDB(t, global, repo, ExitOK, "set-config", "global")
	if got["db_path"] != filepath.Join(global, "gad.db") || got["source"] != "repo" || got["changed"] != true {
		t.Errorf("set-config global = %v", got)
	}
	if s := read(); !strings.HasSuffix(s, "\n[db]\nuse = \"global\"\n") {
		t.Errorf("after global:\n%s", s)
	}

	got = runDB(t, global, repo, ExitOK, "set-config", "default")
	if got["db_path"] != filepath.Join(global, "gad.db") || got["source"] != "default" || got["changed"] != true {
		t.Errorf("set-config default = %v", got)
	}
	if s := read(); s != start+"\n" && s != start {
		t.Errorf("after default:\n%q\nwant\n%q", s, start)
	}
}

func TestSetDBPick(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, in string
		pick     string
		want     string
	}{
		{"replaces another path", "[db]\npath = \"x.db\"\n[log]\nlevel = \"debug\"\n", "repo", "[db]\npath = \".config/gad/gad.db\"\n[log]\nlevel = \"debug\"\n"},
		{"adds to a [db] without one", "[db] # mine\n\n[log]\n", "repo", "[db] # mine\npath = \".config/gad/gad.db\"\n\n[log]\n"},
		{"appends without a final newline", "[log]\nlevel = \"debug\"", "repo", "[log]\nlevel = \"debug\"\n\n[db]\npath = \".config/gad/gad.db\"\n"},
		{"keeps a [db] with other lines", "[db]\n# why\npath = \"x.db\"\n\n[log]\n", "default", "[db]\n# why\n\n[log]\n"},
		{"drops an empty [db]", "[log]\n\n[db]\npath = \"x.db\"\n\n[binary]\n", "default", "[log]\n\n[binary]\n"},
		{"ends a last [db] line before adding", "[log]\n[db] # mine", "repo", "[log]\n[db] # mine\npath = \".config/gad/gad.db\"\n"},
		{"replaces a quoted path", "[db]\n\"path\" = \"x.db\"\n", "repo", "[db]\npath = \".config/gad/gad.db\"\n"},
		{"drops a quoted path", "[db]\n'path' = \"x.db\"\n", "default", ""},
		{"finds a quoted [db]", "[\"db\"]\nuse = \"global\"\n\n[log]\n", "default", "[log]\n"},
		{"finds a single-quoted [db]", "[ 'db' ]\nuse = \"global\"\n", "repo", "[ 'db' ]\npath = \".config/gad/gad.db\"\n"},
		{"ignores a path in another table", "[binary]\npath = \"bin/gad\"\n", "default", "[binary]\npath = \"bin/gad\"\n"},
		{"global replaces a path where it was", "[db]\n# why\npath = \"x.db\"\n\n[log]\n", "global", "[db]\n# why\nuse = \"global\"\n\n[log]\n"},
		{"repo replaces use", "[db]\nuse = \"global\"\n", "repo", "[db]\npath = \".config/gad/gad.db\"\n"},
		{"leaves one key of two", "[db]\npath = \"x.db\"\nuse = \"global\"\n", "global", "[db]\nuse = \"global\"\n"},
		{"default keeps a [db] it found empty", "[db]\n\n[log]\n", "default", "[db]\n\n[log]\n"},
	} {
		if got := setDBPick(c.in, dbPicks[c.pick]); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// TestDBRepoIsShared: when the global config's db.path is the checkout's database, clear-repo and
// copy-global refuse, since deleting it would delete the shared one.
func TestDBRepoIsShared(t *testing.T) {
	t.Parallel()
	global, repo := dbRepo(t, "[log]\nlevel = \"warn\"\n")
	db := filepath.Join(repo, ".config", "gad", "gad.db")
	writeCfg(t, filepath.Join(global, "config.toml"), "[db]\npath = \""+db+"\"\n")
	if err := os.Rename(filepath.Join(global, "gad.db"), db); err != nil {
		t.Fatal(err)
	}
	runDB(t, global, repo, ExitError, "clear-repo")
	runDB(t, global, repo, ExitError, "copy-global", "--force")
	if _, err := os.Stat(db); err != nil {
		t.Errorf("the shared database is gone: %v", err)
	}
}

// TestDBCopyGlobalForceKeepsTheOld: a failed copy leaves the checkout's database as it was.
func TestDBCopyGlobalForceKeepsTheOld(t *testing.T) {
	t.Parallel()
	global, repo := dbRepo(t, "[log]\nlevel = \"warn\"\n")
	db := filepath.Join(repo, ".config", "gad", "gad.db")
	runDB(t, global, repo, ExitOK, "copy-global")
	// A directory where the copy is staged makes it fail.
	if err := os.MkdirAll(filepath.Join(db+".new.copying", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	runDB(t, global, repo, ExitError, "copy-global", "--force")
	if _, err := os.Stat(db); err != nil {
		t.Errorf("after a failed --force: %v", err)
	}
}
