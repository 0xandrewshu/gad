package mdplan

import (
	"os"
	"strings"
	"testing"

	"gad/internal/plan"
)

const header = "# T\n\n- **Created**: 2026-11-04\n\n## Task List\n\n" +
	"| # | Task | Status | Priority | Brief comments |\n|---|------|--------|----------|----------|\n"

func TestStatusSpellings(t *testing.T) {
	cases := []struct {
		cell string
		want plan.Status
		warn bool
	}{
		{"⬜ TODO", plan.StatusTodo, false},
		{"⌛ In Progress", plan.StatusInProgress, false},
		{"✅ Completed", plan.StatusCompleted, false},
		{"✅ Done", plan.StatusCompleted, true},
		{"⏩ Skipped", plan.StatusSkipped, false},
		{"⏸️ Paused", plan.StatusPaused, false},
		{"⏸ Paused", plan.StatusPaused, false},
		{"🚫 Blocked", plan.StatusBlocked, false},
		{"completed", plan.StatusCompleted, false},
		{"In  progress", plan.StatusInProgress, false},
		{"✅", plan.StatusCompleted, false},
		{"✅ TODO", plan.StatusTodo, true}, // emoji and text disagree: text wins
	}
	for _, tc := range cases {
		d, w := parse(t, header+"|| **Phase 1: P** ||||\n| 1.1 | T | "+tc.cell+" | Medium | |\n")
		if got := d.Tasks[0].Status; got != tc.want {
			t.Errorf("%q: status %q, want %q", tc.cell, got, tc.want)
		}
		if (len(w) > 0) != tc.warn {
			t.Errorf("%q: warnings %v, want warning=%v", tc.cell, w, tc.warn)
		}
	}
}

func TestUnknownStatusAndPriority(t *testing.T) {
	e := parseErr(t, header+"|| **Phase 1: P** ||||\n| 1.1 | T | — | High | |\n| 1.2 | T | ⬜ TODO | Urgent | |\n")
	if len(e.Problems) != 2 || e.Problems[0].Line != 10 || e.Problems[1].Line != 11 {
		t.Fatalf("problems %v", e.Problems)
	}
}

func TestPriorityIgnoresCase(t *testing.T) {
	d, _ := parse(t, header+"|| **Phase 1: P** ||||\n| 1.1 | T | ⬜ TODO | hIGh | |\n")
	if d.Tasks[0].Priority != plan.PriorityHigh {
		t.Error(d.Tasks[0].Priority)
	}
}

func TestPhasesAndTasks(t *testing.T) {
	d, w := parse(t, header+
		"|| **Phase 1: First** ||||\n"+
		"| 1.1 | A | ⬜ TODO | High | note with `code \\| pipe` |\n"+
		"|| **Phase 2B: Inserted** ||||\n"+
		"| 2B.1 | Handle a \\| pipe | ⬜ TODO | Low | |\n"+
		"|     | **Phase 3: Padded row form** |   |   |   |\n"+
		"| 3.1B | C | ⬜ TODO | Low | |\n"+
		"|| **Phase 4: Noted** — observe for a week ||||\n"+
		"| 4.1 | D | ⬜ TODO | Low | |\n")
	ph, tk := d.Phases, d.Tasks
	if len(ph) != 4 || len(tk) != 4 {
		t.Fatalf("%d phases, %d tasks", len(ph), len(tk))
	}
	wantPhases := [][2]string{{"1", "First"}, {"2B", "Inserted"}, {"3", "Padded row form"}, {"4", "Noted — observe for a week"}}
	for i, want := range wantPhases {
		if ph[i].Slug != want[0] || ph[i].Title != want[1] {
			t.Errorf("phase %d: %q %q, want %q", i, ph[i].Slug, ph[i].Title, want)
		}
		if string(tk[i].PhaseID) != ph[i].ID {
			t.Errorf("task %s: phase_id %s, want %s", tk[i].Slug, tk[i].PhaseID, ph[i].ID)
		}
	}
	if tk[1].Title != "Handle a | pipe" {
		t.Errorf("escaped pipe: title %q", tk[1].Title)
	}
	if tk[0].Comments == nil || *tk[0].Comments != "note with `code | pipe`" {
		t.Errorf("comments %v", tk[0].Comments)
	}
	if tk[1].Comments != nil {
		t.Errorf("empty comments should be null, got %q", *tk[1].Comments)
	}
	if tk[2].Slug != "3.1B" {
		t.Errorf("slug %q", tk[2].Slug)
	}
	if len(w) != 1 || !strings.Contains(w[0].Message, "text after the bold name") {
		t.Errorf("warnings %v", w)
	}
}

