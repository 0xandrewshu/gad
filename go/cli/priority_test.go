package cli

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// A task takes any of the five priorities: from JSON and from markdown, which prints it as
// it reads it, and tasks next takes the highest first.
func TestTaskPriorities(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	mustRun(t, "tasks", "update", task12ID, `{"status": "paused"}`, "--db", db)
	add := func(title string, p plan.Priority) string {
		t.Helper()
		mustRun(t, "tasks", "create", `{"phase_id": "`+phase2BID+`", "title": "`+title+`", "priority": "`+string(p)+`"}`, "--db", db)
		for _, k := range planOf(t, db).Tasks {
			if k.Title == title {
				return k.ID
			}
		}
		t.Fatalf("no task %s", title)
		return ""
	}
	add("First in the list", plan.PriorityHigh)
	last := add("Last in the list", plan.PriorityHighest)
	if got := nextOf(t, mustRun(t, "tasks", "next", basicID, "--db", db)).Task; got == nil || got.ID != last {
		t.Fatalf("next: %+v, want the highest", got)
	}

	// Each is written in markdown and read back the same, in the task's own part and in the Task List.
	priority := func(d plan.Document) plan.Priority {
		t.Helper()
		i := slices.IndexFunc(d.Tasks, func(k plan.Task) bool { return k.ID == last })
		if i < 0 {
			t.Fatal("the task is gone")
		}
		return d.Tasks[i].Priority
	}
	was := plan.PriorityHighest
	for _, p := range []plan.Priority{plan.PriorityLowest, plan.PriorityLow, plan.PriorityMedium, plan.PriorityHigh, plan.PriorityHighest} {
		part := mustRun(t, "tasks", "get", last, "--markdown", "--db", db)
		line := "**Priority**: " + was.Label() + "\n"
		if !strings.Contains(part, line) {
			t.Fatalf("tasks get --markdown lacks %q:\n%s", line, part)
		}
		mustRunIn(t, strings.Replace(part, line, "**Priority**: "+p.Label()+"\n", 1), "tasks", "update", "--db", db)
		if got := priority(planOf(t, db)); got != p {
			t.Fatalf("set to %s in markdown, stored as %q", p, got)
		}
		page, _, err := mdplan.Parse([]byte(mustRun(t, "plans", "render", basicID, "--db", db)), "p", plan.NewID)
		if err != nil {
			t.Fatal(err)
		}
		if got := priority(page); got != p {
			t.Errorf("%s read back from the Task List as %q", p, got)
		}
		was = p
	}
}

// A plan's priority: plans create takes one, medium without it; plans update sets
// it alone, and in a whole document only when named; the file that sync pull writes carries it, and pushing an edited
// line changes it. plans list --priority keeps plans with any of the given ones. Through a server it's all the same.
func TestPlanPriorities(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	list := func(want string, args ...string) {
		t.Helper()
		code, out, stderr := tw.same("", append([]string{"plans", "list", "--all-repos"}, args...)...)
		var l plan.List
		if err := json.Unmarshal([]byte(out), &l); err != nil || code != ExitOK {
			t.Fatalf("%v: exit %d, %v, %s", args, code, err, stderr)
		}
		var got []string
		for _, p := range l.Plans {
			got = append(got, p.Slug+":"+string(p.Priority))
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%v: %v, want %s", args, got, want)
		}
	}
	list("basic:medium other:medium")
	code, out, stderr := tw.same("", "plans", "update", "basic", `{"priority": "highest"}`)
	if code != ExitOK {
		t.Fatalf("update: exit %d, %s", code, stderr)
	}
	checkSchema(t, "plan.v1.json", out)
	tw.same("", "plans", "update", "other", `{"title": "Other, renamed"}`)
	list("basic:highest other:medium")
	list("basic:highest", "--priority", "high,highest")
	list("other:medium", "--priority", "medium", "--priority", "low")
	list("", "--priority", "lowest")
	for _, args := range [][]string{
		{"plans", "update", "basic", `{"priority": "urgent"}`}, {"plans", "list", "--priority", "High"},
	} {
		if code, _, stderr := tw.same("", args...); code != ExitUsage || !strings.Contains(stderr, "want "+plan.PriorityNames) {
			t.Errorf("%v: exit %d, %s", args, code, stderr)
		}
	}
}

