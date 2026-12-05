package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/release"
	"gad/internal/release/releasetest"
)

// TestStaleUpdate: an update that started as v0.2.0, and got the lock after another one had installed v0.3.0, goes by
// the gad that's there now.
func TestStaleUpdate(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "v0.2.0"
	script := func(v string) []byte { return []byte("#!/bin/sh\necho 'Current version: " + v + "'\n") }
	for _, tc := range []struct {
		name      string
		args      []string
		want      string // what's installed in the end
		downloads int
	}{
		{"automatic", []string{"update", "--background"}, "0.3.0", 0},
		{"by hand", []string{"update"}, "0.3.0", 0},
		{"back to what it started as", []string{"update", "--version", "0.2.0"}, "0.2.0", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh := releasetest.New(t)
			gh.Publish(t, "v0.2.0", script("0.2.0"))
			gh.Publish(t, "v0.3.0", script("0.3.0"))
			global, exe := t.TempDir(), filepath.Join(t.TempDir(), "gad")
			if err := os.WriteFile(exe, script("0.3.0"), 0o755); err != nil {
				t.Fatal(err)
			}
			env, _, errb := configEnv(t, global, t.TempDir(), map[string]string{"GAD_GITHUB_API_URL": gh.URL, "GH_TOKEN": releasetest.Token})
			env.Executable = func() (string, error) { return exe, nil }
			if code := Run(env, tc.args); code != ExitOK {
				t.Fatalf("exit %d: %s", code, errb)
			}
			if got, _ := os.ReadFile(exe); string(got) != string(script(tc.want)) {
				t.Errorf("installed %q, want %s", got, tc.want)
			}
			if _, n := gh.Requests(); n != tc.downloads {
				t.Errorf("%d downloads, want %d", n, tc.downloads)
			}
			if text := release.TakeNotice(global); text != "" {
				t.Errorf("left the notice %q", text)
			}
		})
	}
}

// TestHeldFirst: going back isn't done unless it's saved which release automatic updates pass over, and what was
// saved is undone when the older release can't be installed.
func TestHeldFirst(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "v0.3.0"
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, global string, gh *releasetest.GitHub)
		want  string
	}{
		{"the state can't be saved", func(t *testing.T, global string, _ *releasetest.GitHub) {
			if err := os.MkdirAll(filepath.Join(global, "update.json", "x"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "can't save"},
		{"a bad download", func(_ *testing.T, _ string, gh *releasetest.GitHub) { gh.Corrupt() }, "checksum mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh := releasetest.New(t)
			global, exe := t.TempDir(), filepath.Join(t.TempDir(), "gad")
			tc.setup(t, global, gh)
			gh.Publish(t, "v0.2.0", []byte("#!/bin/sh\necho 'Current version: 0.2.0'\n"))
			if err := os.WriteFile(exe, []byte("#!/bin/sh\necho 'Current version: 0.3.0'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			env, _, errb := configEnv(t, global, t.TempDir(), map[string]string{"GAD_GITHUB_API_URL": gh.URL, "GH_TOKEN": releasetest.Token})
			env.Executable = func() (string, error) { return exe, nil }
			if code := Run(env, []string{"update", "--version", "0.2.0"}); code != ExitError || !strings.Contains(errb.String(), tc.want) {
				t.Errorf("exit %d: %s", code, errb)
			}
			if got, _ := os.ReadFile(exe); !strings.Contains(string(got), "0.3.0") {
				t.Errorf("installed %q", got)
			}
			if s := release.LoadState(global); s.Held != "" {
				t.Errorf("still holds %s", s.Held)
			}
		})
	}
}