func TestIDsInDocumentOrder(t *testing.T) {
	d, _ := parse(t, header+"|| **Phase 1: P** ||||\n| 1.1 | A | ⬜ TODO | High | |\n|| **Phase 2: Q** ||||\n| 2.1 | B | ⬜ TODO | High | |\n")
	got := []string{d.Plan.ID, d.Phases[0].ID, d.Tasks[0].ID, d.Phases[1].ID, d.Tasks[1].ID}
	gen := plan.SeqIDs()
	for i, id := range got {
		if want := gen(); id != want {
			t.Errorf("id %d: %s, want %s", i, id, want)
		}
	}
}

func TestRowErrors(t *testing.T) {
	cases := map[string]string{
		"task before any phase": "| 1.1 | A | ⬜ TODO | High | |\n",
		"too few cells":         "|| **Phase 1: P** ||||\n| 1.1 | A | ⬜ TODO | High |\n",
		"too many cells":        "|| **Phase 1: P** ||||\n| 1.1 | A | ⬜ TODO | High | | extra |\n",
		"not a phase row":       "|| Phase one ||||\n",
		"bad task number":       "|| **Phase 1: P** ||||\n| one | A | ⬜ TODO | High | |\n",
		"empty title":           "|| **Phase 1: P** ||||\n| 1.1 |  | ⬜ TODO | High | |\n",
		"duplicate number":      "|| **Phase 1: P** ||||\n| 1.1 | A | ⬜ TODO | High | |\n| 1.1 | B | ⬜ TODO | High | |\n",
	}
	for name, rows := range cases {
		_, _, err := Parse([]byte(header+rows), "test", plan.SeqIDs())
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	e := parseErr(t, header+"| 1.1 | A | ⬜ TODO | High | |\n")
	if e.Problems[0].Line != 9 || !strings.Contains(e.Problems[0].Message, "before any phase") {
		t.Errorf("got %v", e.Problems)
	}
}

func TestOnlyTheTaskListSection(t *testing.T) {
	src, err := os.ReadFile("../../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := Parse(src, "basic", plan.SeqIDs())
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range d.Tasks {
		if tk.Slug == "9.9" || tk.Slug == "5.5" {
			t.Errorf("read task %s from a table outside ## Task List", tk.Slug)
		}
	}
}

func TestMissingTaskList(t *testing.T) {
	if e := parseErr(t, "# T\n\nText.\n"); !strings.Contains(e.Error(), "no \"## Task List\"") {
		t.Errorf("got %v", e)
	}
	if e := parseErr(t, "# T\n\n## Task List\n\nNo table.\n\n## Next\n"); !strings.Contains(e.Error(), "has no table") {
		t.Errorf("got %v", e)
	}
}

func TestTaskListInsideCodeFenceIgnored(t *testing.T) {
	src := "# T\n\n```\n## Task List\n| 1.1 | x |\n```\n" + strings.TrimPrefix(header, "# T\n\n- **Created**: 2026-11-04\n") +
		"|| **Phase 1: P** ||||\n| 1.1 | Real | ⬜ TODO | High | |\n"
	d, _ := parse(t, src)
	if len(d.Tasks) != 1 || d.Tasks[0].Title != "Real" {
		t.Errorf("tasks %+v", d.Tasks)
	}
}
