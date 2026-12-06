package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"gad/internal/plan"
)

// TestNoteInDatabase: a note written with gad in one worktree is in the database, and read in another. Of two edits of one
// version, the second is refused, so neither is lost. A file only in the checkout is read there until gad is given its text.
// A copy of the plan has its own text, and an undo puts the old text back.
func TestNoteInDatabase(t *testing.T) {
	c := newWorktreeTest(t)
	c.run(c.shop, "plans", "create", `{"title":"Demo","slug":"demo"}`)
	c.quiet(c.shop, "artifacts", "create", `{"plan_id":"demo","title":"Design","target":"notes/design.md","text":"# Design\n\nFirst.\n"}`)
	if _, err := os.Stat(filepath.Join(c.shop, "plans/notes/design.md")); err == nil {
		t.Error("written in the checkout")
	}
	type got struct {
		Text        *string
		FileVersion string `json:"file_version"`
		File        string
	}
	get := func(dir, ref string, args ...string) got {
		t.Helper()
		code, out, errOut := c.in(dir, c.db, append([]string{"artifacts", "get", ref, "--text"}, args...)...)
		if code != ExitOK {
			t.Fatalf("get: %s", errOut)
		}
		var g struct{ Artifact got }
		if err := json.Unmarshal([]byte(out), &g); err != nil {
			t.Fatalf("get: %v %s", err, out)
		}
		return g.Artifact
	}
	g := get(c.two, "demo:note-1")
	if g.Text == nil || *g.Text != "# Design\n\nFirst.\n" || g.File != "" || g.FileVersion != plan.FileVersion([]byte(*g.Text)) {
		t.Fatalf("read in the other worktree: %+v", g)
	}
	v1 := g.FileVersion
	update := func(dir, ref, text, base string) (int, string) {
		code, _, errOut := c.in(dir, c.db, "artifacts", "update", ref, fmt.Sprintf(`{"title":%q,"text":%q,"file_version":%q}`, text, text, base))
		return code, errOut
	}
	// Two edits of the same version, at once.
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i, dir := range []string{c.shop, c.two} {
		wg.Go(func() { codes[i], _ = update(dir, "demo:note-1", fmt.Sprintf("Edit %d", i), v1) })
	}
	wg.Wait()
	slices.Sort(codes)
	if codes[0] != ExitOK || codes[1] != ExitError {
		t.Fatalf("two edits at once: exit %v", codes)
	}
	g = get(c.shop, "demo:note-1")
	if _, out, _ := c.in(c.shop, c.db, "artifacts", "get", "demo:note-1"); !strings.Contains(out, `"title": "`+*g.Text+`"`) {
		t.Errorf("the refused edit saved its title, or the other one didn't: %q, %s", *g.Text, out)
	}
	if code, errOut := update(c.shop, "demo:note-1", "Late", v1); code != ExitError || !strings.Contains(errOut, "changed since it was read") {
		t.Errorf("an edit of an old version: exit %d, %s", code, errOut)
	}
	if code, errOut := update(c.shop, "demo:note-1", "Next", g.FileVersion); code != ExitOK {
		t.Errorf("an edit of the new version: exit %d, %s", code, errOut)
	}
	if code, _, errOut := c.in(c.shop, c.db, "artifacts", "update", "demo:note-1", `{"text":"x"}`); code == ExitOK || !strings.Contains(errOut, "text needs file_version") {
		t.Errorf("no version: exit %d, %s", code, errOut)
	}
	big := strings.Repeat("x", 1<<20+1)
	if code, _, errOut := c.in(c.shop, c.db, "artifacts", "create", fmt.Sprintf(`{"plan_id":"demo","title":"Big","target":"logs/big.log","text":%q}`, big)); code == ExitOK || !strings.Contains(errOut, "over the limit") {
		t.Errorf("a big text: exit %d, %.200s", code, errOut)
	}

	// A file only in the checkout is read there, and its first text goes to the database, not over the file.
	dir := filepath.Join(c.shop, "plans")
	write(t, filepath.Join(dir, "notes/old.md"), "Old.\n")
	c.quiet(c.shop, "artifacts", "create", `{"plan_id":"demo","title":"Old","target":"notes/old.md"}`, "--dir", dir)
	g = get(c.shop, "demo:note-2", "--dir", dir)
	if g.Text == nil || *g.Text != "Old.\n" || g.File != filepath.Join(dir, "notes/old.md") {
		t.Fatalf("from the checkout: %+v", g)
	}
	if code, _, errOut := c.in(c.shop, c.db, "artifacts", "update", "demo:note-2", fmt.Sprintf(`{"text":"New","file_version":%q}`, g.FileVersion), "--dir", dir); code != ExitOK {
		t.Fatalf("first text: exit %d, %s", code, errOut)
	}
	if g = get(c.two, "demo:note-2"); g.Text == nil || *g.Text != "New" || g.File != "" {
		t.Errorf("after its first text: %+v", g)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "notes/old.md")); string(b) != "Old.\n" { //nolint:gosec // test
		t.Errorf("the checkout's file changed: %q", b)
	}

	// A copy has its own text.
	c.quiet(c.shop, "plans", "copy", "demo", "demo-copy")
	g = get(c.shop, "demo-copy:note-1")
	if g.Text == nil || *g.Text != "Next" {
		t.Fatalf("in the copy: %+v", g)
	}
	if code, errOut := update(c.shop, "demo-copy:note-1", "Copy's", g.FileVersion); code != ExitOK {
		t.Fatalf("edit in the copy: exit %d, %s", code, errOut)
	}
	if g = get(c.shop, "demo:note-1"); *g.Text != "Next" {
		t.Errorf("the copy's edit reached the original: %q", *g.Text)
	}

	// An undo puts the old text back.
	_, out, _ := c.in(c.shop, c.db, "changes", "list", "demo-copy")
	var changes struct {
		Changes []struct{ ID, Command string }
	}
	if err := json.Unmarshal([]byte(out), &changes); err != nil || len(changes.Changes) == 0 {
		t.Fatalf("changes: %v %s", err, out)
	}
	last := changes.Changes[len(changes.Changes)-1]
	c.quiet(c.shop, "changes", "undo", last.ID)
	if g = get(c.shop, "demo-copy:note-1"); g.Text == nil || *g.Text != "Next" {
		t.Errorf("after the undo of %s: %+v", last.Command, g)
	}
}

