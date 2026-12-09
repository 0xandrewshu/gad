package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

// twoPlans stores basic and a second plan, "other" (basic.md converted again, so new IDs), and
// returns the database and other's document.
func twoPlans(t *testing.T) (string, plan.Document) {
	t.Helper()
	db := storedDB(t)
	js := mustRun(t, "plans", "convert", "--slug", "other", "../testdata/plans/basic.md")
	mustRunIn(t, js, "plans", "create", "--db", db)
	var d plan.Document
	if err := json.Unmarshal([]byte(js), &d); err != nil {
		t.Fatal(err)
	}
	return db, d
}

func taskID(d plan.Document, slug string) string {
	for _, t := range d.Tasks {
		if t.Slug == slug {
			return t.ID
		}
	}
	return ""
}

func blockerOf(t *testing.T, out string) plan.StoredBlocker {
	t.Helper()
	var d plan.BlockerDocument
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return d.Blocker
}

func blockersOf(t *testing.T, out string) []plan.StoredBlocker {
	t.Helper()
	var l plan.BlockerList
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return l.Blockers
}

func linkOf(t *testing.T, out string) plan.StoredLink {
	t.Helper()
	var d plan.LinkDocument
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return d.Link
}

func linksOf(t *testing.T, out string) []plan.StoredLink {
	t.Helper()
	var l plan.LinkList
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return l.Links
}

// runOK runs gad and returns stdout and stderr, failing the test on a non-zero exit.
func runOK(t *testing.T, stdin string, args ...string) (string, string) {
	t.Helper()
	code, out, stderr := runWithIDs(stdin, plan.NewID, args...)
	if code != ExitOK {
		t.Fatalf("gad %v: exit %d: %s", args, code, stderr)
	}
	return out, stderr
}

func statusIn(t *testing.T, db, taskID string) plan.Status {
	t.Helper()
	var d plan.TaskDocument
	if err := json.Unmarshal([]byte(mustRun(t, "tasks", "get", taskID, "--db", db)), &d); err != nil {
		t.Fatal(err)
	}
	return d.Task.Status
}

