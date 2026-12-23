package mdplan

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestIDCommentTypes: render writes each row's type in its ID
// comment; convert refuses an untyped comment (T4) and one whose type doesn't fit its row (T5),
// naming the line, and a to-do retyped as a task moves into the Task List keeping its ID (T6).
func TestIDCommentTypes(t *testing.T) {
	src, err := os.ReadFile("../../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := Parse(src, "basic", plan.SeqIDs())
	if err != nil {
		t.Fatal(err)
	}
	d.Tasks = append(d.Tasks, plan.Task{
		ID: "00000000-0000-7000-8000-0000000000ff", PlanID: d.Plan.ID, Kind: plan.KindTodo,
		Title: "Someday", Status: plan.StatusTodo, Priority: plan.PriorityLow,
	})
	md := string(Render(d))
	for _, want := range []string{
		"# Basic Plan <!-- gad:plan:" + d.Plan.ID + " -->",
		"|| **Phase 1: Contract** <!-- gad:phase:",
		"| Done in `schema/` <!-- gad:task:",
		"<!-- gad:note:",
		"- [ ] Someday <!-- gad:todo:00000000-0000-7000-8000-0000000000ff -->",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("render lacks %q", want)
		}
	}
	if _, _, err := Parse([]byte(md), "basic", plan.NewID); err != nil {
		t.Fatalf("typed render doesn't parse: %v", err)
	}

	lineOf := func(s, sub string) int { return strings.Count(s[:strings.Index(s, sub)], "\n") + 1 }
	taskRow := "| Done in `schema/` <!-- gad:task:"
	noteID := md[strings.Index(md, "<!-- gad:note:")+len("<!-- gad:note:"):][:36] // the first note's ID
	for _, tc := range []struct {
		name, from, to, want string
	}{
		{"untyped", taskRow, "| Done in `schema/` <!-- gad:", "untyped ID comment <!-- gad:00000000-"},
		{"wrong type", taskRow, "| Done in `schema/` <!-- gad:todo:", "a task row has a todo ID comment; to make it a task, change the comment to gad:task:"},
		{"unknown type", taskRow, "| Done in `schema/` <!-- gad:thing:", `ID comment type "thing"`},
		{"note as plan", "<!-- gad:note:" + noteID, "<!-- gad:plan:" + noteID, "a note has a plan ID comment, want gad:note"},
		// a type token outside [a-z] is still read, and refused.
		{"uppercase type", taskRow, "| Done in `schema/` <!-- gad:Task:", `ID comment type "Task"`},
		// a phase row's comment is in its name cell, even when a later cell has text.
		{"phase, text in another cell", "|| **Phase 1: Contract** <!-- gad:phase:00000000-0000-7000-8000-000000000002 --> ||||", "|| **Phase 1: Contract** <!-- gad:00000000-0000-7000-8000-000000000002 --> | note |||", "untyped ID comment"},
	} {
		bad := strings.Replace(md, tc.from, tc.to, 1)
		_, _, err := Parse([]byte(bad), "basic", plan.NewID)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
			continue
		}
		if line := lineOf(bad, tc.to); !strings.Contains(err.Error(), fmt.Sprintf("%d: %s", line, tc.want)) {
			t.Errorf("%s: error doesn't name line %d: %v", tc.name, line, err)
		}
	}

	// T6: the to-do, moved into phase 1 as a task row with its comment retyped, keeps its ID.
	moved := strings.Replace(md, "- [ ] Someday <!-- gad:todo:00000000-0000-7000-8000-0000000000ff -->\n", "", 1)
	moved = strings.Replace(moved, "| 1.2 | Review it |", "| 1.3 | Someday | ⬜ TODO | Low | <!-- gad:task:00000000-0000-7000-8000-0000000000ff --> |\n| 1.2 | Review it |", 1)
	got, _, err := Parse([]byte(moved), "basic", plan.NewID)
	if err != nil {
		t.Fatalf("promoted to-do: %v", err)
	}
	for _, tk := range got.Tasks {
		if tk.ID == "00000000-0000-7000-8000-0000000000ff" && (tk.Kind != plan.KindTask || tk.Slug != "1.3") {
			t.Errorf("promoted to-do: %+v", tk)
		}
	}
}