// TestImportArtifacts: import gives gad the text of each plan file in a folder that it has none of, skips what it can't
// take, names the files no plan has, and leaves what's in gad alone, so it can run again.
func TestImportArtifacts(t *testing.T) {
	c := newWorktreeTest(t)
	c.run(c.shop, "plans", "create", `{"title":"Demo","slug":"demo"}`)
	from := filepath.Join(c.base, "old-plans")
	write(t, filepath.Join(from, "notes/a.md"), "# A\n")
	write(t, filepath.Join(from, "notes/b.md"), "# B, linked by no plan\n")
	write(t, filepath.Join(from, "logs/bin.log"), "\xff\xfe")
	write(t, filepath.Join(from, "notes/kept.md"), "On disk.\n")
	if err := os.Symlink("b.md", filepath.Join(from, "notes/link.md")); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"notes/a.md", "logs/bin.log", "notes/gone.md", "notes/link.md"} {
		if code, _, errOut := c.in(c.shop, c.db, "artifacts", "create", fmt.Sprintf(`{"plan_id":"demo","title":"T","target":%q}`, target), "--dir", from); code != ExitOK {
			t.Fatalf("create %s: %s", target, errOut)
		}
	}
	c.quiet(c.shop, "artifacts", "create", `{"plan_id":"demo","title":"Kept","target":"notes/kept.md","text":"In gad.\n"}`)
	c.quiet(c.shop, "artifacts", "create", `{"plan_id":"demo","title":"Page","target":"https://example.com/x"}`)
	run := func(args ...string) importResult {
		t.Helper()
		code, out, errOut := c.in(c.shop, c.db, append([]string{"artifacts", "import", from}, args...)...)
		if code != ExitOK {
			t.Fatalf("import: %s", errOut)
		}
		var r importResult
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	text := func(ref string) string {
		_, out, _ := c.in(c.shop, c.db, "artifacts", "get", ref, "--text", "--dir", filepath.Join(c.base, "none"))
		var g struct{ Artifact struct{ Text *string } }
		if err := json.Unmarshal([]byte(out), &g); err != nil || g.Artifact.Text == nil {
			return ""
		}
		return *g.Artifact.Text
	}
	r := run("--dry-run")
	if len(r.Imported) != 1 || text("demo:note-1") != "" {
		t.Errorf("dry run: %+v, %q", r, text("demo:note-1"))
	}
	r = run()
	why := map[string]string{}
	for _, s := range r.Skipped {
		why[s.Target] = s.Why
	}
	if len(r.Imported) != 1 || r.Imported[0].Target != "notes/a.md" || text("demo:note-1") != "# A\n" {
		t.Errorf("imported: %+v", r.Imported)
	}
	if !strings.Contains(why["logs/bin.log"], "isn't text") || !strings.Contains(why["notes/gone.md"], "isn't in the folder") ||
		!strings.Contains(why["notes/kept.md"], "other text") || !strings.Contains(why["notes/link.md"], "a link") || len(why) != 4 {
		t.Errorf("skipped: %+v", r.Skipped)
	}
	if !slices.Equal(r.Unlinked, []string{"notes/b.md"}) {
		t.Errorf("unlinked: %v", r.Unlinked)
	}
	if text("demo:note-4") != "In gad.\n" {
		t.Errorf("gad's text was replaced: %q", text("demo:note-4"))
	}
	if r = run(); len(r.Imported) != 0 {
		t.Errorf("again: %+v", r.Imported)
	}
}