func TestBlockersCommands(t *testing.T) {
	t.Parallel()
	db, other := twoPlans(t)
	other2B1 := taskID(other, "2B.1")

	// create: a user blocker on basic 1.2 (⌛) blocks it.
	out, stderr := runOK(t, "", "blockers", "create", `{"holds": ["`+task12ID+`"], "kind": "user_action", "title": "approve the schema"}`, "--db", db)
	checkSchema(t, "blocker.v1.json", out)
	mine := blockerOf(t, out)
	if mine.Slug != "B1" || !mine.Open || mine.TaskRef != "basic:B1" || !slices.Equal(mine.Holds, []string{task12ID}) || mine.PlanID != basicID {
		t.Errorf("created %+v", mine)
	}
	if !strings.Contains(stderr, "gad: warning: basic:1.2: ⌛ → 🚫: it has an open blocker (B1: user: approve the schema)") {
		t.Errorf("stderr: %s", stderr)
	}
	if st := statusIn(t, db, task12ID); st != plan.StatusBlocked {
		t.Errorf("1.2 is %s", st)
	}
	// And one on the other plan, with a dry run first.
	body := `{"holds": ["` + other2B1 + `"], "kind": "user_action", "title": "pick a name"}`
	if _, stderr := runOK(t, "", "blockers", "create", body, "--db", db, "--dry-run"); !strings.Contains(stderr, "dry run: nothing saved") {
		t.Errorf("dry run: %s", stderr)
	}
	theirs := blockerOf(t, mustRun(t, "blockers", "create", body, "--db", db))

	// The "waiting on me" list, across plans, oldest first.
	out = mustRun(t, "blockers", "list", "--kind", "user", "--open", "--db", db)
	checkSchema(t, "blockers.v1.json", out)
	if got := blockersOf(t, out); len(got) != 2 || got[0].ID != mine.ID || got[1].TaskRef != "other:B1" || !slices.Equal(got[1].Holds, []string{other2B1}) {
		t.Fatalf("waiting on me: %+v", got)
	}

	// Clearing: an outcome sets resolved_at, adds a Work Log entry, and 1.2 goes to ⬜ (it had no
	// entry before that).
	out, stderr = runOK(t, "", "blockers", "update", mine.ID, `{"outcome": "approved", "review": "Checked."}`, "--db", db)
	resolved := blockerOf(t, out)
	if resolved.ResolvedAt == nil || resolved.Outcome == nil || *resolved.Outcome != "approved" || resolved.Open {
		t.Errorf("resolved: %+v", resolved)
	}
	if !strings.Contains(stderr, "basic:1.2: 🚫 → ⬜: its blockers have closed") {
		t.Errorf("stderr: %s", stderr)
	}
	logs := notesOf(t, mustRun(t, "notes", "list", basicID, "--kind", "log", "--task", task12ID, "--db", db))
	want := "- " + (*resolved.ResolvedAt)[:10] + ": blocker resolved (user: approve the schema): approved"
	if len(logs) != 1 || logs[0].Title != "Task 1.2" || logs[0].Body != want {
		t.Errorf("work log: %+v", logs)
	}
	if got := blockersOf(t, mustRun(t, "blockers", "list", "--kind", "user", "--open", "--db", db)); len(got) != 1 || got[0].ID != theirs.ID {
		t.Errorf("after resolving: %+v", got)
	}
	// Opening it again drops the outcome; 1.2 is blocked again.
	reopened := blockerOf(t, mustRun(t, "blockers", "update", mine.ID, `{"resolved_at": null}`, "--db", db))
	if reopened.ResolvedAt != nil || reopened.Outcome != nil || !reopened.Open {
		t.Errorf("reopened: %+v", reopened)
	}

	// A task blocker across plans, and the loop it can't close.
	wait := blockerOf(t, mustRun(t, "blockers", "create", `{"task_id": "`+other2B1+`", "kind": "task", "blocking_task_id": "`+task2B1ID+`"}`, "--db", db))
	if *wait.BlockingTaskRef != "basic:2B.1" {
		t.Errorf("cross-plan blocker: %+v", wait)
	}
	code, _, stderr := runWithIDs("", plan.NewID, "blockers", "create", `{"task_id": "`+task2B1ID+`", "kind": "task", "blocking_task_id": "`+other2B1+`"}`, "--db", db)
	if code != ExitError || !strings.Contains(stderr, "would close a loop") {
		t.Errorf("loop: exit %d: %s", code, stderr)
	}

	// Item errors name the item.
	for _, tc := range []struct{ body, want string }{
		{`{"kind": "external", "title": "x"}`, "task_id is required"},
		{`{"kind": "user_action", "title": "x"}`, "give holds (the tasks that wait on it), or plan_id"},
		{`{"kind": "user_action", "title": "x", "task_id": "` + task12ID + `"}`, "takes no task_id: list the tasks that wait on it in holds"},
		{`{"kind": "external", "title": "x", "task_id": "` + task12ID + `", "holds": ["` + task12ID + `"]}`, "has no holds or waits_on"},
		{`{"task_id": "` + task12ID + `", "kind": "soon"}`, `unknown kind "soon"`},
		{`{"holds": ["` + task12ID + `"], "kind": "user_action"}`, "needs a title"},
		{`{"task_id": "` + task12ID + `", "kind": "task", "blocking_task_id": "00000000-0000-7000-8000-0000000000ff"}`, "is not a stored task"},
		{`{"blockers": [{"holds": ["` + task12ID + `"], "kind": "user_action", "title": "a", "sql": 1}]}`, "blockers[0] (null): unknown field \"sql\""},
	} {
		if code, _, stderr := runWithIDs("", plan.NewID, "blockers", "create", tc.body, "--db", db); code != ExitError || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d: %s", tc.body, code, stderr)
		}
	}

	// get several prints a list; delete prints what it deleted, and create restores it.
	if got := blockersOf(t, mustRun(t, "blockers", "get", theirs.ID, wait.ID, "--db", db)); len(got) != 2 {
		t.Errorf("get: %+v", got)
	}
	// Only one that nothing waits on can be deleted.
	if code, _, stderr := runWithIDs("", plan.NewID, "blockers", "delete", theirs.ID, "--db", db); code != ExitError || !strings.Contains(stderr, "blocker B1 can't be deleted: other:2B.1 waits on it") {
		t.Errorf("exit %d: %s", code, stderr)
	}
	if got := blockerOf(t, mustRun(t, "blockers", "update", theirs.ID, `{"holds": [], "waits_on": ["2B.1"]}`, "--db", db)); len(got.Holds) != 0 || !slices.Equal(got.WaitsOn, []string{other2B1}) {
		t.Errorf("updated %+v", got)
	}
	deleted, _ := runOK(t, "", "blockers", "delete", theirs.ID, "--db", db)
	if blockerOf(t, deleted).ID != theirs.ID {
		t.Errorf("delete printed %s", deleted)
	}
	restored := blockerOf(t, mustRun(t, "blockers", "create", deleted, "--db", db))
	if restored.ID != theirs.ID || restored.Slug != theirs.Slug || !slices.Equal(restored.WaitsOn, []string{other2B1}) {
		t.Errorf("restored %+v", restored)
	}
	// Deleting every blocker of a 🚫 task leaves it 🚫, with a warning.
	listed := mustRun(t, "blockers", "list", other.Plan.ID, "--task", other2B1, "--db", db)
	_, stderr = runOK(t, listed, "blockers", "delete", "--db", db)
	if !strings.Contains(stderr, "other 2B.1: stays 🚫 with no open blocker") {
		t.Errorf("stderr: %s", stderr)
	}
	if got := blockersOf(t, mustRun(t, "blockers", "list", other.Plan.ID, "--db", db)); len(got) != 1 || got[0].ID != theirs.ID {
		t.Errorf("left %+v", got)
	}
}

