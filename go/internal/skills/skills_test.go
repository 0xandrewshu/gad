package skills

import (
	"bytes"
	"io/fs"
	"os"
	"sort"
	"testing"
)

// files reads every file of fsys under the folders of its root, by path. Files at the root are left out: the
// repo's readme.md is its index, not a skill.
func filesOf(t *testing.T, fsys fs.FS) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		err := fs.WalkDir(fsys, e.Name(), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			out[path], err = fs.ReadFile(fsys, path)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// The embedded copy must be .claude/skills/'s skill folders, file for file.
func TestCopyMatchesRepo(t *testing.T) {
	want := filesOf(t, os.DirFS("../../../.claude/skills"))
	got := filesOf(t, FS())
	var differ, extra []string
	for path, body := range want {
		if g, ok := got[path]; !ok || !bytes.Equal(g, body) {
			differ = append(differ, path)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			extra = append(extra, path)
		}
	}
	sort.Strings(differ)
	sort.Strings(extra)
	if len(want) == 0 {
		t.Fatal(".claude/skills has no skills")
	}
	if len(differ) > 0 {
		t.Errorf("go/internal/skills/files is missing or differs in %v: run make generate", differ)
	}
	if len(extra) > 0 {
		t.Errorf("go/internal/skills/files has %v, which .claude/skills hasn't: delete them", extra)
	}
	if body := got["audit-friction/collect.py"]; body != nil && !Executable(body) {
		t.Error("collect.py isn't seen as a script")
	}
}
