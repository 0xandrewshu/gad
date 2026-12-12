package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gad/internal/release"
	"gad/internal/service"
)

const updatedNotice = "updated gad to v0.3.0 (was v0.2.0)"

// autoMachine is a machine whose gad updates itself.
func autoMachine(t *testing.T, version string) *machine {
	t.Helper()
	m := newMachine(t, version)
	m.env = append(m.env, "CI=")
	return m
}

// settled waits for a background update that has started or is about to, and returns what it left. Each test
// that starts one ends with it, so that nothing writes to a directory that's being removed.
func (m *machine) settled(done func(release.State) bool) release.State {
	m.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		// Not the lock first: an update that starts while this has it gives up, as if another gad were updating.
		if !done(release.LoadState(m.home)) {
			continue
		}
		unlock, err := release.Lock(m.home, m.exe)
		if err != nil {
			continue
		}
		s := release.LoadState(m.home)
		unlock()
		if done(s) {
			return s
		}
	}
	m.t.Fatalf("the background update didn't finish: %+v", release.LoadState(m.home))
	return release.State{}
}

func checked(s release.State) bool { return !s.CheckedAt.IsZero() }

// quiet waits long enough for a background update to have started, and fails if one asked GitHub anything
// beyond the lookups that were expected.
func (m *machine) quiet(lookups int) {
	m.t.Helper()
	time.Sleep(500 * time.Millisecond)
	if got, _ := m.gh.Requests(); got != lookups {
		m.t.Errorf("GitHub was asked %d times, want %d", got, lookups)
	}
}

// TestAutoUpdate: a command doesn't wait for the update it starts, and the next one is the new gad and says so once.
func TestAutoUpdate(t *testing.T) {
	t.Parallel()
	m := autoMachine(t, "v0.2.0")
	m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
	answer := m.gh.Hold()
	defer answer()

	out, errs, code := m.run("plans", "list") // returns only once nothing holds its output
	if code != 0 || !strings.Contains(out, `"plans"`) || strings.Contains(errs, "updat") {
		t.Fatalf("exit %d: %s%s", code, out, errs)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if n, _ := m.gh.Requests(); n > 0 {
			break // it has started, and waits for GitHub
		}
		if time.Now().After(deadline) {
			t.Fatalf("the background update never asked GitHub: %+v", release.LoadState(m.home))
		}
	}
	if _, errs, code := m.run("update"); code != 1 || !strings.Contains(errs, "another gad is updating") {
		t.Errorf("gad update meanwhile: exit %d: %s", code, errs)
	}
	m.installed("v0.2.0")
	answer()
	s := m.settled(func(s release.State) bool { return checked(s) && s.Error == "" })
	if s.Latest != "v0.3.0" {
		t.Errorf("state %+v", s)
	}
	m.installed("v0.3.0")

	first, errs1, _ := m.run("plans", "list")
	second, errs2, _ := m.run("plans", "list")
	if !strings.Contains(errs1, updatedNotice) || strings.Contains(errs2, "updated") || first != second {
		t.Errorf("after the update, stderr was %q and then %q", errs1, errs2)
	}
	m.quiet(1)
}

// TestAutoUpdateOnce: many commands at once download one archive.
func TestAutoUpdateOnce(t *testing.T) {
	t.Parallel()
	m := autoMachine(t, "v0.2.0")
	m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
	m.run("config", "show") // starts one, too
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, errs, code := m.run("config", "show"); code != 0 {
				t.Errorf("exit %d: %s", code, errs)
			}
		})
	}
	wg.Wait()
	m.settled(func(s release.State) bool { return checked(s) && s.Error == "" })
	m.quiet(1)
	if _, archives := m.gh.Requests(); archives != 1 {
		t.Errorf("%d downloads, want 1", archives)
	}
	m.installed("v0.3.0")
}

