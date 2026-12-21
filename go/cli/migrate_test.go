package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/config"
	"gad/internal/store"
)

// olderDB makes the database at path one migration short of this gad's, and returns its version and this gad's.
func olderDB(t *testing.T, path string) (have, known int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", store.DSN(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck // a test's database
	p, err := store.NewProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	sources := p.ListSources()
	known = sources[len(sources)-1].Version
	have = sources[len(sources)-2].Version
	if _, err := p.UpTo(context.Background(), have); err != nil {
		t.Fatal(err)
	}
	return have, known
}

// migrateEnv is an installed gad of version v whose shared database is in dir.
func migrateEnv(t *testing.T, dir, v string) (Env, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	old := version
	t.Cleanup(func() { version = old })
	version = v
	var out, errb bytes.Buffer
	shared := filepath.Join(dir, "global", "gad.db")
	return Env{
		Stdout: &out, Stderr: &errb,
		Getenv:     func(string) string { return "" },
		Getwd:      func() (string, error) { return dir, nil },
		Executable: func() (string, error) { return filepath.Join(dir, "installed", "gad"), nil },
		Config:     &config.Resolved{GlobalDir: filepath.Join(dir, "global"), SharedDB: shared, DBPath: shared},
	}, &out, &errb
}

// TestMigrate: a prerelease, which no other command lets upgrade the shared database, migrates it with gad db migrate,
// after a backup that it names with the command that restores it.
func TestMigrate(t *testing.T) {
	dir := t.TempDir()
	env, out, errb := migrateEnv(t, dir, "v0.18.0-rc.1")
	shared := env.Config.SharedDB
	have, known := olderDB(t, shared)

	if code := Run(env, []string{"plans", "list"}); code == ExitOK || !strings.Contains(errb.String(), "To apply them, after a backup: gad db migrate") {
		t.Fatalf("plans list on the older database: exit %d, %s", code, errb)
	}
	errb.Reset()
	if code := Run(env, []string{"db", "migrate", "--json"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var got migrateOut
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got.DB != shared || got.From != have || got.To != known || !got.Migrated || !strings.HasPrefix(got.Backup, "migration-") ||
		got.Restore != "gad db backup-restore "+got.Backup+" --db global" {
		t.Errorf("got %+v", got)
	}
	if _, err := os.Stat(shared + ".bak-" + got.Backup); err != nil {
		t.Errorf("the backup isn't there: %v", err)
	}
	if v, _, err := store.Version(context.Background(), shared); err != nil || v != known {
		t.Errorf("version %d after, %v; want %d", v, err, known)
	}
	out.Reset()
	if code := Run(env, []string{"plans", "list"}); code != ExitOK {
		t.Errorf("plans list after: exit %d, %s", code, errb)
	}

	out.Reset()
	if code := Run(env, []string{"db", "migrate"}); code != ExitOK || !strings.Contains(out.String(), "is up to date") {
		t.Errorf("again: exit %d, %q, %s", code, out, errb)
	}

	// Another database is named in the restore command as one argument for the shell.
	other := filepath.Join(dir, "acme shop", "gad.db")
	if err := os.MkdirAll(filepath.Dir(other), 0o700); err != nil {
		t.Fatal(err)
	}
	olderDB(t, other)
	out.Reset()
	if code := Run(env, []string{"db", "migrate", "--db", other, "--json"}); code != ExitOK {
		t.Fatalf("another database: exit %d: %s", code, errb)
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Restore != "gad db backup-restore "+got.Backup+" --db '"+other+"'" {
		t.Errorf("another database: %+v, %v", got, err)
	}
	// Its way back to a gad from before works as printed, in a shell.
	steps, ok := strings.CutPrefix(got.GoBack, "stop every gad (gad daemon stop), then: ")
	if !ok {
		t.Fatalf("go_back: %q", got.GoBack)
	}
	if out, err := exec.CommandContext(t.Context(), "sh", "-c", steps).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v: %s", steps, err, out)
	}
	if v, _, err := store.Version(context.Background(), other); err != nil || v != have {
		t.Errorf("version %d after going back, %v; want %d", v, err, have)
	}
}

// TestMigrateCreates: on a machine with no shared database yet, a prerelease creates it with gad db migrate (other
// commands refuse: TestPrereleaseDatabase).
func TestMigrateCreates(t *testing.T) {
	dir := t.TempDir()
	env, out, errb := migrateEnv(t, dir, "v0.18.0-rc.1")
	// --check names the version it would create it at.
	if code := Run(env, []string{"db", "migrate", "--check", "--json"}); code != ExitOK {
		t.Fatalf("--check: exit %d: %s", code, errb)
	}
	var check migrateOut
	known, err := store.Known()
	if jerr := json.Unmarshal(out.Bytes(), &check); err != nil || jerr != nil || !check.Pending || check.From != 0 || check.To != known || known < 2 {
		t.Errorf("--check: %+v, known %d, %v, %v", check, known, err, jerr)
	}
	out.Reset()
	if code := Run(env, []string{"db", "migrate"}); code != ExitOK || !strings.HasPrefix(out.String(), "created "+env.Config.SharedDB+", at version ") {
		t.Errorf("db migrate: exit %d, %q, %s", code, out, errb)
	}
	out.Reset()
	if code := Run(env, []string{"plans", "list"}); code != ExitOK {
		t.Errorf("plans list after: exit %d, %s", code, errb)
	}
}

// TestMigrateRefuses: a gad built in a checkout still doesn't create or migrate the shared database.
func TestMigrateRefuses(t *testing.T) {
	dir := t.TempDir()
	env, _, errb := migrateEnv(t, dir, "v0.18.0-rc.1")
	for _, f := range []string{"repo/.config/gad/config.toml", "repo/bin/gad"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env.Executable = func() (string, error) { return filepath.Join(dir, "repo", "bin", "gad"), nil }
	if code := Run(env, []string{"db", "migrate"}); code == ExitOK || !strings.Contains(errb.String(), "Only an installed gad may do that") {
		t.Errorf("no database: exit %d, %s", code, errb)
	}
	if _, err := os.Stat(env.Config.SharedDB); err == nil {
		t.Error("it created the database")
	}

	olderDB(t, env.Config.SharedDB)
	errb.Reset()
	if code := Run(env, []string{"db", "migrate"}); code == ExitOK || !strings.Contains(errb.String(), "Only an installed gad may do that") {
		t.Errorf("a checkout's gad: exit %d, %s", code, errb)
	}
}

// TestServeStaysDown: a prerelease's gad serve on a shared database that needs gad db migrate exits, 0 when the daemon
// runs it so that its service doesn't start it again, and leaves why for gad daemon status; after gad db migrate, the
// next one starts, and clears it.
func TestServeStaysDown(t *testing.T) {
	for _, daemon := range []bool{false, true} {
		t.Run(map[bool]string{false: "in a terminal", true: "the daemon"}[daemon], func(t *testing.T) {
			dir := t.TempDir()
			env, _, errb := migrateEnv(t, dir, "v0.18.0-rc.1")
			if daemon {
				env.Getenv = func(k string) string { return map[string]string{"GAD_DAEMON": "1"}[k] }
			}
			olderDB(t, env.Config.SharedDB)
			code := Run(env, []string{"serve", "--port", "0", "--api-port", "0", "--dir", dir})
			want := map[bool]int{false: ExitError, true: ExitOK}[daemon]
			if code != want || !strings.Contains(errb.String(), "gad db migrate") || !strings.Contains(errb.String(), "Then start it again: gad daemon restart") {
				t.Fatalf("exit %d, want %d: %s", code, want, errb)
			}
			why := env.whyStopped()
			if daemon != (why != "") || daemon && !strings.Contains(why, "gad db migrate") {
				t.Errorf("why it stopped: %q", why)
			}
			if daemon {
				env.cleared()
				if env.whyStopped() != "" {
					t.Error("not cleared")
				}
			}
		})
	}
}
