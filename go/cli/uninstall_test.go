package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/service"
)

// uninstall runs gad uninstall on the fixture's machine, whose gad and database are files.
func (f *daemonFixture) uninstall(args ...string) (code int, stdout, stderr string) {
	f.t.Helper()
	args = append([]string{"uninstall"}, args...)
	var out, errb bytes.Buffer
	code = Run(f.installedEnv(args, &out, &errb), args)
	return code, out.String(), errb.String()
}

func (f *daemonFixture) installedEnv(args []string, stdout, stderr io.Writer) Env {
	f.t.Helper()
	getenv := func(k string) string {
		switch k {
		case "GAD_HOME":
			return f.global
		case "HOME":
			return filepath.Dir(f.global)
		}
		return f.env[k]
	}
	cfg, warning, err := DaemonConfig(getenv, args)
	if err != nil {
		f.t.Fatal(err)
	}
	if (warning != "") != f.badConfig {
		f.t.Errorf("%v: warning %q", args, warning)
	}
	return Env{
		Stdin: strings.NewReader(""), Stdout: stdout, Stderr: stderr, Getenv: getenv, Config: cfg,
		Executable: func() (string, error) { return f.exe, nil },
		Services: func() (*service.Manager, error) {
			return service.New("darwin", filepath.Dir(f.global), 501, getenv, f.launchctl)
		},
	}
}

func newInstalled(t *testing.T) *daemonFixture {
	t.Helper()
	f := newDaemonFixture(t)
	f.ports = "[serve]\nport = " + freePort(t) + "\napi_port = " + f.apiPort + "\n" // this machine's own gad serve may have the usual ones
	writeCfg(t, filepath.Join(f.global, "config.toml"), f.ports)
	writeCfg(t, f.exe, "gad")
	writeCfg(t, filepath.Join(f.global, "gad.db"), "plans")
	writeCfg(t, filepath.Join(f.global, "logs", "gad.log"), "{}\n")
	return f
}

// there fails the test unless the gad, its service file and its global directory are there, or not, as said.
func (f *daemonFixture) there(exe, daemon, global bool) {
	f.t.Helper()
	for path, want := range map[string]bool{f.exe: exe, f.plist: daemon, filepath.Join(f.global, "gad.db"): global, f.global: global} {
		if got, err := anythingAt(path); err != nil || got != want {
			f.t.Errorf("%s is there: %v (%v), want %v", path, got, err, want)
		}
	}
}

