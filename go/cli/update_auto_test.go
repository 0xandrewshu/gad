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

// TestBackgroundChannel: on the rc channel, the background check installs a newer release but never a prerelease, and
// says once that a newer prerelease is out; without a token for its repo, it says nothing.
func TestBackgroundChannel(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "v0.2.0"
	t.Setenv("PATH", t.TempDir()) // no gh, whose login would be a token
	script := func(v string) []byte { return []byte("#!/bin/sh\necho 'Current version: " + v + "'\n") }
	const dev = "acme/gad-dev"
	for _, tc := range []struct {
		name, token, release, notice string
		want                         string // what's installed in the end
	}{
		{"a newer rc", releasetest.Token, "", "gad v0.3.0-rc.1 is out on the rc channel (from acme/gad-dev), and this is v0.2.0. To install it: gad update", "0.2.0"},
		{"a newer rc, without a token", "", "", "", "0.2.0"},
		{"a newer release too", releasetest.Token, "v0.4.0", "updated gad to v0.4.0 (was v0.2.0)", "0.4.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh := releasetest.New(t)
			gh.Publish(t, "v0.2.0", script("0.2.0"))
			gh.Private(dev)
			gh.PublishIn(t, dev, "v0.3.0-rc.1", script("0.3.0-rc.1"))
			if tc.release != "" {
				gh.Publish(t, tc.release, script(tc.release[1:]))
			}
			global, exe := t.TempDir(), filepath.Join(t.TempDir(), "gad")
			if err := os.WriteFile(exe, script("0.2.0"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(global, "config.toml"), []byte("[update]\nchannel = \"rc\"\nrc_repo = \""+dev+"\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			env, _, errb := configEnv(t, global, t.TempDir(), map[string]string{"GAD_GITHUB_API_URL": gh.URL, "GH_TOKEN": tc.token})
			env.Executable = func() (string, error) { return exe, nil }
			if code := Run(env, []string{"update", "--background"}); code != ExitOK {
				t.Fatalf("exit %d: %s", code, errb)
			}
			if got, _ := os.ReadFile(exe); string(got) != string(script(tc.want)) {
				t.Errorf("installed %q, want %s", got, tc.want)
			}
			if text := release.TakeNotice(global); text != tc.notice {
				t.Errorf("notice %q, want %q", text, tc.notice)
			}
			state := release.LoadState(global)
			if text, _, _ := env.announce(state, release.Version{0, 2, 0}, env.Config.Update); text != "" {
				t.Errorf("announced again: %q", text)
			}
			// What was said on another channel or repo doesn't count here.
			if tc.notice != "" && tc.release == "" {
				if state.AnnouncedOn != "rc "+dev {
					t.Errorf("announced on %q", state.AnnouncedOn)
				}
				state.AnnouncedOn = "dev " + dev
				if text, v, _ := env.announce(state, release.Version{0, 2, 0}, env.Config.Update); text != tc.notice || v != "v0.3.0-rc.1" {
					t.Errorf("after another channel: %q, %q", text, v)
				}
			}
		})
	}
}

// TestUpdateWordingOnChannel: on the rc channel, gad update --check names the newest build on that channel, not the
// latest release, which the installed rc may be newer than.
func TestUpdateWordingOnChannel(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	t.Setenv("PATH", t.TempDir()) // no gh, whose login would be a token
	script := func(v string) []byte { return []byte("#!/bin/sh\necho 'Current version: " + v + "'\n") }
	const dev = "acme/gad-dev"
	for _, tc := range []struct {
		name, channel, installed, want string
	}{
		{"the newest rc", "rc", "0.3.0-rc.1", "this gad, v0.3.0-rc.1, is the newest build on the rc channel"},
		{"newer than the rc channel", "rc", "0.3.0-rc.2", "this gad, v0.3.0-rc.2, is newer than the newest build on the rc channel, v0.3.0-rc.1"},
		{"the latest release", "release", "0.2.0", "this gad, v0.2.0, is the latest release"},
		{"newer than the latest release", "release", "0.3.0-rc.1", "this gad, v0.3.0-rc.1, is newer than the latest release, v0.2.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			version = "v" + tc.installed
			gh := releasetest.New(t)
			gh.Publish(t, "v0.2.0", script("0.2.0"))
			gh.Private(dev)
			gh.PublishIn(t, dev, "v0.3.0-rc.1", script("0.3.0-rc.1"))
			global, exe := t.TempDir(), filepath.Join(t.TempDir(), "gad")
			if err := os.WriteFile(exe, script(tc.installed), 0o755); err != nil {
				t.Fatal(err)
			}
			cfg := "[update]\nchannel = \"" + tc.channel + "\"\nrc_repo = \"" + dev + "\"\n"
			if err := os.WriteFile(filepath.Join(global, "config.toml"), []byte(cfg), 0o600); err != nil {
				t.Fatal(err)
			}
			env, out, errb := configEnv(t, global, t.TempDir(), map[string]string{"GAD_GITHUB_API_URL": gh.URL, "GH_TOKEN": releasetest.Token})
			env.Executable = func() (string, error) { return exe, nil }
			if code := Run(env, []string{"update", "--check"}); code != ExitOK {
				t.Fatalf("exit %d: %s", code, errb)
			}
			if got := strings.TrimSpace(out.String()); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
