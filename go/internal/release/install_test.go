package release

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two ways a gad can print that it's v1.2.3, and other things it can do.
const (
	gadJSON  = "#!/bin/sh\nprintf '{\\n  \"version\": \"v1.2.3\",\\n  \"exe\": \"x\"\\n}\\n'\n"
	gadLines = "#!/bin/sh\nprintf 'New version available: 9.9.9\\nCurrent binary: x\\nCurrent version: 1.2.3\\n'\n"
)

// oldGad puts a gad in a new directory.
func oldGad(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "gad")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func install(t *testing.T, script string, corrupt bool, exe string) error {
	t.Helper()
	c := client(t, fakeReleases(t, script, corrupt), "", map[string]string{"GH_TOKEN": "test-token"})
	t.Setenv("PATH", "/usr/bin:/bin") // for the script
	r, err := c.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c.Install(context.Background(), r, exe)
}

// only fails the test unless dir holds just gad, with the content want.
func only(t *testing.T, dir, want string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Errorf("%s holds %v (%v), want only gad", dir, files, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "gad")); string(got) != want {
		t.Errorf("gad is %q, want %q", got, want)
	}
}

func TestInstallInPlace(t *testing.T) {
	for name, script := range map[string]string{"prints JSON": gadJSON, "prints lines": gadLines} {
		t.Run(name, func(t *testing.T) {
			exe := oldGad(t)
			if err := install(t, script, false, exe); err != nil {
				t.Fatal(err)
			}
			only(t, filepath.Dir(exe), script)
			if fi, err := os.Stat(exe); err != nil || fi.Mode().Perm() != 0o755 {
				t.Errorf("gad's mode is %v, %v", fi.Mode(), err)
			}
		})
	}
}

func TestInstallThroughLink(t *testing.T) {
	exe := oldGad(t)
	link := filepath.Join(t.TempDir(), "gad")
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	if err := install(t, gadJSON, false, link); err != nil {
		t.Fatal(err)
	}
	only(t, filepath.Dir(exe), gadJSON)
	if to, err := os.Readlink(link); err != nil || to != exe {
		t.Errorf("the link is now %q, %v", to, err)
	}
}

// TestInstallKeepsOld: whatever is wrong with the new gad, the old one stays, with nothing beside it.
func TestInstallKeepsOld(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		corrupt      bool
		want         string
	}{
		{"checksum", gadJSON, true, "checksum mismatch"},
		{"doesn't start", "#!/bin/sh\necho broken >&2\nexit 1\n", false, "doesn't run: exit status 1: broken"},
		{"not a program", "\x00\x01", false, "doesn't run"},
		{"another version", strings.ReplaceAll(gadJSON, "1.2.3", "1.2.2"), false, "says it's v1.2.2, not v1.2.3"},
		{"prints something else", "#!/bin/sh\necho hello\n", false, "doesn't run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe := oldGad(t)
			if err := install(t, tc.script, tc.corrupt, exe); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			only(t, filepath.Dir(exe), "old")
		})
	}
}

func TestInstallReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	exe := oldGad(t)
	dir := filepath.Dir(exe)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := install(t, gadJSON, false, exe); err == nil || !strings.Contains(err.Error(), "can't write to") {
		t.Errorf("got %v", err)
	}
	only(t, dir, "old")
}

func TestInstallRemovesLeftovers(t *testing.T) {
	exe := oldGad(t)
	old := filepath.Join(filepath.Dir(exe), ".gad-update-123")
	if err := os.WriteFile(old, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(old, time.Time{}, time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := install(t, gadJSON, false, exe); err != nil {
		t.Fatal(err)
	}
	only(t, filepath.Dir(exe), gadJSON)
}

// TestLock: neither another global directory nor a link to gad gets around the lock.
func TestLock(t *testing.T) {
	exe, dir := oldGad(t), filepath.Join(t.TempDir(), "new")
	link := filepath.Join(t.TempDir(), "gad")
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	unlock, err := Lock(dir, exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []struct{ dir, exe string }{{dir, exe}, {dir, oldGad(t)}, {t.TempDir(), exe}, {t.TempDir(), link}} {
		if _, err := Lock(other.dir, other.exe); !errors.Is(err, ErrLocked) {
			t.Errorf("a second lock, on %v: %v", other, err)
		}
	}
	only(t, filepath.Dir(exe), "old")
	unlock()
	again, err := Lock(dir, exe)
	if err != nil {
		t.Fatalf("after unlocking: %v", err)
	}
	again()
}