func TestUninstall(t *testing.T) {
	t.Run("keeps the config folder", func(t *testing.T) {
		f := newInstalled(t)
		if code, _, _, stderr := f.run("start", "--port", freePort(t)); code != ExitOK {
			t.Fatal(stderr)
		}
		code, out, stderr := f.uninstall("--dry-run")
		if code != ExitOK || !strings.Contains(out, "would remove the daemon") || !strings.Contains(out, "would leave "+f.global) || !strings.Contains(out, "nothing removed") {
			t.Errorf("dry run: exit %d\n%s%s", code, out, stderr)
		}
		f.there(true, true, true)
		code, out, stderr = f.uninstall()
		if code != ExitOK || !strings.Contains(out, "removed the daemon\nremoved "+f.exe+"\nleft "+f.global) || !strings.Contains(out, "rm -rf '"+f.global+"'") {
			t.Errorf("exit %d\n%s%s", code, out, stderr)
		}
		f.there(false, false, true)
	})
	t.Run("all", func(t *testing.T) {
		f := newInstalled(t)
		if code, _, _, stderr := f.run("start", "--port", freePort(t)); code != ExitOK {
			t.Fatal(stderr)
		}
		code, out, stderr := f.uninstall("--all", "--dry-run")
		if code != ExitOK || !strings.Contains(out, "would delete "+f.global) {
			t.Errorf("dry run: exit %d\n%s%s", code, out, stderr)
		}
		f.there(true, true, true)
		code, out, stderr = f.uninstall("--all", "--yes", "--json")
		var r uninstallResult
		if err := json.Unmarshal([]byte(out), &r); err != nil || code != ExitOK || !r.Daemon || !r.ConfigRemoved || r.ConfigDir != f.global || r.DB != "" {
			t.Errorf("exit %d, %+v, %v\n%s", code, r, err, stderr)
		}
		f.there(false, false, false)
	})
	t.Run("a config it can't read", func(t *testing.T) {
		f := newInstalled(t)
		writeCfg(t, filepath.Join(f.global, "config.toml"), "nope = 1\n")
		f.badConfig = true
		if code, _, stderr := f.uninstall(); code != ExitOK {
			t.Errorf("exit %d: %s", code, stderr)
		}
		f.there(false, false, true)
	})
	t.Run("all, with no plans", func(t *testing.T) {
		f := newInstalled(t)
		if err := os.Remove(filepath.Join(f.global, "gad.db")); err != nil {
			t.Fatal(err)
		}
		if code, _, stderr := f.uninstall("--all"); code != ExitOK {
			t.Errorf("exit %d: %s", code, stderr)
		}
		f.there(false, false, false)
	})
	t.Run("a database elsewhere", func(t *testing.T) {
		f := newInstalled(t)
		db := filepath.Join(t.TempDir(), "mine.db")
		writeCfg(t, db, "plans")
		writeCfg(t, filepath.Join(f.global, "config.toml"), "[db]\npath = \""+db+"\"\n"+f.ports)
		code, out, stderr := f.uninstall("--all", "--yes")
		if code != ExitOK || !strings.Contains(out, "left the database with your plans, "+db) || strings.Contains(out, "and the database") {
			t.Errorf("exit %d\n%s%s", code, out, stderr)
		}
		if ok, err := anythingAt(db); !ok {
			t.Errorf("the database is gone: %v", err)
		}
		f.there(false, false, false)
	})
	t.Run("backups elsewhere", func(t *testing.T) {
		f := newInstalled(t)
		folder := t.TempDir()
		writeCfg(t, filepath.Join(f.global, "config.toml"), "[db]\nbackup_folder = \""+folder+"\"\n"+f.ports)
		code, out, stderr := f.uninstall("--all", "--yes")
		if code != ExitOK || !strings.Contains(out, "left the backups in "+folder) {
			t.Errorf("exit %d\n%s%s", code, out, stderr)
		}
		if ok, err := anythingAt(folder); !ok {
			t.Errorf("the backups are gone: %v", err)
		}
		f.there(false, false, false)
	})
}

