package cli

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/config"
	"gad/internal/release"
)

// configEnv loads the config for cwd with GAD_HOME at global and the given env vars.
func configEnv(t *testing.T, global, cwd string, vars map[string]string) (Env, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	m := map[string]string{"HOME": t.TempDir(), "GAD_HOME": global}
	for k, v := range vars {
		m[k] = v
	}
	getenv := func(k string) string { return m[k] }
	cfg, err := config.Load(getenv, cwd)
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	return Env{
		Stdout: &out, Stderr: &errb, Getenv: getenv, Config: cfg,
		Getwd:      func() (string, error) { return cwd, nil },
		Executable: func() (string, error) { return "/usr/local/bin/gad", nil },
	}, &out, &errb
}

func writeCfg(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
}

func TestConfigShow(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	global, repo := filepath.Join(base, "g"), filepath.Join(base, "repo")
	writeCfg(t, filepath.Join(global, "config.toml"), "[log]\nlevel = \"warn\"\n[agents]\nparallel = 3\n")
	writeCfg(t, filepath.Join(repo, ".config", "gad", "config.toml"), "[db]\npath = \".config/gad/gad.db\"\n")
	env, out, errb := configEnv(t, global, repo, map[string]string{"GAD_ACTOR": "me", "GAD_DELEGATED_FROM": "/usr/bin/gad"})
	if code := Run(env, []string{"config", "show", "--json"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var got map[string]configShow
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	c := got["config"].Runtime
	if c.Mode != "global" || c.Exe != "/usr/local/bin/gad" || c.BuiltIn != "" || c.RepoRoot != repo || c.DelegatedFrom != "/usr/bin/gad" || c.LogDir != filepath.Join(global, "logs") {
		t.Errorf("show = %+v", c)
	}
	for k, want := range map[string]configValue{
		config.KeyDBPath:        {filepath.Join(repo, ".config", "gad", "gad.db"), "repo"},
		config.KeyLogLevel:      {"warn", "global"},
		config.KeyActor:         {"me", "env:GAD_ACTOR"},
		config.KeyBinaryPath:    {"", "unset"},
		config.KeyLogMaxSizeMB:  {float64(5), "default"},
		config.KeyStaleDays:     {float64(14), "default"},
		config.KeyServePort:     {float64(8989), "default"},
		config.KeyParallel:      {float64(3), "global"},
		config.KeyAuthorModel:   {"claude-sonnet-5-5", "default"},
		config.KeyReviewEffort:  {"high", "default"},
		config.KeyUpdateAuto:    {true, "default"},
		config.KeyUpdateHours:   {float64(24), "default"},
		config.KeyUpdateChannel: {"release", "default"},
		config.KeyUpdateRCRepo:  {"", "unset"},
	} {
		if got := got["config"].Settings[k]; got != want {
			t.Errorf("%s = %+v, want %+v", k, got, want)
		}
	}
}

// TestConfigShowBuiltIn: a gad in a checkout of its own repo names it, wherever it's run.
func TestConfigShowBuiltIn(t *testing.T) {
	t.Parallel()
	root := checkout(t)
	env, out, errb := configEnv(t, t.TempDir(), t.TempDir(), nil)
	env.Executable = func() (string, error) { return filepath.Join(root, "bin", "gad"), nil }
	if code := Run(env, []string{"config", "show", "--json"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var got map[string]configShow
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if r := got["config"].Runtime; r.Mode != "local" || r.BuiltIn != root || r.RepoRoot != "" {
		t.Errorf("runtime = %+v, want mode local, built_in %s and no repo_root", r, root)
	}
}

func TestConfigInit(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	global := filepath.Join(base, "g")
	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	env, out, errb := configEnv(t, global, sub, nil)
	if code := Run(env, []string{"config", "init", "--json"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(out.String(), `"kept": []`) {
		t.Errorf("first init kept something: %s", out)
	}
	// A second init rewrites the example and keeps config.toml.
	writeCfg(t, filepath.Join(global, "config.toml"), "# mine\n")
	out.Reset()
	if code := Run(env, []string{"config", "init", "--json"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if b, _ := os.ReadFile(filepath.Join(global, "config.toml")); string(b) != "# mine\n" {
		t.Errorf("config.toml overwritten: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(global, "config.example.toml")); string(b) != config.Example {
		t.Error("config.example.toml isn't the example")
	}

	// --repo writes at the git root, then refuses to replace it.
	if code := Run(env, []string{"config", "init", "--repo", "--json"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".config", "gad", "config.toml")); string(b) != config.RepoExample {
		t.Error("repo config isn't the repo example")
	}
	if !strings.Contains(out.String(), `"agents_md": "- Work from the plans in gad`) || !strings.Contains(errb.String(), config.AgentLines) {
		t.Errorf("init --repo doesn't print the lines for AGENTS.md: %s%s", out, errb)
	}
	if code := Run(env, []string{"config", "init", "--repo"}); code != ExitError || !strings.Contains(errb.String(), "already exists") {
		t.Errorf("second --repo: exit %d, stderr %s", code, errb)
	}
}

func TestConfigLogs(t *testing.T) {
	t.Parallel()
	global := t.TempDir()
	var lines []string
	for i := range 100 {
		lines = append(lines, `{"n":`+string(rune('0'+i%10))+`}`)
	}
	writeCfg(t, filepath.Join(global, "logs", "gad.log"), strings.Join(lines, "\n")+"\n")
	env, out, errb := configEnv(t, global, t.TempDir(), nil)
	if code := Run(env, []string{"config", "logs", "--json"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if got := strings.Split(strings.TrimSpace(out.String()), "\n"); len(got) != 50 || got[49] != lines[99] || got[0] != lines[50] {
		t.Errorf("got %d lines: first %q, last %q", len(got), got[0], got[len(got)-1])
	}
	out.Reset()
	if code := Run(env, []string{"config", "logs", "-n", "3", "--json"}); code != ExitOK || strings.Count(out.String(), "\n") != 3 {
		t.Errorf("-n 3: exit %d, %q", code, out)
	}
}

// TestConfigCommandsTakeDB: every command takes --db, config ones included (they ignore it).
func TestConfigCommandsTakeDB(t *testing.T) {
	t.Parallel()
	env, _, errb := configEnv(t, t.TempDir(), t.TempDir(), nil)
	if code := Run(env, []string{"config", "show", "--db", "other.db", "--json"}); code != ExitOK {
		t.Fatalf("config show --db: exit %d: %s", code, errb)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }

// TestConfigInitSavedButOutputFailed: the files are written, so a failed stdout is ExitSaved.
func TestConfigInitSavedButOutputFailed(t *testing.T) {
	t.Parallel()
	global := filepath.Join(t.TempDir(), "g")
	env, _, errb := configEnv(t, global, t.TempDir(), nil)
	env.Stdout = failWriter{}
	if code := Run(env, []string{"config", "init"}); code != ExitSaved || !strings.Contains(errb.String(), "gad config show") {
		t.Fatalf("exit %d, stderr %q; want ExitSaved with the hint", code, errb)
	}
	if _, err := os.Stat(filepath.Join(global, "config.toml")); err != nil {
		t.Fatalf("config.toml not written: %v", err)
	}
}

// Only a gad built in a checkout, with the shared database, is refused the upgrade.
func TestMayUpgrade(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, f := range []string{"repo/.config/gad/config.toml", "repo/bin/gad", "repo/own.db", "installed/gad", "global/gad.db"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	shared := filepath.Join(dir, "global/gad.db")
	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(shared, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		exe, db string
		refused bool
	}{
		{"repo/bin/gad", shared, true},
		{"repo/bin/gad", link, true},
		{"repo/bin/gad", filepath.Join(dir, "repo/own.db"), false},
		{"installed/gad", shared, false},
	} {
		env := Env{
			Getenv:     func(string) string { return "" },
			Executable: func() (string, error) { return filepath.Join(dir, c.exe), nil },
			Config:     &config.Resolved{GlobalDir: filepath.Join(dir, "global"), SharedDB: shared},
		}
		err := mayUpgrade(env, c.db, 1, 2)
		if (err != nil) != c.refused || (err != nil && !strings.Contains(err.Error(), "Only an installed gad may do that")) {
			t.Errorf("%s with %s: %v", c.exe, c.db, err)
		}
	}
}

// A prerelease leaves the shared database alone too, until it's as new as the gad: a release does the upgrade.
func TestPrereleaseDatabase(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	dir := t.TempDir()
	shared, other := filepath.Join(dir, "global/gad.db"), filepath.Join(dir, "other.db")
	env := Env{
		Stderr:     io.Discard,
		Getenv:     func(string) string { return "" },
		Executable: func() (string, error) { return filepath.Join(dir, "installed/gad"), nil },
		Config:     &config.Resolved{GlobalDir: filepath.Join(dir, "global"), SharedDB: shared},
	}
	open := func(v, db string) error {
		version = v
		st, err := openStore(env, db)
		if err != nil {
			return err
		}
		return st.Close()
	}
	const refusal = "To create it anyway: gad db migrate"
	for _, v := range []string{"v0.18.0-dev.1", "v0.18.0-rc.1"} {
		if err := open(v, shared); err == nil || !strings.Contains(err.Error(), refusal) {
			t.Errorf("%s creates the shared database: %v", v, err)
		}
		if err := open(v, other); err != nil {
			t.Errorf("%s with another database: %v", v, err)
		}
	}
	if err := open("v0.18.0", shared); err != nil {
		t.Fatal(err)
	}
	if err := open("v0.18.0-rc.1", shared); err != nil {
		t.Errorf("a prerelease with no migration to run: %v", err)
	}
	var refused *PrereleaseMigrationError
	if err := mayUpgrade(env, shared, 1, 2); !errors.As(err, &refused) || !strings.Contains(err.Error(), "To apply them, after a backup: gad db migrate") ||
		!strings.Contains(err.Error(), "gad update --version <a release>") {
		t.Errorf("a prerelease upgrades the shared database: %v", err)
	}
	// It names the release to go back to, once a check has found one.
	if err := (release.State{Latest: "v0.17.0"}).Save(env.Config.GlobalDir); err != nil {
		t.Fatal(err)
	}
	if err := mayUpgrade(env, shared, 1, 2); err == nil || !strings.Contains(err.Error(), "To go back instead: gad update --version 0.17.0") {
		t.Errorf("with a release known: %v", err)
	}
	version = "v0.18.0"
	if err := mayUpgrade(env, shared, 1, 2); err != nil {
		t.Errorf("a release upgrades it: %v", err)
	}
}

// Only a gad built in a checkout is refused creating the shared database, and only while it's missing.
func TestMayCreate(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"repo/.config/gad/config.toml", "repo/bin/gad", "installed/gad"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	shared := filepath.Join(dir, "global/gad.db")
	open := func(exe, db string) error { // db, with the gad at exe
		env := Env{
			Stderr:     io.Discard,
			Getenv:     func(string) string { return "" },
			Executable: func() (string, error) { return filepath.Join(dir, exe), nil },
			Config:     &config.Resolved{GlobalDir: filepath.Join(dir, "global"), SharedDB: shared},
		}
		st, err := openStore(env, db)
		if err != nil {
			return err
		}
		return st.Close()
	}
	refused := func(when, db string) {
		t.Helper()
		if err := open("repo/bin/gad", db); err == nil || !strings.Contains(err.Error(), "Only an installed gad may do that") {
			t.Errorf("%s: %v", when, err)
		}
	}
	refused("no directory", shared)
	t.Chdir(dir)
	refused("a relative path", "global/gad.db")
	if _, err := os.Stat(filepath.Dir(shared)); err == nil {
		t.Error("a refused create made the directory")
	}
	if err := os.MkdirAll(filepath.Dir(shared), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(filepath.Dir(shared), link); err != nil {
		t.Fatal(err)
	}
	refused("through a symlink", filepath.Join(link, "gad.db"))
	if err := os.WriteFile(shared, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	refused("an empty file", shared)

	// A SQLite file with no gad tables yet, as a create that was cut short leaves.
	empty, err := sql.Open("sqlite", shared)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := empty.Exec("PRAGMA user_version = 1"); err != nil {
		t.Fatal(err)
	}
	if err := empty.Close(); err != nil {
		t.Fatal(err)
	}
	refused("a database with no tables", shared)

	if err := open("repo/bin/gad", filepath.Join(dir, "repo/.config/gad/gad.db")); err != nil {
		t.Errorf("the checkout's own database: %v", err)
	}
	if err := open("installed/gad", shared); err != nil {
		t.Errorf("an installed gad: %v", err)
	}
	if err := open("repo/bin/gad", shared); err != nil {
		t.Errorf("once it exists: %v", err)
	}
}

// When gad can't tell where it was built, it leaves the shared database alone, and no other.
func TestBuiltInUnknown(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, f := range []string{"repo/.gad/config.toml", "repo/bin/gad", "global/gad.db"} { // .gad: not moved yet, an error
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	shared := filepath.Join(dir, "global/gad.db")
	env := Env{
		Getenv:     func(string) string { return "" },
		Executable: func() (string, error) { return filepath.Join(dir, "repo/bin/gad"), nil },
		Config:     &config.Resolved{GlobalDir: filepath.Join(dir, "global"), SharedDB: shared},
	}
	if mayCreate(env, shared) == nil || mayUpgrade(env, shared, 1, 2) == nil {
		t.Error("the shared database was allowed")
	}
	other := filepath.Join(dir, "repo/own.db")
	if err := errors.Join(mayCreate(env, other), mayUpgrade(env, other, 1, 2)); err != nil {
		t.Errorf("another database: %v", err)
	}
}

// TestServerInEffect: with a server in effect, a command that opens the database is refused rather than use this
// machine's, --db still names a local one, and config show names the server.
func TestServerInEffect(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	global := filepath.Join(base, "g")
	writeCfg(t, filepath.Join(global, "config.toml"), "[server]\nname = \"studio\"\n[servers.studio]\nurl = \"https://studio.example.com\"\n")
	env, _, errb := configEnv(t, global, base, nil)
	if code := Run(env, []string{"plans", "delete", "00000000-0000-7000-8000-000000000001", "--session", "human"}); code != ExitError {
		t.Fatalf("plans delete: exit %d, want %d: %s", code, ExitError, errb)
	}
	if !strings.Contains(errb.String(), "gad: plans delete isn't available through a server yet (gad config show names the server, studio)") {
		t.Errorf("stderr: %s", errb)
	}
	if _, err := os.Stat(filepath.Join(global, "gad.db")); !os.IsNotExist(err) {
		t.Errorf("a database was made on this machine: %v", err)
	}

	env, _, errb = configEnv(t, global, base, nil)
	if code := Run(env, []string{"plans", "list", "--db", filepath.Join(base, "own.db")}); code != ExitOK {
		t.Fatalf("plans list --db: exit %d: %s", code, errb)
	}

	env, out, errb := configEnv(t, global, base, nil)
	if code := Run(env, []string{"config", "show", "--json"}); code != ExitOK {
		t.Fatalf("config show: exit %d: %s", code, errb)
	}
	var got map[string]configShow
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if s := got["config"].Settings[config.KeyServer]; s != (configValue{"studio", "global"}) {
		t.Errorf("server.name = %+v", s)
	}
	if u := got["config"].Runtime.ServerURL; u != "https://studio.example.com" {
		t.Errorf("server_url = %q", u)
	}
}