func TestLinksCommands(t *testing.T) {
	t.Parallel()
	db, other := twoPlans(t)

	out := mustRun(t, "links", "create", `{"plan_id": "`+basicID+`", "kind": "related", "to_plan_id": "`+other.Plan.ID+`", "title": "shares the schema"}`, "--db", db)
	checkSchema(t, "link.v1.json", out)
	rel := linkOf(t, out)
	if rel.Slug != "related_plan_other" || rel.Orphan || rel.FromRef != "basic" || *rel.ToRef != "other" {
		t.Errorf("related: %+v", rel)
	}
	pr := linkOf(t, mustRun(t, "links", "create", `{"plan_id": "`+basicID+`", "kind": "related", "to_ref": "PR #9"}`, "--db", db))
	if !pr.Orphan || *pr.ToRef != "PR #9" || pr.Slug != "related_plan_pr-9" {
		t.Errorf("orphan: %+v", pr)
	}
	// Text naming a stored task is linked.
	byText := linkOf(t, mustRun(t, "links", "create", `{"plan_id": "`+basicID+`", "kind": "replaced_by", "from_task_id": "`+task2B1ID+`", "to_ref": "other:1.2", "title": "moved"}`, "--db", db))
	if byText.Orphan || string(byText.ToTaskID) != taskID(other, "1.2") || byText.FromRef != "basic:2B.1" {
		t.Errorf("by text: %+v", byText)
	}

	// A related link shows from both ends; the replaced_by link only from its own plan.
	out = mustRun(t, "links", "list", other.Plan.ID, "--db", db)
	checkSchema(t, "links.v1.json", out)
	if got := linksOf(t, out); len(got) != 1 || got[0].ID != rel.ID {
		t.Errorf("other's links: %+v", got)
	}
	if got := linksOf(t, mustRun(t, "links", "list", basicID, "--kind", "related", "--db", db)); len(got) != 2 {
		t.Errorf("basic's related: %+v", got)
	}
	if got := linksOf(t, mustRun(t, "links", "list", basicID, "--task", task2B1ID, "--db", db)); len(got) != 1 || got[0].ID != byText.ID {
		t.Errorf("--task: %+v", got)
	}

	// update: retarget to text, which makes it an orphan.
	up := linkOf(t, mustRun(t, "links", "update", rel.ID, `{"to_plan_id": null, "to_ref": "somewhere else"}`, "--db", db))
	if !up.Orphan || *up.ToRef != "somewhere else" || up.ToPlanID != "" {
		t.Errorf("updated: %+v", up)
	}
	if code, _, stderr := runWithIDs("", plan.NewID, "links", "update", rel.ID, `{"to_ref": null}`, "--db", db); code != ExitError || !strings.Contains(stderr, "an orphan link needs to_ref") {
		t.Errorf("orphan to_ref null: exit %d: %s", code, stderr)
	}
	if code, _, stderr := runWithIDs("", plan.NewID, "links", "create", `{"plan_id": "`+basicID+`", "kind": "related"}`, "--db", db); code != ExitError || !strings.Contains(stderr, "a link needs a target") {
		t.Errorf("no target: exit %d: %s", code, stderr)
	}

	// delete and restore.
	deleted := mustRun(t, "links", "delete", pr.ID, byText.ID, "--db", db)
	if got := linksOf(t, deleted); len(got) != 2 {
		t.Fatalf("deleted %s", deleted)
	}
	restored := linksOf(t, mustRun(t, "links", "create", deleted, "--db", db))
	if len(restored) != 2 || restored[0].ID != pr.ID || restored[1].Slug != byText.Slug {
		t.Errorf("restored %+v", restored)
	}
}