// TestUninstallRefuses: whatever it refuses, everything is still there.
func TestUninstallRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		setup func(t *testing.T, f *daemonFixture)
		want  string
	}{
		"an argument":    {[]string{"all"}, nil, "takes no arguments"},
		"plans":          {[]string{"--all"}, nil, "gad has gad.db. Nothing is removed"},
		"yes by itself":  {[]string{"--yes"}, nil, "--yes is for --all"},
		"a source build": {nil, func(*testing.T, *daemonFixture) { version = "v0.0.0-20261212190439-99d67cf9fb6d" }, "isn't an installed release"},
		"a gad serve": {[]string{"--all", "--yes"}, func(t *testing.T, f *daemonFixture) {
			f.srv = append(f.srv, serveVersion(t, 7, f.apiPort))
			f.plistless(t)
		}, "a gad serve is running on port"},
		"a gad serve on this shell's port": {[]string{"--all", "--yes"}, func(t *testing.T, f *daemonFixture) {
			f.env["GAD_API_PORT"] = freePort(t)
			f.srv = append(f.srv, serveVersion(t, 7, f.env["GAD_API_PORT"]))
			f.plistless(t)
		}, "a gad serve is running on port"},
		"a database by another name": {[]string{"--all"}, func(t *testing.T, f *daemonFixture) {
			writeCfg(t, filepath.Join(f.global, "plans.sqlite"), "plans")
		}, "gad has gad.db, plans.sqlite. Nothing"},
		"a config it can't read": {[]string{"--all", "--yes"}, func(t *testing.T, f *daemonFixture) {
			writeCfg(t, filepath.Join(f.global, "config.toml"), "nope = 1\n")
			f.badConfig = true
		}, "--all needs a config it can read"},
		"the daemon starting": {nil, func(t *testing.T, f *daemonFixture) {
			m, err := service.New("darwin", filepath.Dir(f.global), 501, os.Getenv, f.launchctl)
			if err != nil {
				t.Fatal(err)
			}
			unlock, err := m.Lock()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(unlock)
		}, "another gad is starting or stopping the daemon"},
		"a checkout's own folder": {[]string{"--all", "--yes"}, func(t *testing.T, f *daemonFixture) {
			root := t.TempDir()
			writeCfg(t, filepath.Join(root, ".git"), "gitdir: x") // a worktree's
			if err := os.Mkdir(filepath.Join(root, ".config"), 0o700); err != nil {
				t.Fatal(err)
			}
			to := filepath.Join(root, ".config", "gad")
			if err := os.Rename(f.global, to); err != nil {
				t.Fatal(err)
			}
			f.global = to
		}, "it belongs to the checkout"},
		"another folder": {[]string{"--all"}, func(t *testing.T, f *daemonFixture) { f.move(t, "Documents") }, "isn't named gad"},
		"a checkout": {[]string{"--all"}, func(t *testing.T, f *daemonFixture) {
			writeCfg(t, filepath.Join(f.global, ".git", "HEAD"), "x")
		}, "a git checkout"},
		"a link": {[]string{"--all"}, func(t *testing.T, f *daemonFixture) {
			to := filepath.Join(t.TempDir(), "gad")
			if err := os.Rename(f.global, to); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(to, f.global); err != nil {
				t.Fatal(err)
			}
		}, "a link to another folder"},
		"gad in the folder": {[]string{"--all"}, func(t *testing.T, f *daemonFixture) {
			f.exe = filepath.Join(f.global, "bin", "gad")
			writeCfg(t, f.exe, "gad")
		}, "the gad program is in it"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newInstalled(t)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			code, out, stderr := f.uninstall(tc.args...)
			if code == ExitOK || out != "" || !strings.Contains(stderr, tc.want) {
				t.Errorf("exit %d, want %q\n%s%s", code, tc.want, out, stderr)
			}
			f.there(true, false, true)
		})
	}
}

// TestUninstallNoConfig: a plain uninstall leaves no folder where there was none, and one that another gad makes
// meanwhile stays.
func TestUninstallNoConfig(t *testing.T) {
	for _, meanwhile := range []bool{false, true} {
		f := newInstalled(t)
		if err := os.RemoveAll(f.global); err != nil {
			t.Fatal(err)
		}
		env := f.installedEnv([]string{"uninstall"}, io.Discard, io.Discard)
		if meanwhile {
			writeCfg(t, filepath.Join(f.global, "gad.db"), "plans")
		}
		if code := env.uninstall(t.Context(), nil, f.exe, f.exe, uninstallResult{}); code != ExitOK {
			t.Errorf("exit %d", code)
		}
		f.there(false, false, meanwhile)
	}
}

// plistless has launchd answer as it does with no daemon, although a gad serve runs.
func (f *daemonFixture) plistless(t *testing.T) {
	t.Helper()
	srv := f.srv
	f.srv = nil
	t.Cleanup(func() {
		for _, s := range srv {
			_ = s.Close()
		}
	})
}

// move gives the global directory another name.
func (f *daemonFixture) move(t *testing.T, name string) {
	t.Helper()
	to := filepath.Join(filepath.Dir(f.global), name)
	if err := os.Rename(f.global, to); err != nil {
		t.Fatal(err)
	}
	f.global = to
}
