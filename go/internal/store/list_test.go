package store

import (
	"context"
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestListOpenBlockers: each plan counts its own open blockers, not the resolved or satisfied ones.
func TestListOpenBlockers(t *testing.T) {
	s, _ := openTemp(t)
	for _, slug := range []string{"a", "b"} {
		d := plan.Document{Plan: plan.Plan{ID: plan.NewID(), Slug: slug, Title: slug}}
		ph := plan.Phase{ID: plan.NewID(), PlanID: d.Plan.ID, Slug: "1", Title: "One"}
		done := plan.Task{ID: plan.NewID(), PlanID: d.Plan.ID, PhaseID: plan.NullID(ph.ID), Slug: "1.1", Title: "Done", Status: plan.StatusCompleted, Priority: plan.PriorityMedium}
		open := plan.Task{ID: plan.NewID(), PlanID: d.Plan.ID, PhaseID: plan.NullID(ph.ID), Slug: "1.2", Title: "Open", Status: plan.StatusTodo, Priority: plan.PriorityMedium}
		d.Phases, d.Tasks = []plan.Phase{ph}, []plan.Task{done, open}
		if slug == "a" {
			blocker := plan.Blocker{PlanID: d.Plan.ID, Kind: plan.BlockerAction, Title: "say yes"}
			vendor, resolved, satisfied := blocker, blocker, blocker
			for _, b := range []*plan.Blocker{&vendor, &resolved, &satisfied} {
				b.TaskID, b.Kind = plan.NullID(open.ID), plan.BlockerExternal
			}
			resolved.ResolvedAt = str("2026-12-01T00:00:00Z")
			satisfied.Kind, satisfied.Title, satisfied.BlockingTaskID = plan.BlockerTask, "", plan.NullID(done.ID)
			d.Blockers = []plan.Blocker{blocker, vendor, resolved, satisfied}
			for i := range d.Blockers {
				d.Blockers[i].ID = plan.NewID()
			}
			// Two tasks that wait on the action count it once.
			d.Waits = []plan.Wait{
				{ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(open.ID), BlockingBlockerID: plan.NullID(d.Blockers[0].ID)},
				{ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(done.ID), BlockingBlockerID: plan.NullID(d.Blockers[0].ID)},
			}
		}
		save(t, s, d)
	}
	got, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].OpenBlockers != 2 || got[1].OpenBlockers != 0 {
		t.Errorf("open blockers: %+v; want 2 for a, 0 for b", got)
	}
}

func TestListOrder(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if got, err := s.List(ctx); err != nil || len(got) != 0 {
		t.Fatalf("empty database: %v, %v", got, err)
	}
	for _, p := range []struct {
		slug    string
		created *string
	}{
		{"z-no-date", nil},
		{"late", str("2026-11-20")},
		{"b-same-day", str("2026-11-04")},
		{"a-same-day", str("2026-11-04")},
		{"early", str("2025-12-31")},
	} {
		d := plan.Document{Plan: plan.Plan{ID: plan.NewID(), Slug: p.slug, Title: p.slug, CreatedAt: p.created}}
		save(t, s, d)
	}
	got, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var slugs []string
	for _, p := range got {
		slugs = append(slugs, p.Slug)
	}
	if want := "early a-same-day b-same-day late z-no-date"; strings.Join(slugs, " ") != want {
		t.Fatalf("order %v, want %s", slugs, want)
	}
	if got[4].CreatedAt != nil || *got[0].CreatedAt != "2025-12-31" {
		t.Errorf("created_at not carried through: %+v", got)
	}
}
