package agent

import (
	"context"
	"errors"
	"os"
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
	if _, err := folderClosed(ctx, co); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
	if closed, err := folderClosed(context.Background(), co); err != nil || closed != nil {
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
	got, err := enclosingClosed(context.Background(), []string{docs, repo, weird, filepath.Join(docs, "x.keyring")}, "")
	if err != nil {
		t.Fatal(err)
	}
	// git lists sub/ too: all in it is ignored
	if want := [][]string{{"sub/", "sub/out/", "sub/out/build/", "x.key"}, nil, {"z.key"}, nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	// git ignores the folder, or one around it
	if _, err := enclosingClosed(context.Background(), []string{filepath.Join(repo, "build", "inner")}, ""); err == nil ||
		!strings.Contains(err.Error(), "delegation.read_dirs") || !strings.Contains(err.Error(), filepath.Join(repo, "build", "inner")) {
		t.Errorf("an ignored folder: got %v, want an error naming it and delegation.read_dirs", err)
	}

	// home is the repo, or below it: the repo doesn't count
	for _, home := range []string{repo, docs} {
		if got, err := enclosingClosed(context.Background(), []string{filepath.Join(repo, "docs", "sub")}, home); err != nil || got[0] != nil {
			t.Errorf("home %s: got %q %v, want nothing", home, got, err)
		}
	}
	if got, err := enclosingClosed(context.Background(), []string{filepath.Join(repo, "docs", "sub")}, filepath.Dir(repo)); err != nil ||
		!reflect.DeepEqual(got, [][]string{{"out/"}}) { // git ignores all in it, not it
		t.Errorf("home above the repo: got %q %v", got, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := enclosingClosed(ctx, []string{docs}, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: got %v", err)
	}
}
