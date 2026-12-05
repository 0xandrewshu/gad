package cache

import (
	"strings"
	"testing"

	"gad/internal/plan"
)

// refsFixture is fixture with a blocker (1.2 waits on 1.1) and a link (plan related to PR #1).
func refsFixture() plan.Document {
	d := fixture()
	id := plan.SeqIDs()
	for range 20 {
		id() // past fixture's IDs
	}
	ref := "PR #1"
	d.Blockers = []plan.Blocker{{
		ID: id(), PlanID: d.Plan.ID, TaskID: plan.NullID(d.Tasks[1].ID), BlockingTaskID: plan.NullID(d.Tasks[0].ID),
		Slug: "blocker-1", Kind: plan.BlockerTask,
	}}
	d.Links = []plan.Link{{ID: id(), PlanID: d.Plan.ID, Slug: "related-1", Kind: plan.LinkRelated, Orphan: true, ToRef: &ref}}
	return d
}

func TestBlockersAndLinksUnchanged(t *testing.T) {
	base := refsFixture()
	r := merge(t, encode(t, base), base, base)
	if len(r.Conflicts) > 0 || string(encode(t, r.Doc)) != string(encode(t, base)) {
		t.Fatalf("got %s, conflicts %v", encode(t, r.Doc), r.Conflicts)
	}
}

func TestNewBlockersAndLinksBySlug(t *testing.T) {
	base := refsFixture()
	cache := edit(t, base, func(m map[string]any) {
		m["blockers"] = append(list(m, "blockers"),
			map[string]any{"task_id": "1.1", "kind": "external", "title": "approve"},
			map[string]any{"task_id": "1.1", "kind": "task", "blocking_task_id": "plan-b:2.1"},
			map[string]any{"task_id": "todo-1", "kind": "task", "blocking_task_id": "1.2"})
		m["links"] = append(list(m, "links"),
			map[string]any{"from_task_id": "1.2", "kind": "replaced_by", "to_task_id": "1.1", "title": "moved"},
			map[string]any{"kind": "origin", "to_ref": "plan-a"})
	})
	r := merge(t, cache, base, base)
	if len(r.Conflicts) > 0 {
		t.Fatal(r.Conflicts)
	}
	d := r.Doc
	if len(d.Blockers) != 4 || len(d.Links) != 3 {
		t.Fatalf("got %d blockers, %d links", len(d.Blockers), len(d.Links))
	}
	u, x, todo := d.Blockers[1], d.Blockers[2], d.Blockers[3]
	if u.Slug != "" || string(u.TaskID) != d.Tasks[0].ID || u.Title != "approve" {
		t.Errorf("external blocker: %+v", u)
	}
	if x.Slug != "" || x.BlockingTaskID != "" || x.BlockingTaskRef == nil || *x.BlockingTaskRef != "plan-b:2.1" {
		t.Errorf("cross-plan blocker: %+v", x)
	}
	if string(todo.TaskID) != d.Tasks[2].ID || string(todo.BlockingTaskID) != d.Tasks[1].ID {
		t.Errorf("blocker on a to-do: %+v", todo)
	}
	mv, o := d.Links[1], d.Links[2]
	if mv.Slug != "" || string(mv.FromTaskID) != d.Tasks[1].ID || string(mv.ToTaskID) != d.Tasks[0].ID ||
		string(mv.ToPlanID) != d.Plan.ID || mv.Orphan {
		t.Errorf("replaced_by link: %+v", mv)
	}
	if o.Slug != "" || !o.Orphan || *o.ToRef != "plan-a" {
		t.Errorf("origin link: %+v", o)
	}
}

func TestBlockerClearMergesAndConflicts(t *testing.T) {
	base := refsFixture()
	stored := refsFixture()
	stored.Blockers[0].Title = "set in SQLite"
	cache := edit(t, base, func(m map[string]any) {
		at(m, "blockers", 0)["resolved_at"] = "2026-11-30T10:00:00Z"
		at(m, "blockers", 0)["outcome"] = "done by hand"
	})
	r := merge(t, cache, base, stored)
	if len(r.Conflicts) > 0 {
		t.Fatal(r.Conflicts)
	}
	if b := r.Doc.Blockers[0]; b.Title != "set in SQLite" || *b.ResolvedAt != "2026-11-30T10:00:00Z" || *b.Outcome != "done by hand" {
		t.Errorf("got %+v", b)
	}

	stored.Blockers[0].Outcome = ptr("other")
	stored.Blockers[0].ResolvedAt = ptr("2026-11-29T10:00:00Z")
	r = merge(t, cache, base, stored)
	if len(r.Conflicts) != 2 || !strings.HasPrefix(r.Conflicts[0].Where, "blockers[0]") {
		t.Fatalf("conflicts %v", r.Conflicts)
	}
}

func TestDeleteBlockerAndLink(t *testing.T) {
	base := refsFixture()
	cache := edit(t, base, func(m map[string]any) {
		at(m, "blockers", 0)["deleted"] = true
		at(m, "links", 0)["deleted"] = true
	})
	r := merge(t, cache, base, base)
	if len(r.Doc.Blockers) != 0 || len(r.Doc.Links) != 0 {
		t.Fatalf("got %+v %+v", r.Doc.Blockers, r.Doc.Links)
	}
	// Left out without the marker: refused, as for tasks.
	cache = edit(t, base, func(m map[string]any) { m["links"] = []any{} })
	if _, err := Merge(cache, &base, &base, plan.NewID); err == nil || !strings.Contains(err.Error(), "links: the cache leaves out 1 stored item") {
		t.Fatalf("err = %v", err)
	}
}

func TestBadBlockerTarget(t *testing.T) {
	base := refsFixture()
	cache := edit(t, base, func(m map[string]any) {
		m["blockers"] = append(list(m, "blockers"), map[string]any{"task_id": "1.1", "kind": "task", "blocking_task_id": "nowhere at all"})
	})
	if _, err := Merge(cache, &base, &base, plan.NewID); err == nil || !strings.Contains(err.Error(), `blocking_task_id "nowhere at all" is neither an ID`) {
		t.Fatalf("err = %v", err)
	}
}

func ptr(s string) *string { return &s }
