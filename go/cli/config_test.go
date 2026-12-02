package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/config"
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
	base := t.TempDir()
	global, repo := filepath.Join(base, "g"), filepath.Join(base, "repo")
	writeCfg(t, filepath.Join(global, "config.toml"), "[log]\nlevel = \"warn\"\n")
	writeCfg(t, filepath.Join(repo, ".gad", "config.toml"), "[db]\npath = \".gad/gad.db\"\n")
	env, out, errb := configEnv(t, global, repo, map[string]string{"GAD_ACTOR": "me", "GAD_DELEGATED_FROM": "/usr/bin/gad"})
	if code := Run(env, []string{"config", "show"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var got map[string]configShow
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	c := got["config"]
	if c.RepoRoot != repo || c.DelegatedFrom != "/usr/bin/gad" || c.LogDir != filepath.Join(global, "logs") {
		t.Errorf("show = %+v", c)
	}
	for k, want := range map[string]configValue{
		config.KeyDBPath:       {filepath.Join(repo, ".gad", "gad.db"), "repo"},
		config.KeyLogLevel:     {"warn", "global"},
		config.KeyActor:        {"me", "env:GAD_ACTOR"},
		config.KeyBinaryPath:   {"", "unset"},
		config.KeyLogMaxSizeMB: {float64(5), "default"},
		config.KeyStaleDays:    {float64(14), "default"},
	} {
		if got := c.Values[k]; got != want {
			t.Errorf("%s = %+v, want %+v", k, got, want)
		}
	}
}

func TestConfigInit(t *testing.T) {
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
	if code := Run(env, []string{"config", "init"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(out.String(), `"kept": []`) {
		t.Errorf("first init kept something: %s", out)
	}
	// A second init rewrites the example and keeps config.toml.
	writeCfg(t, filepath.Join(global, "config.toml"), "# mine\n")
	out.Reset()
	if code := Run(env, []string{"config", "init"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if b, _ := os.ReadFile(filepath.Join(global, "config.toml")); string(b) != "# mine\n" {
		t.Errorf("config.toml overwritten: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(global, "config.example.toml")); string(b) != config.Example {
		t.Error("config.example.toml isn't the example")
	}

	// --repo writes at the git root, then refuses to replace it.
	if code := Run(env, []string{"config", "init", "--repo"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".gad", "config.toml")); string(b) != config.RepoExample {
		t.Error("repo config isn't the repo example")
	}
	if code := Run(env, []string{"config", "init", "--repo"}); code != ExitError || !strings.Contains(errb.String(), "already exists") {
		t.Errorf("second --repo: exit %d, stderr %s", code, errb)
	}
}

func TestConfigLogs(t *testing.T) {
	global := t.TempDir()
	var lines []string
	for i := range 100 {
		lines = append(lines, `{"n":`+string(rune('0'+i%10))+`}`)
	}
	writeCfg(t, filepath.Join(global, "logs", "gad.log"), strings.Join(lines, "\n")+"\n")
	env, out, errb := configEnv(t, global, t.TempDir(), nil)
	if code := Run(env, []string{"config", "logs"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if got := strings.Split(strings.TrimSpace(out.String()), "\n"); len(got) != 50 || got[49] != lines[99] || got[0] != lines[50] {
		t.Errorf("got %d lines: first %q, last %q", len(got), got[0], got[len(got)-1])
	}
	out.Reset()
	if code := Run(env, []string{"config", "logs", "-n", "3"}); code != ExitOK || strings.Count(out.String(), "\n") != 3 {
		t.Errorf("-n 3: exit %d, %q", code, out)
	}
}

// TestConfigCommandsTakeDB: every command takes --db, config ones included (they ignore it).
func TestConfigCommandsTakeDB(t *testing.T) {
	env, _, errb := configEnv(t, t.TempDir(), t.TempDir(), nil)
	if code := Run(env, []string{"config", "show", "--db", "other.db"}); code != ExitOK {
		t.Fatalf("config show --db: exit %d: %s", code, errb)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }

// TestConfigInitSavedButOutputFailed: the files are written, so a failed stdout is ExitSaved.
func TestConfigInitSavedButOutputFailed(t *testing.T) {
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
