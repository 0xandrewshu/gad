package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestSlugReferences: wherever a command takes an ID it takes a
// reference too: a plan's slug, <plan-slug>:<slug>, or a bare slug where the plan is known.
// Output always carries IDs.
func TestSlugReferences(t *testing.T) {
	t.Parallel()
	db := basicDB(t) // plan "basic": phases 1 and 2B, tasks 1.1, 1.2, 2B.1, 2B.1B
	other := struct{ Plan plan.Plan }{}
	if err := json.Unmarshal([]byte(mustRun(t, "plans", "create", "--db", db, `{"plan": {"slug": "other", "title": "Other"},
		"phases": [{"slug": "1", "title": "One"}],
		"tasks": [{"phase_id": "1", "slug": "1.1", "title": "Upstream", "kind": "task", "status": "todo", "priority": "high", "comments": null}]}`)), &other); err != nil {
		t.Fatal(err)
	}
	gad := func(args ...string) string { t.Helper(); return mustRun(t, append(args, "--db", db)...) }
	has := func(out, want, what string) {
		t.Helper()
		if !strings.Contains(out, want) {
			t.Errorf("%s: no %q in\n%s", what, want, out)
		}
	}

	// Positional arguments: a plan by slug, items as <plan-slug>:<slug>.
	has(gad("plans", "get", "--json", "basic"), `"id": "`+basicID+`"`, "plans get basic")
	has(gad("phases", "list", "basic"), `"id": "`+phase1ID+`"`, "phases list basic")
	has(gad("phases", "get", "basic:1"), `"id": "`+phase1ID+`"`, "phases get basic:1")
	has(gad("tasks", "get", "basic:1.1", "basic:1.2"), `"id": "`+task12ID+`"`, "tasks get, two refs")
	has(gad("tasks", "update", "basic:1.1", `{"priority": "low"}`), `"priority": "low"`, "tasks update basic:1.1")
	has(gad("tasks", "list", "basic", "--phase", "1"), `"id": "`+task11ID+`"`, "tasks list --phase 1")

	// Bodies: plan_id by slug, a bare phase slug beside it, a task by full ref.
	created := gad("tasks", "create", `{"plan_id": "basic", "phase_id": "2B", "title": "By slug"}`)
	has(created, `"phase_id": "00000000-0000-7000-8000-000000000005"`, "tasks create with phase_id 2B")
	if strings.Contains(created, `"2B"`) {
		t.Errorf("output carries a slug, not an ID:\n%s", created)
	}
	note := gad("notes", "create", `{"plan_id": "basic", "kind": "log", "task_id": "1.2", "body": "- by slug"}`)
	has(note, `"task_id": "`+task12ID+`"`, "notes create with task_id 1.2")
	// A blocker: the task by full ref; a bare blocking task is the same plan, a full one another.
	b := gad("blockers", "create", `{"blockers": [
		{"task_id": "basic:1.2", "kind": "task", "blocking_task_id": "1.1"},
		{"task_id": "basic:2B.1", "kind": "task", "blocking_task_id": "other:1.1"}]}`)
	has(b, `"blocking_task_id": "`+task11ID+`"`, "blocker on a bare slug")
	otherTask := struct{ Tasks []plan.Task }{}
	if err := json.Unmarshal([]byte(gad("tasks", "list", "other")), &otherTask); err != nil {
		t.Fatal(err)
	}
	has(b, `"blocking_task_id": "`+otherTask.Tasks[0].ID+`"`, "blocker on other:1.1")
	// A link to another plan by slug; bulk update by full ref, and a blocker by its slug.
	has(gad("links", "create", `{"plan_id": "basic", "kind": "related", "to_plan_id": "other"}`), `"to_plan_id": "`+other.Plan.ID+`"`, "link to_plan_id")
	has(gad("tasks", "update", `{"tasks": [{"id": "basic:1.1", "title": "Renamed"}]}`), `"title": "Renamed"`, "bulk update by ref")
	has(gad("blockers", "get", "basic:task_1.2_1.1"), `"slug": "task_1.2_1.1"`, "blockers get basic:task_1.2_1.1")
	// A slug with a colon of its own: the reference splits at the first colon.
	has(gad("blockers", "get", "basic:task_2B.1_other:1.1"), `"slug": "task_2B.1_other:1.1"`, "blockers get basic:task_2B.1_other:1.1")
	// Bare, in a body that names its plan: "task_2B.1_other" isn't a plan, so it's the whole slug.
	has(gad("blockers", "update", `{"blockers": [{"plan_id": "basic", "id": "task_2B.1_other:1.1", "task_id": "1.2"}]}`), `"task_id": "`+task12ID+`"`, "blockers update by a bare slug with a colon")
	has(gad("blockers", "list", "basic", "--task", "1.2"), `"task_id": "`+task12ID+`"`, "blockers list --task 1.2")

	// Refs resolve before the command changes anything: a body that renames 1.2 to 1.8 can't
	// name the task as basic:1.8 in a later item, since 1.8 doesn't exist yet.
	code, _, stderr := runWith("", "tasks", "update", "--db", db, `{"tasks": [{"id": "basic:1.2", "slug": "1.8"}, {"id": "basic:1.8", "title": "x"}]}`)
	if code != ExitError || !strings.Contains(stderr, "tasks[1] (basic:1.8): id: no task 1.8 in plan basic") {
		t.Errorf("rename then ref in one body: exit %d, stderr %q", code, stderr)
	}

	// Errors name the reference.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"tasks", "get", "1.1"}, "1.1: want an ID or <plan-slug>:1.1"},
		{[]string{"tasks", "get", "basic:9.9"}, "task not found: basic:9.9"},
		{[]string{"tasks", "create", `{"plan_id": "basic", "phase_id": "9", "title": "x"}`}, "tasks[0] (null): phase_id: no phase 9 in plan basic"},
		{[]string{"tasks", "create", `{"plan_id": "nope", "phase_id": "1", "title": "x"}`}, "plan_id: plan not found: nope"},
		{[]string{"tasks", "update", `{"tasks": [{"id": "1.1", "title": "x"}]}`}, "id: 1.1: want an ID or <plan-slug>:1.1"},
		{[]string{"plans", "update", basicID, `{"slug": "a:b"}`}, "can't contain a colon"},
	} {
		code, _, stderr := runWith("", append(tc.args, "--db", db)...)
		if code == ExitOK || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: exit %d, stderr %q; want %q", tc.args, code, stderr, tc.want)
		}
	}
}
