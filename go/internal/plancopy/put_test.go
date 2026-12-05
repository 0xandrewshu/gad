package plancopy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPutLinks: put never writes through a link, whether a folder of the plans repo or the temporary file.
func TestPutLinks(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".git", filepath.Join(dir, "notes")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close() //nolint:errcheck // test
	w := &work{Copier: &Copier{}, ctx: context.Background(), root: root, st: state{Written: map[string]written{}}}
	if err := w.put("notes/config", []byte("x"), ""); err == nil || !strings.Contains(err.Error(), "is a link") {
		t.Errorf("through a linked folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "config")); err == nil {
		t.Error("wrote into .git")
	}

	// A link where the temporary file goes is replaced, not followed.
	victim := filepath.Join(dir, "docs", "victim.md")
	if err := os.MkdirAll(filepath.Dir(victim), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("victim.md", filepath.Join(dir, "docs", ".a.md.gad.json")); err != nil {
		t.Fatal(err)
	}
	if err := w.put("docs/a.md", []byte("new"), ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" { //nolint:gosec // test
		t.Errorf("wrote through the link: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "docs", "a.md")); string(b) != "new" { //nolint:gosec // test
		t.Errorf("a.md: %q", b)
	}
}
