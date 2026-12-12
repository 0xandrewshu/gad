package mdplan

import (
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestPriorityInHeader: a plan's priority is the header's **Priority** item, before
// its tags; a medium plan has none. Only one of the five levels outside a code block is read as it.
func TestPriorityInHeader(t *testing.T) {
	created := "- **Created**: 2026-12-11"
	for _, c := range []struct {
		p    plan.Plan
		want string
	}{
		{plan.Plan{Priority: plan.PriorityMedium}, created},
		{plan.Plan{}, created},
		{plan.Plan{Priority: plan.PriorityHighest}, created + "\n- **Priority**: Highest"},
		{plan.Plan{Priority: plan.PriorityLow, Tags: []string{"cli", "ui"}}, created + "\n- **Priority**: Low\n- **Tags**: cli, ui"},
	} {
		if got := withPlanItems(created, c.p); got != c.want {
			t.Errorf("%+v:\n%s\nwant\n%s", c.p, got, c.want)
		}
	}
	for _, c := range []struct {
		header string
		want   plan.Priority
		kept   int // lines left
	}{
		{created + "\n- **Priority**: High", plan.PriorityHigh, 1},
		{created + "\n- **Priority**:  lowest ", plan.PriorityLowest, 1},
		{created + "\n- **Priority**: Medium", plan.PriorityMedium, 1},
		{created, "", 1},
		{created + "\n- **Priority**: High\n- **Priority**: Low", plan.PriorityHigh, 1}, // neither stays in the note
		{created + "\n- **Priority**: P1, see the roadmap", "", 2},                      // the plan's own words
		{"```md\n- **Priority**: High\n```", "", 3},
	} {
		lines, got := cutPriority(strings.Split(c.header, "\n"))
		if got != c.want || len(lines) != c.kept {
			t.Errorf("%q: %q and %d lines, want %q and %d", c.header, got, len(lines), c.want, c.kept)
		}
	}
}

// TestPriorityOfBlockers: a question or an action has a **Priority** line after its State, which a medium one
// doesn't. A file without the line says nothing of the priority, so that a push keeps it, and the page has every one's.
func TestPriorityOfBlockers(t *testing.T) {
	const md = `# Shop

- **Created**: 2026-12-11

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------------|
|| **Phase 1: Build** ||||
| 1.1 | Build it | 🚫 Blocked | Medium | |

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|

### B1 — Which colour?

**Kind**: user_question
**State**: open
**Priority**: Highest
**Holds up**: 1.1

- A: Red
- B: Blue

### B2 — Merge it

**Kind**: user_action
**State**: open

## Links

| From | Kind | To | Note |
|------|------|----|------|
`
	d, _, err := Parse([]byte(md), "shop", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Blockers) != 2 || d.Blockers[0].Priority != plan.PriorityHighest || d.Blockers[1].Priority != "" {
		t.Fatalf("read %+v", d.Blockers)
	}
	d.Blockers[1].Priority = plan.PriorityMedium
	out := string(Render(d))
	if n := strings.Count(out, "**Priority**:"); n != 1 || !strings.Contains(out, "**State**: open\n**Priority**: Highest\n**Holds up**: 1.1") {
		t.Errorf("%d priority lines in\n%s", n, out)
	}
	p, err := NewPage(d, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Questions[0].Priority != plan.PriorityHighest || p.Actions[0].Priority != plan.PriorityMedium {
		t.Errorf("the page has %q and %q", p.Questions[0].Priority, p.Actions[0].Priority)
	}
	if w := p.Phases[0].Tasks[0].WaitsOn; len(w) != 1 || w[0].Priority != plan.PriorityHighest {
		t.Errorf("1.1 waits on %+v", w)
	}
	if _, _, err := Parse([]byte(strings.Replace(md, "Highest", "Urgent", 1)), "shop", plan.NewID); err == nil || !strings.Contains(err.Error(), `priority "Urgent": want highest`) {
		t.Errorf("an unknown level: %v", err)
	}
}
