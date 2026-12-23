package activity

import (
	"fmt"
	"slices"
	"testing"

	"gad/internal/store"
)

// Subjects names what an entry's rows are and what happened to them, the most telling first.
func TestSubjects(t *testing.T) {
	say := func(ss []Subject) (out []string) {
		for _, s := range ss {
			out = append(out, fmt.Sprintf("%s %s %d", s.Subject, s.Change, s.Count))
		}
		return out
	}
	task := row{"kind": "task", "title": "Do it"}
	for _, tc := range []struct {
		name string
		rows []store.ActivityRow
		want []string
	}{
		{"a new plan is about the plan", []store.ActivityRow{
			add("notes", "n1", row{"kind": "background"}), add("tasks", "t1", task), add("tasks", "t2", task),
			add("phases", "ph", row{}), add("plans", "p", row{}),
		}, []string{"Plan Create 1", "Phase Create 1", "Task Create 2", "Section Create 1"}},
		{"finishing a task writes its log", []store.ActivityRow{
			add("notes", "n1", row{"kind": "log"}), upd("tasks", "t1", task, "status", "completed"),
		}, []string{"Task Update 1", "Work log Create 1"}},
		{"the sections and the Work Log as stored now", []store.ActivityRow{
			upd("plan_sections", "p/background", row{"field": "background", "body": "a"}, "body", "b"), add("work_log", "w1", row{}),
		}, []string{"Work log Create 1", "Section Update 1"}},
		{"blockers by kind", []store.ActivityRow{
			add("blockers", "b1", row{"kind": "user_question"}), upd("blockers", "b2", row{"kind": "user_action"}, "status", "done"),
			add("blockers", "b3", row{"kind": "task"}), del("blockers", "b4", row{"kind": "external"}),
		}, []string{"Question Create 1", "Action Update 1", "Dependency Create 1", "Blocker Delete 1"}},
		{"ties are links", []store.ActivityRow{
			del("links", "l1", row{"from_task_id": "t1"}), del("links", "l2", row{"from_task_id": nil}),
			add("artifact_tasks", "at", row{}), add("blocker_waits", "bw", row{}), add("artifacts", "a", row{}),
		}, []string{"File Create 1", "Plan Unlink 1", "Task Unlink 1", "Dependency Link 1", "File Link 1"}}, // ties last
		{"a to-do, and a row that came and went", []store.ActivityRow{
			add("tasks", "t", row{"kind": "todo"}), {Entity: "tasks", ID: "gone"},
		}, []string{"To-do Create 1"}},
	} {
		if got := say(Subjects(tc.rows)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	undo := As(Subjects([]store.ActivityRow{add("tasks", "t1", task), del("tasks", "t2", task), add("notes", "n", row{})}), "Undo")
	if got, want := say(undo), []string{"Task Undo 2", "Note Undo 1"}; !slices.Equal(got, want) {
		t.Errorf("As: %q, want %q", got, want)
	}
}