// TestAutoUpdateInCheckout: the installed gad updates also when it hands the command to a repo's own build.
func TestAutoUpdateInCheckout(t *testing.T) {
	t.Parallel()
	m := autoMachine(t, "v0.2.0")
	m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
	m.write(filepath.Join(m.cwd, ".config/gad/config.toml"), "[binary]\npath = \"bin/gad\"\n", 0o600)
	m.write(filepath.Join(m.cwd, "bin/gad"), "#!/bin/sh\necho handed over\n", 0o755)
	// A key that only a newer gad knows doesn't stop it.
	m.write(filepath.Join(m.home, "config.toml"), fmt.Sprintf("[delegation]\ntrusted_dirs = [%q]\n[future]\nx = 1\n", m.cwd), 0o600)
	if out, errs, _ := m.run("plans", "list"); out != "handed over\n" {
		t.Fatalf("stdout %q, stderr %q", out, errs)
	}
	m.settled(func(s release.State) bool { return checked(s) && s.Error == "" })
	m.installed("v0.3.0")
	if out, errs, _ := m.run("plans", "list"); out != "handed over\n" || !strings.Contains(errs, updatedNotice) {
		t.Errorf("stdout %q, stderr %q", out, errs)
	}
}

// TestNoAutoUpdate: nobody asks GitHub when the user, CI or the kind of build says not to.
func TestNoAutoUpdate(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(m *machine){
		"auto = false": func(m *machine) {
			m.write(filepath.Join(m.home, "config.toml"), "[update]\nauto = false\n", 0o600)
		},
		"a config that can't be read": func(m *machine) {
			m.write(filepath.Join(m.home, "config.toml"), "[update\n", 0o600)
		},
		"CI":                  func(m *machine) { m.env = append(m.env, "CI=true") },
		"a build from source": func(m *machine) { m.exe = buildGad(m.t) },
		"a directory it can't write": func(m *machine) {
			dir := filepath.Dir(m.exe)
			if os.Geteuid() == 0 {
				m.t.Skip("root can write anywhere")
			}
			if err := os.Chmod(dir, 0o500); err != nil {
				m.t.Fatal(err)
			}
			m.t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := autoMachine(t, "v0.2.0")
			m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
			setup(m)
			m.run("config", "show")
			m.quiet(0)
		})
	}
	t.Run("the daemon", func(t *testing.T) { // nor does it take the notice, which nobody would see
		m := autoMachine(t, "v0.2.0")
		m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
		if err := release.LeaveNotice(m.home, updatedNotice); err != nil {
			t.Fatal(err)
		}
		env := m.env
		m.env = append(slices.Clone(env), service.EnvDaemon+"=1")
		if _, errs, _ := m.run("config", "show"); strings.Contains(errs, "updated") {
			t.Errorf("stderr %q", errs)
		}
		m.quiet(0)
		m.env = append(slices.Clone(env), "CI=true")
		if _, errs, _ := m.run("config", "show"); !strings.Contains(errs, updatedNotice) {
			t.Errorf("the next command's stderr: %q", errs)
		}
	})
	t.Run("version", func(t *testing.T) {
		m := autoMachine(t, "v0.2.0")
		m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
		m.run("version")
		m.quiet(1) // the upgrade check asks, but doesn't start an update
	})
	t.Run("checked less than check_hours ago", func(t *testing.T) {
		m := autoMachine(t, "v0.2.0")
		m.gh.Publish(t, "v0.2.0", releaseBuild(t, "v0.2.0"))
		m.run("config", "show")
		m.settled(func(s release.State) bool { return checked(s) && s.Error == "" })
		m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
		m.run("config", "show")
		m.quiet(1)
		m.installed("v0.2.0")
	})
}

// TestAutoUpdateFails: the command says nothing, the reason is kept, and the next one doesn't try again at once.
func TestAutoUpdateFails(t *testing.T) {
	t.Parallel()
	m := autoMachine(t, "v0.2.0")
	m.gh.Corrupt()
	m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
	m.run("config", "show")
	s := m.settled(func(s release.State) bool { return strings.Contains(s.Error, "checksum mismatch") })
	if s.Latest != "v0.3.0" {
		t.Errorf("state %+v", s)
	}
	if _, errs, code := m.run("config", "show"); code != 0 || errs != "" {
		t.Errorf("exit %d, stderr %q", code, errs)
	}
	m.quiet(1)
	m.installed("v0.2.0")
	if log, err := os.ReadFile(filepath.Join(m.home, "logs", "gad.log")); err != nil || !strings.Contains(string(log), "checksum mismatch") {
		t.Errorf("the log doesn't have it (%v)", err)
	}
}

