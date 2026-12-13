package store

import (
	"testing"

	"gad/internal/plan"
)

// TestTierOf: every op a reply can list is made only when asked, but in a check, where the request is the asking; an
// op the table doesn't know is never made.
func TestTierOf(t *testing.T) {
	for _, w := range []Workflow{WorkflowReply, WorkflowClarify, WorkflowReview, WorkflowOther} {
		for op := range tiers {
			if got := TierOf(w, op); got != TierAsked {
				t.Errorf("%s %s: %s, want asked", w, op, got)
			}
		}
	}
	for op := range tiers {
		if got := TierOf(WorkflowCheck, op); got != TierOwn {
			t.Errorf("check %s: %s, want own", op, got)
		}
	}
	for _, w := range []Workflow{WorkflowReply, WorkflowCheck, WorkflowOther} {
		for _, op := range []string{"delete_plan", "delete_question", "answer", ""} {
			if got := TierOf(w, op); got != TierNever {
				t.Errorf("%s %q: %s, want never", w, op, got)
			}
		}
	}
}

// TestSortChanges: a change asked for in the user's own words is made, one whose quote isn't theirs (or is too short to
// say which change) is proposed, and an unknown op is refused, in the order listed.
func TestSortChanges(t *testing.T) {
	said := []string{"Please skip 2.3, and drop B4:\nit's covered by B2. Add a to-do for the cache.", "Yes"}
	ch := func(op, target, asked string) Proposed {
		p := Proposed{Op: op, Asked: asked}
		switch op {
		case "drop_question":
			p.Question = target
		case "todo", "plan_status", "new_plan":
			p.Plan = target
		default:
			p.Task = target
		}
		return p
	}
	got := SortChanges(WorkflowOther, []Proposed{
		ch("task_status", "p:2.3", "skip 2.3"),       // theirs, and names 2.3
		ch("drop_question", "p:B4", "Drop B4: it's"), // theirs, cased and spaced otherwise
		ch("drop_question", "p:B9", "the cache"),     // the question the thread is on: no name needed
		ch("todo", "p", "a to-do for the cache"),     // an addition: no name needed
		ch("task_status", "p:2.4", "skip 2.3"),       // theirs, but about 2.3, not 2.4
		ch("task_status", "p:2", "skip 2"),           // not at a word's end: 2.3
		ch("task_status", "p:2.3", "yes"),            // too short
		ch("edit", "p:2.3", "reword the title"),      // not theirs
		ch("plan_status", "p", ""),                   // no quote
		ch("delete_plan", "p", "skip 2.3"),           // never
		ch("new_plan", "p", "a to-do for the cache"), // theirs, but only a request makes it
	}, said, "p:B9")
	ops := func(ps []Proposed) (out []string) {
		for _, p := range ps {
			out = append(out, p.Op+"/"+p.Asked)
		}
		return out
	}
	if m := ops(got.Make); len(m) != 4 || m[0] != "task_status/skip 2.3" || m[1] != "drop_question/Drop B4: it's" || m[2] != "drop_question/the cache" || m[3] != "todo/a to-do for the cache" {
		t.Errorf("made %q", m)
	}
	if p := ops(got.Propose); len(p) != 6 || p[0] != "task_status/skip 2.3" || p[5] != "new_plan/a to-do for the cache" {
		t.Errorf("proposed %q", p)
	}
	if len(got.Refused) != 1 || got.Refused[0].Change.Op != "delete_plan" {
		t.Errorf("refused %+v", got.Refused)
	}
	// In a check, the same changes are made without a quote: the request asks.
	if c := SortChanges(WorkflowCheck, []Proposed{ch("edit", "p:2.3", ""), ch("plan_status", "p", "")}, nil, ""); len(c.Make) != 2 {
		t.Errorf("check: %+v", c)
	}
}

