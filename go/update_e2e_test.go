package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"gad/internal/release/releasetest"
	"gad/internal/store"
)

// releaseBuilds are gads built as releases, by version. Each takes seconds to link, so tests share them.
var releaseBuilds = struct {
	sync.Mutex
	bins map[string][]byte
}{bins: map[string][]byte{}}

func releaseBuild(t *testing.T, version string) []byte {
	t.Helper()
	releaseBuilds.Lock()
	defer releaseBuilds.Unlock()
	if b, ok := releaseBuilds.bins[version]; ok {
		return b
	}
	bin := filepath.Join(t.TempDir(), "gad")
	if out, err := exec.Command("go", "build", "-ldflags", "-s -w -X gad/cli.version="+version, "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	b, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	releaseBuilds.bins[version] = b
	return b
}

// machine is a computer with an installed gad and a GitHub to update it from.
type machine struct {
	t    *testing.T
	gh   *releasetest.GitHub
	exe  string // the installed gad
	home string // its global directory
	cwd  string
	env  []string
}

func newMachine(t *testing.T, version string) *machine {
	t.Helper()
	dir := t.TempDir()
	m := &machine{t: t, gh: releasetest.New(t), exe: filepath.Join(dir, "bin", "gad"), home: filepath.Join(dir, "home"), cwd: filepath.Join(dir, "cwd")}
	for _, d := range []string{filepath.Dir(m.exe), m.home, m.cwd} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m.write(m.exe, string(releaseBuild(t, version)), 0o755)
	m.env = append(slices.DeleteFunc(gadEnv(t), func(kv string) bool {
		return strings.HasPrefix(kv, "GAD_DELEGATED=") || strings.HasPrefix(kv, "GAD_DB=") || strings.HasPrefix(kv, "CI=")
	}), "GAD_HOME="+m.home, "HOME="+dir, "GAD_GITHUB_API_URL="+m.gh.URL, "GH_TOKEN="+releasetest.Token,
		"CI=1") // no automatic updates, unless the test asks for them
	return m
}

func (m *machine) write(path, content string, mode os.FileMode) {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) run(args ...string) (stdout, stderr string, code int) {
	m.t.Helper()
	return m.runExe(m.exe, args...)
}

func (m *machine) runExe(exe string, args ...string) (stdout, stderr string, code int) {
	m.t.Helper()
	cmd := exec.Command(exe, args...)
	cmd.Dir, cmd.Env = m.cwd, m.env
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		m.t.Fatal(err)
	}
	return out.String(), errb.String(), cmd.ProcessState.ExitCode()
}

// installed fails the test unless the installed gad is the one built as version, with nothing beside it.
func (m *machine) installed(version string) {
	m.t.Helper()
	if b, err := os.ReadFile(m.exe); err != nil || !bytes.Equal(b, releaseBuild(m.t, version)) {
		m.t.Errorf("the installed gad isn't %s (%v)", version, err)
	}
	if files, err := os.ReadDir(filepath.Dir(m.exe)); err != nil || len(files) != 1 {
		m.t.Errorf("%s holds %v (%v), want only gad", filepath.Dir(m.exe), files, err)
	}
}

type updateOutput struct {
	From, To, Exe string
	Updated       bool
}

func (m *machine) update(want updateOutput, stderr string, args ...string) {
	m.t.Helper()
	out, errs, code := m.run(append([]string{"update", "--json"}, args...)...) // the outcome's text goes to stderr
	var got updateOutput
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != 0 {
		m.t.Fatalf("gad update %v: exit %d\n%s%s", args, code, out, errs)
	}
	want.Exe = got.Exe // /var is /private/var on macOS
	if got != want || filepath.Base(got.Exe) != "gad" || !strings.Contains(errs, stderr) {
		m.t.Errorf("gad update %v: got %+v, want %+v; stderr %q, want %q in it", args, got, want, errs, stderr)
	}
}