// list output, edited to give an outcome, clears: its "resolved_at": null doesn't stop it.
func TestClearFromListOutput(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	mustRun(t, "blockers", "create", `{"holds": ["`+task12ID+`"], "kind": "user_action", "title": "approve"}`, "--db", db)
	listed := mustRun(t, "blockers", "list", basicID, "--open", "--db", db)
	got := blockersOf(t, mustRunIn(t, strings.Replace(listed, `"outcome": null`, `"outcome": "approved", "review": "Checked."`, 1), "blockers", "update", "--db", db))
	if len(got) != 1 || got[0].ResolvedAt == nil || got[0].Open {
		t.Fatalf("got %+v", got)
	}
	// get output sent back with resolved_at null and the outcome unchanged reopens it.
	var d plan.BlockerDocument
	if err := json.Unmarshal([]byte(mustRun(t, "blockers", "get", got[0].ID, "--db", db)), &d); err != nil {
		t.Fatal(err)
	}
	d.Blocker.ResolvedAt = nil
	body, _ := json.Marshal(d)
	if b := blockerOf(t, mustRunIn(t, string(body), "blockers", "update", got[0].ID, "--db", db)); b.ResolvedAt != nil || b.Outcome != nil || !b.Open {
		t.Errorf("reopened %+v", b)
	}
}

// TestResolveTaskWait: resolving a task's wait on a task by hand deletes the wait; the command still
// prints it, resolved, and the task that waited is no longer blocked.
func TestResolveTaskWait(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	wait := blockerOf(t, mustRun(t, "blockers", "create", `{"task_id": "`+task2B1ID+`", "kind": "task", "blocking_task_id": "`+task12ID+`"}`, "--db", db))
	if st := statusIn(t, db, task2B1ID); st != plan.StatusBlocked {
		t.Fatalf("2B.1 is %s, want blocked", st)
	}
	out, stderr := runOK(t, "", "blockers", "update", wait.ID, `{"outcome": "done another way"}`, "--db", db)
	if got := blockerOf(t, out); got.ID != wait.ID || got.ResolvedAt == nil || got.Open {
		t.Errorf("resolved: %+v", got)
	}
	if st := statusIn(t, db, task2B1ID); st == plan.StatusBlocked {
		t.Errorf("2B.1 is still blocked; stderr: %s", stderr)
	}
}
