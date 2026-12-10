package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestRepos: the checkouts in a folder, not those too deep, hidden or behind a link; a checkout is itself.
func TestRepos(t *testing.T) {
	co := t.TempDir()
	for _, d := range []string{"a/.git", "x/b/.git", "x/b/inner/.git", "x/y/z/w/.git", ".hidden/c/.git", "node_modules/d/.git", "plain"} {
		if err := os.MkdirAll(filepath.Join(co, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(co, "x", "wt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(co, "x", "wt", ".git"), nil, 0o600); err != nil { // a worktree's .git is a file
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(co, "a"), filepath.Join(co, "link")); err != nil {
		t.Fatal(err)
	}
	got, more := Repos(co)
	want := []string{filepath.Join(co, "a"), filepath.Join(co, "x", "b"), filepath.Join(co, "x", "wt")}
	if !slices.Equal(got, want) || more {
		t.Errorf("got %v %v, want %v", got, more, want)
	}
	if got, _ := Repos(filepath.Join(co, "a")); !slices.Equal(got, []string{filepath.Join(co, "a")}) {
		t.Errorf("a checkout: got %v", got)
	}
	if got, _ := Repos(filepath.Join(co, "gone")); got != nil {
		t.Errorf("gone: got %v", got)
	}
}

// TestFolderClosedStops: a folder walk stops when its context ends, even in a tree with no checkout in it.
func TestFolderClosedStops(t *testing.T) {
	co := t.TempDir()
	if err := os.MkdirAll(filepath.Join(co, "a", "b", "c"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := folderClosed(ctx, co); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
	if closed, _, err := folderClosed(context.Background(), co); err != nil || closed != nil {
		t.Errorf("not cancelled: got %v %v", closed, err)
	}
}

// TestEnclosingClosed: a folder inside a checkout gets what that checkout ignores in it closed, a folder git ignores
// is refused, and a checkout at home or above it doesn't count.
func TestEnclosingClosed(t *testing.T) {
	repo := checkout(t)
	write(t, repo, map[string]string{
		".gitignore": "*.key\nbuild/\n", "docs/a.md": "a", "docs/x.key": "k", "docs/sub/out/build/f": "f",
		"build/inner/f": "f", "other/y.key": "k", "docs/x.keyring/r.md": "r", "we*rd/z.key": "k", "we*rd/b.md": "b",
	})
	// docs/x.key is ignored, not docs/x.keyring, which starts with its name
	docs, weird := filepath.Join(repo, "docs"), filepath.Join(repo, "we*rd")
	got, _, err := enclosingClosed(context.Background(), []string{docs, repo, weird, filepath.Join(docs, "x.keyring")}, "")
	if err != nil {
		t.Fatal(err)
	}
	// git lists sub/ too: all in it is ignored
	if want := [][]string{{"sub/", "sub/out/", "sub/out/build/", "x.key"}, nil, {"z.key"}, nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	// git ignores the folder, or one around it
	_, refused, err := enclosingClosed(context.Background(), []string{filepath.Join(repo, "build", "inner")}, "")
	if err != nil || refused[0] == nil || !strings.Contains(refused[0].Error(), "agents.read_dirs") ||
		!strings.Contains(refused[0].Error(), filepath.Join(repo, "build", "inner")) {
		t.Errorf("an ignored folder: got %v, %v, want it refused, naming it and agents.read_dirs", refused, err)
	}

	// home is the repo, or below it: the repo doesn't count
	for _, home := range []string{repo, docs} {
		if got, _, err := enclosingClosed(context.Background(), []string{filepath.Join(repo, "docs", "sub")}, home); err != nil || got[0] != nil {
			t.Errorf("home %s: got %q %v, want nothing", home, got, err)
		}
	}
	if got, _, err := enclosingClosed(context.Background(), []string{filepath.Join(repo, "docs", "sub")}, filepath.Dir(repo)); err != nil ||
		!reflect.DeepEqual(got, [][]string{{"out/"}}) { // git ignores all in it, not it
		t.Errorf("home above the repo: got %q %v", got, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := enclosingClosed(ctx, []string{docs}, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: got %v", err)
	}
}

// A repo gad can't check, in a folder or given to read, doesn't fail the run: it's closed, logged and told to the agent.
func TestSkippedRepos(t *testing.T) {
	saw := t.TempDir()
	dir := fake(t, `cat > "$SAW/prompt"; cp "${12}" "$SAW/settings"; echo '`+good+"'\n")
	t.Setenv("SAW", saw)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// One left with only its hooks, and one with an index git can't read.
	hooks, corrupt, given := filepath.Join(folder, "old", "hooks"), filepath.Join(folder, "corrupt"), checkout(t)
	if err := os.MkdirAll(filepath.Join(hooks, ".git", "hooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", corrupt).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	write(t, corrupt, map[string]string{".git/index": "junk"})
	write(t, given, map[string]string{".git/index": "junk"})
	var log bytes.Buffer
	c := Claude{Log: slog.New(slog.NewTextHandler(&log, nil))}
	if _, err := c.Run(context.Background(), Request{Dir: dir, ReadDirs: []string{given}, Folders: []string{folder}, Schema: "{}"}); err != nil {
		t.Fatal(err)
	}
	settings, _ := os.ReadFile(filepath.Join(saw, "settings"))
	prompt, _ := os.ReadFile(filepath.Join(saw, "prompt"))
	for _, d := range []string{hooks, corrupt, given} {
		if want := "Read(/" + literal(d) + "/**)"; !strings.Contains(string(settings), want) {
			t.Errorf("settings lack %s: %s", want, settings)
		}
		if !strings.Contains(string(prompt), "- "+d+": ") || !strings.Contains(log.String(), d) {
			t.Errorf("%s isn't named in the prompt and the log:\n%s\n%s", d, prompt, log.String())
		}
	}
	// The checkout it works in still has to be checked.
	if _, err := c.Run(context.Background(), Request{Dir: given, Schema: "{}"}); err == nil {
		t.Error("a checkout it works in that git can't read: want the run refused")
	}
}

// Repos past the cap are closed without asking git, and the run goes on.
func TestFolderClosedCap(t *testing.T) {
	folder := t.TempDir()
	for i := range maxFolderRepos + 2 {
		if err := os.MkdirAll(filepath.Join(folder, fmt.Sprintf("r%04d", i), ".git"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	closed, skipped, err := folderClosed(context.Background(), folder)
	if err != nil || len(closed) != maxFolderRepos+2 || len(skipped) != maxFolderRepos+1 {
		t.Fatalf("closed %d, skipped %d, %v", len(closed), len(skipped), err)
	}
}

// A leftover .git around the checkout the agent works in doesn't close that checkout.
func TestFolderClosedKeepsCheckout(t *testing.T) {
	folder := t.TempDir()
	own := filepath.Join(folder, "experiments", "own")
	for _, d := range []string{filepath.Join(folder, "experiments", ".git", "hooks"), filepath.Join(own, ".git")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	closed, skipped, err := folderClosed(context.Background(), folder, own)
	if err != nil || closed != nil || skipped != nil {
		t.Fatalf("closed %q, skipped %v, %v", closed, skipped, err)
	}
}
