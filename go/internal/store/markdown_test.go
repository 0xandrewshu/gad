package store

import (
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
)

// A markdown plan names targets in other plans as text ("plan-b:1.1"); the store finds them by
// slug, so a convert, save, render, convert, save round trip changes nothing.
const mdPlan = `# Markdown refs

Do it.

- **Created**: 2026-11-30
- **Origin**: plan-b
- **Related Plans**: (none)

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------------|
|| **Phase 1: One** ||||
| 1.1 | First | ⬜ TODO | High | |
| 1.2 | Second | ⬜ TODO | Medium | |

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|
| 1.1 | plan-b:1.1 | task | | open |
| 1.2 | plan-z:9.9 | task | | open |
| 1.2 | user | user | approve | cleared 2026-11-29: approved |

## Links

| From | Kind | To | Note |
|------|------|----|------|
| plan | origin | plan-b | |
| 1.2 | related | plan-b:1.2 | |
| plan | related | PR #12 | |
`

func TestMarkdownRefsResolve(t *testing.T) {
	s, _, warns := blockedFixture(t) // plan-b stored
	d, _, err := mdplan.Parse([]byte(mdPlan), "md-refs", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	save(t, s, d)
	got := load(t, s, "md-refs")

	b1 := blockerBySlug(got, "task_1.1_plan-b:1.1")
	if string(b1.BlockingTaskID) != planB11 || b1.Kind != plan.BlockerTask {
		t.Errorf("task_1.1_plan-b:1.1 = %+v, want a task blocker on plan-b:1.1", b1)
	}
	b2 := blockerBySlug(got, "external_1.2_1")
	if b2.Kind != plan.BlockerExternal || b2.Title != "plan-z:9.9" || b2.BlockingTaskID != "" {
		t.Errorf("external_1.2_1 = %+v, want external plan-z:9.9", b2)
	}
	if !strings.Contains(strings.Join(*warns, "\n"), "blocker task_1.2_plan-z:9.9: waits on plan-z:9.9, which isn't stored; saved as an external blocker") {
		t.Errorf("warnings: %q", *warns)
	}
	if o := linkBySlug(got, "origin_plan_plan-b"); o.Orphan || string(o.ToPlanID) != planBID || o.ToTaskID != "" {
		t.Errorf("origin_plan_plan-b = %+v, want a link to plan-b", o)
	}
	if r := linkBySlug(got, "related_1.2_plan-b:1.2"); r.Orphan || string(r.ToTaskID) != planB12 {
		t.Errorf("related_1.2_plan-b:1.2 = %+v, want a link to plan-b:1.2", r)
	}
	if r := linkBySlug(got, "related_plan_pr-12"); !r.Orphan || *r.ToRef != "PR #12" {
		t.Errorf("related_plan_pr-12 = %+v, want an orphan", r)
	}

	// Cleared by a command, at a time of day.
	at := "2026-11-29T15:04:05Z"
	blockerBySlug(got, "user_1.2_1").ClearedAt = &at
	save(t, s, got)
	got = load(t, s, "md-refs")

	// Render and convert again: nothing changes, not even the cleared time of day.
	stored := blockerBySlug(got, "user_1.2_1").ClearedAt
	again, _, err := mdplan.Parse(mdplan.Render(got), "md-refs", plan.NewID)
	if err != nil {
		t.Fatalf("parse of render: %v\n%s", err, mdplan.Render(got))
	}
	if r := save(t, s, again); r.Changed {
		t.Errorf("saving the round trip changed the plan:\n%s", mdplan.Render(got))
	}
	if c := blockerBySlug(load(t, s, "md-refs"), "user_1.2_1").ClearedAt; *c != at || *stored != at {
		t.Errorf("cleared_at %s, was %s", *c, *stored)
	}
}

// Orphan links in other plans that name a plan get linked when it's stored.
func TestOrphansResolveOnImport(t *testing.T) {
	s, _ := openTemp(t)
	var warns []string
	s.SetWarn(func(m string) { warns = append(warns, m) })
	src := strings.Replace(mdPlan, "| plan | origin | plan-b | |", "| plan | origin | `plans/plan-b.md` Task 1.1 | |", 1)
	src = strings.Replace(src, "| 1.2 | related | plan-b:1.2 | |", "| 1.2 | related | ../archive/plan-b.md | |\n| 1.1 | related | plan-b:9.9 | |", 1)
	d, _, err := mdplan.Parse([]byte(src), "md-refs", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	save(t, s, d) // plan-b isn't stored: all orphans
	for _, l := range load(t, s, "md-refs").Links {
		if l.Kind != plan.LinkReplacedBy && !l.Orphan {
			t.Fatalf("%s linked before plan-b exists: %+v", l.Slug, l)
		}
	}

	save(t, s, planB())
	got := load(t, s, "md-refs")
	if o := linkBySlug(got, "origin_plan_plans-plan-b.md-task-1.1"); o.Orphan || string(o.ToTaskID) != planB11 {
		t.Errorf("origin_plan_plans-plan-b.md-task-1.1 = %+v, want plan-b:1.1", o)
	}
	if r := linkBySlug(got, "related_1.2_..-archive-plan-b.md"); r.Orphan || string(r.ToPlanID) != planBID || r.ToTaskID != "" {
		t.Errorf("related_1.2_..-archive-plan-b.md = %+v, want plan-b", r)
	}
	if r := linkBySlug(got, "related_1.1_plan-b:9.9"); !r.Orphan || *r.ToRef != "plan-b:9.9" {
		t.Errorf("related_1.1_plan-b:9.9 = %+v, want still an orphan (no task 9.9)", r)
	}
	if r := linkBySlug(got, "related_plan_pr-12"); !r.Orphan {
		t.Errorf("related_plan_pr-12 = %+v, want still an orphan", r)
	}
	if !strings.Contains(strings.Join(warns, "\n"), "md-refs origin_plan_plans-plan-b.md-task-1.1: linked to plan-b:1.1 (it was text, \"`plans/plan-b.md` Task 1.1\")") {
		t.Errorf("warnings: %q", warns)
	}
}

// A blocker on a task in another plan renders open until that task is done, then satisfied:
// load fills blocking_task_status, so render needn't read the other plan.
func TestCrossPlanBlockerState(t *testing.T) {
	s, _ := openTemp(t)
	b := planB()
	save(t, s, b)
	save(t, s, refsFixture(t))
	row := "| 1.3 | plan-b:1.1 | task | | "
	md := string(mdplan.Render(load(t, s, "blockers-links")))
	if !strings.Contains(md, row+"open <!--") {
		t.Fatalf("plan-b:1.1 in progress: want an open row %q:\n%s", row, md)
	}
	b.Tasks[0].Status = plan.StatusCompleted
	save(t, s, b)
	md = string(mdplan.Render(load(t, s, "blockers-links")))
	if !strings.Contains(md, row+"satisfied <!--") {
		t.Fatalf("plan-b:1.1 done: want a satisfied row %q:\n%s", row, md)
	}
	// satisfied isn't data: after one trip through markdown (the JSON fixture gains its section
	// heading notes), the next one changes nothing and still renders satisfied.
	for i := 0; i < 2; i++ {
		again, _, err := mdplan.Parse([]byte(md), "blockers-links", plan.NewID)
		if err != nil {
			t.Fatal(err)
		}
		if r := save(t, s, again); i == 1 && r.Changed {
			t.Errorf("saving the render back changed the plan")
		}
		md = string(mdplan.Render(load(t, s, "blockers-links")))
	}
	if !strings.Contains(md, row+"satisfied <!--") {
		t.Errorf("after the round trip: want a satisfied row:\n%s", md)
	}
}
