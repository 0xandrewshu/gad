package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// midMD is a plan with two rows of every kind that can take a mid-section insert: Task Breakdown entries, Work Log
// entries, to-dos, blockers and links. Project Background is one text, so a paragraph added to it changes that text.
const midMD = `# Mid

Insert rows between stored ones.

- **Created**: 2026-12-01

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: Build** ||||
| 1.1 | First | ✅ Completed | High | |
| 1.2 | Second | ✅ Completed | Medium | |
| 1.3 | Third | ✅ Completed | Medium | |

## Project Background

First paragraph.

Third paragraph.

## Task Breakdown

### Task 1.1 — First

**Design**: one.

### Task 1.3 — Third

**Design**: three.

## Work Log

### Task 1.1 — First ✅

Did one.

### Task 1.3 — Third ✅

Did three.

## Future to-dos

- [ ] First to-do
- [ ] Third to-do

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|
| 1.3 | — | external | first ask | resolved 2026-12-01: done |
| 1.3 | — | external | third ask | resolved 2026-12-01: done |

## Links

| From | Kind | To | Note |
|------|------|----|------|
| plan | related | PR #1 | first |
| plan | related | PR #3 | third |
`

// TestSyncMidSection: a row inserted between two stored rows pushes, for every kind of row, and gets its natural slug.
// A paragraph inserted in Project Background, and an entry for a task in Task Breakdown, change what's stored.
func TestSyncMidSection(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, old, new, slug string }{
		{"background", "First paragraph.", "First paragraph.\n\nSecond paragraph.", ""},
		{"breakdown", "**Design**: one.", "**Design**: one.\n\n### Task 1.2 — Second\n\n**Design**: two.", ""},
		{"log", "Did one.", "Did one.\n\n### Task 1.2 — Second ✅\n\nDid two.", "log_task_1.2"},
		{"todo", "- [ ] First to-do", "- [ ] First to-do\n- [ ] Second to-do", "todo-3"},
		{"blocker", "| first ask | resolved 2026-12-01: done", "| first ask | resolved 2026-12-01: done\n| 1.3 | — | external | second ask | resolved 2026-12-01: done", "external_1.3_3"},
		{"link", "| PR #1 | first", "| PR #1 | first\n| plan | related | PR #2 | second", "related_plan_pr-2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "plans")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			md, db := filepath.Join(dir, "mid.md"), filepath.Join(dir, "gad.db")
			writeFile(t, md, midMD)
			pushOK(t, md, db)
			// Insert after the row's ID comment, so the new row has none.
			s := readFile(t, md)
			i := strings.Index(s, c.old)
			if i < 0 {
				t.Fatalf("no %q in:\n%s", c.old, s)
			}
			end := i + strings.Index(s[i:], "\n")
			writeFile(t, md, s[:end]+strings.TrimPrefix(c.new, c.old)+s[end:])
			f, _ := pushOK(t, md, db)
			if c.slug == "" {
				if f.Created != 0 || f.Updated != 1 || !strings.Contains(readFile(t, f.Base), "two.") && !strings.Contains(readFile(t, f.Base), "Second paragraph.") {
					t.Errorf("want 1 row updated: %+v", f)
				}
				return
			}
			if f.Created != 1 {
				t.Errorf("created %d rows, want 1: %+v", f.Created, f)
			}
			// The new row's slug says what it is. A blocker counts oldest first, so the new one
			// is _3 although the file has it second.
			if base := readFile(t, f.Base); !strings.Contains(base, `"slug": "`+c.slug+`"`) {
				t.Errorf("no slug %s in the stored plan:\n%s", c.slug, base)
			}
		})
	}
}