// plans create and the file sync pull writes, for a plan's priority.
func TestPlanPriorityCreateAndFile(t *testing.T) {
	md, db := syncDir(t)
	priority := func(out string) plan.Priority {
		t.Helper()
		var d plan.Document
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("%v:\n%s", err, out)
		}
		return d.Plan.Priority
	}
	if got := priority(mustRun(t, "plans", "create", `{"title": "Soon", "slug": "soon", "priority": "high"}`, "--db", db)); got != plan.PriorityHigh {
		t.Errorf("create with high: %q", got)
	}
	if got := priority(mustRun(t, "plans", "create", `{"title": "Some day", "slug": "some-day"}`, "--db", db)); got != plan.PriorityMedium {
		t.Errorf("create without one: %q", got)
	}
	if code, _, stderr := runWith("", "plans", "create", `{"title": "Bad", "priority": "P1"}`, "--db", db); code == ExitOK || !strings.Contains(stderr, `priority "P1": want`) {
		t.Errorf("create with a bad one: exit %d, %s", code, stderr)
	}

	f, _ := pushOK(t, md, db)
	stored := func() plan.Priority {
		t.Helper()
		return priority(mustRun(t, "plans", "get", "--json", f.PlanID, "--db", db))
	}
	doc := mustRun(t, "plans", "update", f.PlanID, `{"priority": "low"}`, "--db", db)
	mustRunIn(t, strings.Replace(doc, `"priority": "low"`, `"status": "active"`, 1), "plans", "update", f.PlanID, "--db", db)
	if got := stored(); got != plan.PriorityLow {
		t.Errorf("after a whole document without one: %q", got)
	}
	editFile(t, md, "| 1.1 | First |", "| 1.1 | First, edited |")
	pushOK(t, md, db) // the file was written while the plan was medium, so it has no line
	if got := stored(); got != plan.PriorityLow {
		t.Errorf("after a push without the line: %q", got)
	}
	mustRun(t, "sync", "pull", f.PlanID, "--dir", filepath.Dir(md), "--db", db)
	editFile(t, md, "- **Priority**: Low", "- **Priority**: Medium")
	pushOK(t, md, db)
	if got := stored(); got != plan.PriorityMedium {
		t.Errorf("after a push of Medium: %q", got)
	}
}

// blockers create and update take a priority for every kind, also on a question that was asked already, whose
// text can't change. Waits on the same task share it, and a file pushed without the line keeps it.
func TestBlockerPriorities(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	one := func(want plan.Priority, args ...string) plan.StoredBlocker {
		t.Helper()
		code, out, stderr := tw.same("", append([]string{"blockers"}, args...)...)
		if code != ExitOK {
			t.Fatalf("%v: exit %d, %s", args, code, stderr)
		}
		checkSchema(t, "blocker.v1.json", out)
		b := blockerOf(t, out)
		if b.Priority != want {
			t.Errorf("%v: %q, want %q", args, b.Priority, want)
		}
		return b
	}
	one(plan.PriorityHigh, "create", `{"holds": ["basic:1.2"], "kind": "user_question", "title": "Which one?", "body": "- A: This\n- B: That", "priority": "high"}`)
	one(plan.PriorityMedium, "create", `{"holds": ["basic:1.2"], "kind": "user_action", "title": "Merge it"}`)
	one(plan.PriorityLow, "create", `{"task_id": "basic:1.2", "kind": "external", "title": "Quota", "priority": "low"}`)
	one(plan.PriorityMedium, "create", `{"task_id": "basic:1.2", "kind": "task", "blocking_task_id": "basic:1.1"}`)

	q := one(plan.PriorityHighest, "update", "basic:B1", `{"priority": "highest"}`)
	if q.Title != "Which one?" || q.UpdatedAt != q.CreatedAt {
		t.Errorf("its priority changed more than that: %+v", q)
	}
	one(plan.PriorityLowest, "update", "basic:B2", `{"priority": "lowest"}`)
	if code, _, stderr := tw.same("", "blockers", "update", "basic:B1", `{"priority": "urgent"}`); code != ExitError || !strings.Contains(stderr, `priority "urgent": want `+plan.PriorityNames) {
		t.Errorf("an unknown level: exit %d, %s", code, stderr)
	}

	for _, slug := range []string{"external_1.2_1", "task_1.2_1.1"} {
		one(plan.PriorityHigh, "update", "basic:"+slug, `{"priority": "high"}`)
	}
	one(plan.PriorityHigh, "create", `{"task_id": "basic:2B.1", "kind": "task", "blocking_task_id": "basic:1.1"}`)
}