func TestNames(t *testing.T) {
	for _, c := range []struct {
		p    Proposed
		want bool
	}{
		{Proposed{Op: "task_status", Task: "demo:2.3", Asked: "skip demo:2.3 please"}, true},
		{Proposed{Op: "task_status", Task: "demo:2.3", Asked: "skip demo please"}, false}, // the plan isn't the task
		{Proposed{Op: "free_task", Question: "demo:B1", Task: "demo:1.2", Asked: "1.2 can go on"}, true},
		{Proposed{Op: "plan_status", Plan: "demo", Status: "completed", Asked: "close demo now"}, true},
		{Proposed{Op: "edit", Plan: "demo", Asked: "the cache is small"}, false},
	} {
		if got := Names(c.p, ""); got != c.want {
			t.Errorf("%+v: %v, want %v", c.p, got, c.want)
		}
	}
}

func TestQuotes(t *testing.T) {
	said := []string{"Close plan:B3 now, and co-op the rest.", "Démarquer tâche 2"}
	for q, want := range map[string]bool{
		"close plan:B3":   true,
		"plan:B3 now":     true,
		"close plan":      false, // plan:B3 is one word
		"co-op the rest":  true,
		"op the rest":     false,
		"the rest.":       true,
		"":                false,
		"marquer tâche":   false, // inside démarquer
		"démarquer tâche": true,
		"tâche 2":         true,
	} {
		if got := Quotes(q, said); got != want {
			t.Errorf("%q: %v, want %v", q, got, want)
		}
	}
}

// TestCorrects: a correction rests on an answer that's accepted, and that the user wrote.
func TestCorrects(t *testing.T) {
	now, answer := "2026-12-12T10:00:00Z", "A: Keep it 14 days."
	doc := func(outcome string, resolved *string) plan.Document {
		return plan.Document{
			Plan:     plan.Plan{Slug: "p"},
			Tasks:    []plan.Task{{Slug: "1.1", Status: plan.StatusTodo}, {Slug: "1.2", Status: plan.StatusCompleted}},
			Blockers: []plan.Blocker{{ID: "b", Slug: "B1", Kind: plan.BlockerQuestion, Outcome: &outcome, ResolvedAt: resolved}},
		}
	}
	by := func(actor, body string) []plan.Comment {
		return []plan.Comment{{BlockerID: "b", Actor: actor, Body: body}}
	}
	ch := Proposed{Op: "edit", Task: "p:1.1", Answer: "p:B1", Asked: "14 days"}
	with := func(fn func(*Proposed)) Proposed { c := ch; fn(&c); return c }
	for name, c := range map[string]struct {
		change Proposed
		doc    plan.Document
		said   []plan.Comment
		want   bool
	}{
		"theirs":         {ch, doc(answer, &now), by("user", answer), true},
		"an agent's":     {ch, doc(answer, &now), by("agent", answer), false},
		"changed since":  {ch, doc("A: Keep it 14 days, or 30.", &now), by("user", answer), false},
		"not accepted":   {ch, doc(answer, nil), by("user", answer), false},
		"dropped":        {ch, doc("Dropped: 14 days", &now), by("user", "Dropped: 14 days"), false},
		"sent back":      {ch, doc("Clarify: why 14 days?", &now), by("user", "Clarify: why 14 days?"), false},
		"part of a word": {with(func(c *Proposed) { c.Asked = "14 day" }), doc(answer, &now), by("user", answer), false},
		"done task":      {with(func(c *Proposed) { c.Task = "p:1.2" }), doc(answer, &now), by("user", answer), false},
		"the plan":       {with(func(c *Proposed) { c.Task, c.Plan = "", "p" }), doc(answer, &now), by("user", answer), false},
		"other plan":     {with(func(c *Proposed) { c.Task = "q:1.1" }), doc(answer, &now), by("user", answer), false},
		"not an edit":    {with(func(c *Proposed) { c.Op = "task_status" }), doc(answer, &now), by("user", answer), false},
	} {
		if got := Corrects(c.change, c.doc, c.said); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
