package logx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDir(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	home := filepath.Join(base, "home")
	repo := filepath.Join(home, "co", "gad")
	for _, d := range []string{filepath.Join(repo, ".config", "gad"), filepath.Join(repo, "bin"), filepath.Join(home, "go", "bin"), filepath.Join(home, ".config", "gad")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "gad"), nil, 0o755); err != nil { //nolint:gosec // a test binary stand-in
		t.Fatal(err)
	}
	link := filepath.Join(home, "go", "bin", "linked")
	if err := os.Symlink(filepath.Join(repo, "gad"), link); err != nil {
		t.Fatal(err)
	}
	for exe, want := range map[string]string{
		filepath.Join(repo, "gad"):              filepath.Join(repo, ".config", "gad", "logs"), // the repo's build
		filepath.Join(repo, "bin", "gad"):       filepath.Join(repo, ".config", "gad", "logs"),
		filepath.Join(home, "go", "bin", "gad"): "/g/logs",                                     // installed; ~/.config/gad doesn't count
		link:                                    filepath.Join(repo, ".config", "gad", "logs"), // a symlink to the repo's build
		"/usr/local/bin/gad":                    "/g/logs",
	} {
		if got := Dir(exe, home, "/g"); got != want {
			t.Errorf("Dir(%s) = %s, want %s", exe, got, want)
		}
	}
}

func TestOpenWritesAndRotates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	log, c, err := Open(dir, 100, 3, "info")
	if err != nil {
		t.Fatal(err)
	}
	log.Debug("hidden")
	log.Info("start", "cmd", "plans list")
	_ = c.Close()

	path := filepath.Join(dir, FileName)
	b, _ := os.ReadFile(path)
	var line map[string]any
	if err := json.Unmarshal(b, &line); err != nil || line["msg"] != "start" || line["cmd"] != "plans list" {
		t.Fatalf("log = %s (%v)", b, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}

	// Over the limit: the next Open moves it to gad.log.1 and starts a new one.
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 200)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, c, err = Open(dir, 100, 3, "info")
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	if old, _ := os.ReadFile(path + ".1"); len(old) != 200 {
		t.Errorf("gad.log.1 has %d bytes, want 200", len(old))
	}
	if cur, _ := os.Stat(path); cur.Size() != 0 {
		t.Errorf("gad.log has %d bytes after rotation, want 0", cur.Size())
	}
}

func TestOpenBadLevel(t *testing.T) {
	if _, _, err := Open(t.TempDir(), 1, 3, "loud"); err == nil {
		t.Fatal("want an error")
	}
}

// TestRotateKeepsBackups rotates a full log three times with 2 backups: the newest two survive.
func TestRotateKeepsBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "<none>"
		}
		return string(b)
	}
	for _, gen := range []string{"first", "second", "third"} {
		if err := os.WriteFile(path, []byte(strings.Repeat(gen, 10)), 0o600); err != nil {
			t.Fatal(err)
		}
		_, c, err := Open(dir, 5, 2, "info")
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
	}
	for name, want := range map[string]string{
		FileName:        "",
		FileName + ".1": strings.Repeat("third", 10),
		FileName + ".2": strings.Repeat("second", 10),
		FileName + ".3": "<none>", // past max_backups: "first" was deleted
	} {
		if got := read(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	// 0 backups: a full log is deleted, and nothing is kept.
	if err := os.WriteFile(path, []byte("full log"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, c, err := Open(dir, 5, 0, "info")
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	if got := read(FileName); got != "" {
		t.Errorf("gad.log = %q after a 0-backup rotation, want empty", got)
	}
	if got := read(FileName + ".1"); got != strings.Repeat("third", 10) {
		t.Errorf("gad.log.1 changed: %q", got) // 0 backups touches no rotated file
	}
}

// TestRotatesWhileOpen: a logger that stays open, as a server's does, rotates its own log, also when many
// requests write at once. No line is lost while there are backups enough.
func TestRotatesWhileOpen(t *testing.T) {
	dir := t.TempDir()
	log, c, err := Open(dir, 2000, 50, "info")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close() //nolint:errcheck // test cleanup
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for range 20 {
				log.Info("request")
			}
		})
	}
	wg.Wait()
	files, err := filepath.Glob(filepath.Join(dir, FileName+"*"))
	if err != nil || len(files) < 3 {
		t.Fatalf("files %v, %v; want several", files, err)
	}
	lines := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil || len(b) > 2200 {
			t.Errorf("%s has %d bytes, %v; want at most one line over 2000", f, len(b), err)
		}
		lines += strings.Count(string(b), "\n")
	}
	if lines != 200 {
		t.Errorf("%d lines, want 200", lines)
	}
}

// TestFollowsAnotherRotation: when another gad rotates the log, or someone deletes it, an open logger goes on in
// the new gad.log. When there can't be one, it goes on in the file it has.
func TestFollowsAnotherRotation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	path := filepath.Join(dir, FileName)
	has := func(file, msg string) {
		t.Helper()
		if b, err := os.ReadFile(file); err != nil || strings.Count(string(b), "\n") != 1 || !strings.Contains(string(b), msg) {
			t.Errorf("%s = %q, %v; want only %q", file, b, err, msg)
		}
	}
	log, c, err := Open(dir, 1000, 3, "info")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close() //nolint:errcheck // test cleanup
	log.Info("before")
	_, other, err := Open(dir, 10, 3, "info")
	if err != nil {
		t.Fatal(err)
	}
	_ = other.Close()
	log.Info("after")
	has(path+".1", "before")
	has(path, "after")

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	log.Info("deleted")
	has(path, "deleted")

	moved := dir + "-moved"
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	log.Info("no directory")
	if b, err := os.ReadFile(filepath.Join(moved, FileName)); err != nil || !strings.Contains(string(b), "no directory") {
		t.Errorf("the old file has %q, %v", b, err)
	}
}