func TestUpdate(t *testing.T) {
	t.Parallel()
	m := newMachine(t, "v0.2.0")
	m.gh.Publish(t, "v0.2.0", releaseBuild(t, "v0.2.0"))
	m.update(updateOutput{From: "v0.2.0", To: "v0.2.0"}, "is the latest release")
	if out, errs, code := m.run("update", "--check"); code != 0 || out != "this gad, v0.2.0, is the latest release\n" || errs != "" {
		t.Errorf("gad update --check as text: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
	m.update(updateOutput{From: "v0.2.0", To: "v0.3.0"}, "To install it: gad update", "--check")
	m.installed("v0.2.0")
	m.update(updateOutput{From: "v0.2.0", To: "v0.3.0", Updated: true}, "updated gad from v0.2.0 to v0.3.0")
	m.installed("v0.3.0")
	m.update(updateOutput{From: "v0.3.0", To: "v0.3.0"}, "already is v0.3.0", "--version", "0.3.0")
	m.update(updateOutput{From: "v0.3.0", To: "v0.2.0", Updated: true}, "refuses a database that v0.3.0 has upgraded", "--version", "v0.2.0")
	m.installed("v0.2.0")
}

// TestUpdateAnyway: `gad update` works where other commands don't, or go to another gad.
func TestUpdateAnyway(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(m *machine)
		warns string
	}{
		{"in a checkout with its own gad", func(m *machine) {
			m.write(filepath.Join(m.cwd, ".config/gad/config.toml"), "[binary]\npath = \"bin/gad\"\n", 0o600)
			m.write(filepath.Join(m.cwd, "bin/gad"), "#!/bin/sh\necho handed over\n", 0o755)
			m.write(filepath.Join(m.home, "config.toml"), fmt.Sprintf("[delegation]\ntrusted_dirs = [%q]\n", m.cwd), 0o600)
			if out, _, _ := m.run("plans", "list"); out != "handed over\n" {
				m.t.Fatalf("plans list wasn't handed over: %q", out)
			}
		}, ""},
		{"with a config key it doesn't know", func(m *machine) {
			m.write(filepath.Join(m.home, "config.toml"), "[future]\nkey = 1\n", 0o600)
			if _, _, code := m.run("plans", "list"); code == 0 {
				m.t.Fatal("plans list took an unknown key")
			}
		}, "unknown key future"},
		{"with a database it can't read", func(m *machine) {
			m.write(filepath.Join(m.home, "gad.db"), "not a database", 0o600)
			if _, _, code := m.run("plans", "list"); code == 0 {
				m.t.Fatal("plans list read a broken database")
			}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMachine(t, "v0.2.0")
			m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
			tc.setup(m)
			m.update(updateOutput{From: "v0.2.0", To: "v0.3.0", Updated: true}, tc.warns)
			m.installed("v0.3.0")
		})
	}
}

// TestUpdateRefuses: only an installed release is replaced, and a failure leaves it as it was.
func TestUpdateRefuses(t *testing.T) {
	t.Parallel()
	fails := func(m *machine, want string, args ...string) {
		m.t.Helper()
		if out, errs, code := m.run(append([]string{"update"}, args...)...); code == 0 || out != "" || !strings.Contains(errs, want) {
			m.t.Errorf("gad update %v: exit %d, stdout %q, stderr %q; want %q", args, code, out, errs, want)
		}
	}
	t.Run("in a checkout", func(t *testing.T) {
		m := newMachine(t, "v0.2.0")
		m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
		m.write(filepath.Join(filepath.Dir(filepath.Dir(m.exe)), ".config/gad/config.toml"), "", 0o600)
		// HOME is above the checkout, or it wouldn't be taken for one.
		m.env = append(m.env, "HOME="+t.TempDir())
		fails(m, "belongs to the checkout")
		m.installed("v0.2.0")
	})
	t.Run("a build from source", func(t *testing.T) {
		m := newMachine(t, "v0.2.0")
		m.exe = buildGad(t)
		fails(m, "is a build from source")
	})
	t.Run("a bad release", func(t *testing.T) {
		m := newMachine(t, "v0.2.0")
		m.gh.Corrupt()
		m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
		fails(m, "checksum mismatch")
		fails(m, "can't read release v0.9.0", "--version", "0.9.0")
		fails(m, "want a release", "--version", "main")
		fails(m, "takes no --version", "--check", "--version", "0.3.0")
		fails(m, "takes no arguments", "0.3.0")
		m.installed("v0.2.0")
	})
}

// TestUpdateChannel: on the rc channel, gad update installs the newest rc of the repo named for them, and goes on to the
// release once it's out; it never takes a dev build. On the release channel, it takes neither.
func TestUpdateChannel(t *testing.T) {
	t.Parallel()
	const dev = "acme/gad-dev"
	m := newMachine(t, "v0.2.0")
	m.gh.Publish(t, "v0.2.0", releaseBuild(t, "v0.2.0"))
	m.gh.Private(dev)
	m.gh.PublishIn(t, dev, "v0.3.0-rc.1", releaseBuild(t, "v0.3.0-rc.1"))
	m.gh.PublishIn(t, dev, "v0.3.0-dev.2", releaseBuild(t, "v0.3.0-dev.2"))

	m.update(updateOutput{From: "v0.2.0", To: "v0.2.0"}, "is the latest release")
	m.installed("v0.2.0")

	m.write(filepath.Join(m.home, "config.toml"), "[update]\nchannel = \"rc\"\nrc_repo = \""+dev+"\"\n", 0o600)
	m.update(updateOutput{From: "v0.2.0", To: "v0.3.0-rc.1"}, "gad v0.3.0-rc.1 (from "+dev+") is out", "--check")
	m.update(updateOutput{From: "v0.2.0", To: "v0.3.0-rc.1", Updated: true}, "updated gad from v0.2.0 to v0.3.0-rc.1 (from "+dev+")")
	m.installed("v0.3.0-rc.1")
	// Each channel's builds, from its repo: dev's is gad's own, which has none.
	wantAll := "release, from " + releasetest.Repo + ":\n  0.2.0\n" +
		"rc, from " + dev + " (this machine's channel):\n  0.3.0-rc.1  (this gad)\n" +
		"dev, from " + releasetest.Repo + ":\n  none\n"
	if out, errs, code := m.run("version", "--list"); code != 0 || out != wantAll {
		t.Errorf("gad version --list: exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, errs, out, wantAll)
	}
	if out, errs, code := m.run("version", "--list", "rc", "--json"); code != 0 ||
		!strings.Contains(out, `"sources": [
    {
      "channel": "rc",
      "repo": "`+dev+`",
      "builds": [
        {
          "version": "0.3.0-rc.1",
          "installed": true`) || strings.Contains(out, `"release"`) {
		t.Errorf("gad version --list rc --json: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	if out, _, _ := m.run("version"); !strings.Contains(out, "Channel: rc, with builds from "+dev) {
		t.Errorf("gad version: %q", out)
	}

	m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
	m.update(updateOutput{From: "v0.3.0-rc.1", To: "v0.3.0", Updated: true}, "updated gad from v0.3.0-rc.1 to v0.3.0\n")
	m.installed("v0.3.0")

	m.write(filepath.Join(m.home, "config.toml"), "[update]\nchannel = \"dev\"\ndev_repo = \""+dev+"\"\n", 0o600)
	m.update(updateOutput{From: "v0.3.0", To: "v0.3.0"}, "is the newest build on the dev channel") // dev.2 is older than v0.3.0

	// Without a token, the private repo can't be read, and gad says so.
	m.env = append(slices.DeleteFunc(m.env, func(kv string) bool { return strings.HasPrefix(kv, "GH_TOKEN=") }), "PATH="+t.TempDir())
	if _, errs, code := m.run("update", "--version", "0.3.0-dev.2"); code == 0 || !strings.Contains(errs, "gh auth login") {
		t.Errorf("without a token: exit %d, stderr %q", code, errs)
	}
	// The other channels are still listed, and the command fails for the one it can't read.
	out, errs, code := m.run("version", "--list")
	if code != 1 || !strings.Contains(out, "  0.3.0  (this gad)\n") || !strings.Contains(out, "dev, from "+dev+" (this machine's channel):\n  can't be read") ||
		!strings.Contains(errs, "the dev channel: ") || !strings.Contains(errs, "gh auth login") {
		t.Errorf("--list without a token: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	if out, errs, code := m.run("version", "--list", "dev", "--json"); code != 1 || !strings.Contains(errs, "gh auth login") ||
		!strings.Contains(out, `"channel": "dev"`) || !strings.Contains(out, `"error": "can't list the releases of `+dev) {
		t.Errorf("--list dev without a token: exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

// olderSharedDB makes the machine's shared database one migration short of this code's, and returns both versions.
func (m *machine) olderSharedDB() (have, known int64) {
	m.t.Helper()
	db, err := sql.Open("sqlite", store.DSN(filepath.Join(m.home, "gad.db")))
	if err != nil {
		m.t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck // a test's database
	p, err := store.NewProvider(db)
	if err != nil {
		m.t.Fatal(err)
	}
	sources := p.ListSources()
	have, known = sources[len(sources)-2].Version, sources[len(sources)-1].Version
	if _, err := p.UpTo(context.Background(), have); err != nil {
		m.t.Fatal(err)
	}
	return have, known
}

func (m *machine) dbVersion() int64 {
	m.t.Helper()
	v, _, err := store.Version(context.Background(), filepath.Join(m.home, "gad.db"))
	if err != nil {
		m.t.Fatal(err)
	}
	return v
}

// TestUpdateMigrates: gad update migrates the shared database after installing a release, with a backup; after a
// prerelease it leaves it alone and says to run gad db migrate, which the prerelease's commands also say until then.
func TestUpdateMigrates(t *testing.T) {
	t.Parallel()
	t.Run("a release", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t, "v0.2.0")
		have, known := m.olderSharedDB()
		// A relative GAD_HOME: the new gad, run elsewhere, still migrates this one's shared database.
		rel, err := filepath.Rel(m.cwd, m.home)
		if err != nil {
			t.Fatal(err)
		}
		m.env = append(slices.DeleteFunc(m.env, func(kv string) bool { return strings.HasPrefix(kv, "GAD_HOME=") }), "GAD_HOME="+rel)
		m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
		m.update(updateOutput{From: "v0.2.0", To: "v0.3.0", Updated: true},
			fmt.Sprintf("migrated the shared database from version %d to %d. The backup from before is migration-", have, known))
		if v := m.dbVersion(); v != known {
			t.Errorf("database at %d, want %d", v, known)
		}
	})
	t.Run("a prerelease", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t, "v0.2.0")
		have, known := m.olderSharedDB()
		m.gh.Publish(t, "v0.3.0-rc.1", releaseBuild(t, "v0.3.0-rc.1"))
		m.update(updateOutput{From: "v0.2.0", To: "v0.3.0-rc.1", Updated: true},
			fmt.Sprintf("v0.3.0-rc.1 needs database version %d, and the shared database is at %d", known, have), "--version", "0.3.0-rc.1")
		if v := m.dbVersion(); v != have {
			t.Errorf("database at %d, want it left at %d", v, have)
		}
		if _, errs, code := m.run("tasks", "next", "x"); code == 0 || !strings.Contains(errs, "To apply them, after a backup: gad db migrate") {
			t.Errorf("a command before gad db migrate: exit %d, %s", code, errs)
		}
		if out, errs, code := m.run("db", "migrate"); code != 0 || !strings.Contains(out, fmt.Sprintf("from version %d to %d", have, known)) {
			t.Errorf("gad db migrate: exit %d, %s%s", code, out, errs)
		}
		if v := m.dbVersion(); v != known {
			t.Errorf("database at %d after gad db migrate, want %d", v, known)
		}
	})
}