// TestHeldRelease: automatic updates don't bring back a release that the user went back from.
func TestHeldRelease(t *testing.T) {
	t.Parallel()
	m := autoMachine(t, "v0.3.0")
	m.gh.Publish(t, "v0.2.0", releaseBuild(t, "v0.2.0"))
	m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
	m.update(updateOutput{From: "v0.3.0", To: "v0.2.0", Updated: true}, "automatic updates pass over v0.3.0", "--version", "0.2.0")
	m.run("config", "show")
	s := m.settled(func(s release.State) bool { return checked(s) && s.Error == "" })
	if s.Latest != "v0.3.0" || s.Held != "v0.3.0" {
		t.Errorf("state %+v", s)
	}
	m.installed("v0.2.0")

	m.gh.Publish(t, "v0.3.1", releaseBuild(t, "v0.3.1"))
	m.update(updateOutput{From: "v0.2.0", To: "v0.3.1"}, "v0.3.1 is out", "--check") // the next command then installs it
	m.run("config", "show")
	m.settled(func(s release.State) bool {
		b, err := os.ReadFile(m.exe)
		return err == nil && string(b) == string(releaseBuild(t, "v0.3.1")) && s.Error == ""
	})
	m.installed("v0.3.1")

	// Asking for the latest takes back what's held.
	m.update(updateOutput{From: "v0.3.1", To: "v0.2.0", Updated: true}, "pass over v0.3.1", "--version", "0.2.0")
	m.update(updateOutput{From: "v0.2.0", To: "v0.3.1", Updated: true}, "updated gad")
	if s := release.LoadState(m.home); s.Held != "" {
		t.Errorf("still holds %s", s.Held)
	}
}

// TestPrerelease: a prerelease is installed only by name, and moves on to its release by itself.
func TestPrerelease(t *testing.T) {
	t.Parallel()
	m := autoMachine(t, "v0.2.0")
	m.gh.Publish(t, "v0.2.0", releaseBuild(t, "v0.2.0"))
	m.gh.Publish(t, "v0.3.0-alpha.1", releaseBuild(t, "v0.3.0-alpha.1"))
	m.update(updateOutput{From: "v0.2.0", To: "v0.2.0"}, "is the latest release")
	m.update(updateOutput{From: "v0.2.0", To: "v0.3.0-alpha.1", Updated: true}, "updated gad from v0.2.0", "--version", "0.3.0-alpha.1")
	m.update(updateOutput{From: "v0.3.0-alpha.1", To: "v0.2.0"}, "is newer than the latest release, v0.2.0")
	m.installed("v0.3.0-alpha.1")

	m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
	m.update(updateOutput{From: "v0.3.0-alpha.1", To: "v0.3.0"}, "v0.3.0 is out", "--check") // the next command then installs it
	m.run("config", "show")
	m.settled(func(s release.State) bool {
		b, err := os.ReadFile(m.exe)
		return err == nil && string(b) == string(releaseBuild(t, "v0.3.0")) && s.Error == ""
	})
	m.installed("v0.3.0")
}

// TestRelativeHome: the background update uses the same global directory as the command that started it.
func TestRelativeHome(t *testing.T) {
	t.Parallel()
	m := autoMachine(t, "v0.2.0")
	m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
	m.env = append(m.env, "GAD_HOME=here")
	m.home = filepath.Join(m.cwd, "here") // and not here/here, as seen from there
	m.run("config", "show")
	m.settled(func(s release.State) bool { return checked(s) && s.Error == "" })
	m.installed("v0.3.0")
}
