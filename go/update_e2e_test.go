package main

import (
	"bytes"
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