// A question on a request has one too.
func TestRequestBlockerPriority(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	mustRun(t, "requests", "create", `{"kind": "general", "body": "Look into it."}`, "--db", db)
	out := mustRun(t, "blockers", "create", `{"blockers": [
		{"request_id": "1", "kind": "user_question", "title": "Which?", "body": "- A: x\n- B: y", "priority": "highest"},
		{"request_id": "1", "kind": "user_action", "title": "Push it"}]}`, "--db", db)
	checkSchema(t, "request.v1.json", out)
	var r struct {
		Request struct {
			Blockers []struct{ Priority plan.Priority }
		}
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if b := r.Request.Blockers; len(b) != 2 || b[0].Priority != plan.PriorityHighest || b[1].Priority != plan.PriorityMedium {
		t.Errorf("%+v", b)
	}
	if code, _, stderr := runWith("", "blockers", "create", `{"request_id": "1", "kind": "user_action", "title": "No", "priority": "P1"}`, "--db", db); code == ExitOK || !strings.Contains(stderr, `priority "P1": want`) {
		t.Errorf("exit %d, %s", code, stderr)
	}
}

// TestRequestPriority: requests create takes a priority, requests update changes it and its blockers', and list and get
// print it.
func TestRequestPriority(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	get := func(out string) store.Request {
		t.Helper()
		return outputOf[struct{ Request store.Request }](t, "request.v1.json", out).Request
	}
	if r := get(mustRun(t, "requests", "create", `{"body": "One."}`, "--db", db)); r.Priority != plan.PriorityMedium {
		t.Errorf("without one: %q", r.Priority)
	}
	if r := get(mustRun(t, "requests", "create", `{"body": "Two.", "priority": "highest"}`, "--db", db)); r.Priority != plan.PriorityHighest {
		t.Errorf("with one: %q", r.Priority)
	}
	mustRun(t, "blockers", "create", `{"request_id": "1", "kind": "user_action", "title": "Push it"}`, "--db", db)
	r := get(mustRun(t, "requests", "update", "1", `{"priority": "low", "blockers": [{"slug": "B1", "priority": "high"}]}`, "--db", db))
	if r.Priority != plan.PriorityLow || r.Blockers[0].Priority != plan.PriorityHigh {
		t.Errorf("updated: %q, its blocker %q", r.Priority, r.Blockers[0].Priority)
	}
	get(mustRun(t, "requests", "update", "1", `{"priority": "high"}`, "--dry-run", "--db", db))
	list := outputOf[struct{ Requests []store.Request }](t, "requests.v1.json", mustRun(t, "requests", "list", "--db", db)).Requests
	if len(list) != 2 || list[0].Priority != plan.PriorityLow || list[1].Priority != plan.PriorityHighest {
		t.Errorf("list: %+v", list)
	}
	for _, c := range []struct {
		in, want string
		code     int
	}{
		{`{"priority": "P1"}`, `priority "P1": want`, ExitUsage},
		{`{}`, `give "priority", "blockers" or both`, ExitUsage},
		{`{"title": "New"}`, "title", ExitError},
		{`{"blockers": [{"slug": "B1"}]}`, `blockers[0]: want its "priority"`, ExitError},
		{`{"blockers": [{"priority": "low"}]}`, `blockers[0]: want its "slug"`, ExitError},
		{`{"priority": "high", "blockers": [{"slug": "B7", "priority": "low"}]}`, "request 1 has no blocker B7", ExitError},
	} {
		if code, out, stderr := runWith("", "requests", "update", "1", c.in, "--db", db); code != c.code || out != "" || !strings.Contains(stderr, c.want) {
			t.Errorf("%s: exit %d, %s\nwant %q", c.in, code, stderr, c.want)
		}
	}
	if code, _, stderr := runWith("", "requests", "create", `{"body": "x", "priority": "P1"}`, "--db", db); code == ExitOK || !strings.Contains(stderr, `priority "P1": want`) {
		t.Errorf("create: exit %d, %s", code, stderr)
	}
	// A finished one can still be ranked, and its blockers stay as they are.
	mustRun(t, "requests", "cancel", "1", "--db", db)
	if r := get(mustRun(t, "requests", "update", "1", `{"priority": "lowest"}`, "--db", db)); r.Priority != plan.PriorityLowest {
		t.Errorf("finished: %q", r.Priority)
	}
	if code, _, stderr := runWith("", "requests", "update", "1", `{"blockers": [{"slug": "B1", "priority": "low"}]}`, "--db", db); code != ExitError || !strings.Contains(stderr, "stay as they are") {
		t.Errorf("a finished one's blocker: exit %d, %s", code, stderr)
	}
}
