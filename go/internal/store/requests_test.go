package store

import (
	"context"
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestRequests: a request goes through each status, a plan has one open request at a time, and a request outlives its plan.
func TestRequests(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	d := basic(t)
	save(t, s, d)
	other := basic(t)
	other.Plan.ID, other.Plan.Slug = plan.NewID(), "other"
	for i := range other.Phases {
		other.Phases[i].ID, other.Phases[i].PlanID = plan.NewID(), other.Plan.ID
	}
	other.Tasks, other.Notes, other.Blockers, other.Waits, other.Links, other.Artifacts = nil, nil, nil, nil, nil, nil
	save(t, s, other)

	update := func(fn func(*Tx) (Request, error)) (r Request, err error) {
		err = s.Update(ctx, func(tx *Tx) error { r, err = fn(tx); return err })
		return r, err
	}
	create := func(in NewRequest) (Request, error) {
		return update(func(tx *Tx) (Request, error) { return tx.CreateRequest(ctx, in) })
	}
	status := func(ref, to, e string) (Request, error) {
		return update(func(tx *Tx) (Request, error) { return tx.SetRequestStatus(ctx, ref, to, e) })
	}

	r, err := create(NewRequest{Kind: RequestClose, Plans: []string{d.Plan.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Slug != "1" || r.Title != "Close: "+d.Plan.Title || r.Status != RequestQueued || len(r.Plans) != 1 || r.Plans[0].Role != "source" {
		t.Fatalf("created %+v", r)
	}
	// One open request for a plan.
	if _, err := create(NewRequest{Kind: RequestArchive, Plans: []string{d.Plan.ID}}); err == nil || !strings.Contains(err.Error(), "open request already, number 1") {
		t.Errorf("a second request: %v", err)
	}
	if _, err := create(NewRequest{Kind: RequestCombine, Plans: []string{other.Plan.ID, d.Plan.ID}}); err == nil {
		t.Error("a combine with a plan that has an open request was stored")
	}
	for _, to := range []string{RequestChecking, RequestWaiting, RequestQueued} {
		if r, err = status("1", to, "ignored"); err != nil || r.Status != to || r.FinishedAt != nil || r.Error != nil {
			t.Fatalf("to %s: %+v, %v", to, r, err)
		}
	}
	if r, err = status("1", RequestFailed, "the plan changed"); err != nil || r.FinishedAt == nil || r.Error == nil || *r.Error != "the plan changed" {
		t.Fatalf("failed: %+v, %v", r, err)
	}
	if _, err := status("1", RequestQueued, ""); err == nil {
		t.Error("a finished request changed")
	}
	// Each finished status, each on a new request once the last is finished.
	for i, to := range []string{RequestDone, RequestChecked, RequestCancelled} {
		r, err := create(NewRequest{Kind: RequestArchive, Plans: []string{d.Plan.ID}, CheckOnly: to == RequestChecked})
		if err != nil {
			t.Fatalf("%s: %v", to, err)
		}
		if r.Slug != string(rune('2'+i)) {
			t.Errorf("number %s, want %d", r.Slug, 2+i)
		}
		if r, err = status(r.Slug, to, "x"); err != nil || r.FinishedAt == nil || r.Error != nil {
			t.Fatalf("%s: %+v, %v", to, r, err)
		}
	}
	for _, in := range []NewRequest{
		{Kind: "shelve", Plans: []string{d.Plan.ID}},
		{Kind: RequestUndo, Plans: []string{d.Plan.ID}},
		{Kind: RequestCombine, Plans: []string{d.Plan.ID}},
		{Kind: RequestClose, Plans: []string{d.Plan.ID, other.Plan.ID}},
		{Kind: RequestSpinOff, Plans: []string{d.Plan.ID}},
		{Kind: RequestClose, Plans: []string{d.Plan.ID}, Tasks: []string{d.Tasks[0].ID}},
		{Kind: RequestSpinOff, Plans: []string{other.Plan.ID}, Tasks: []string{d.Tasks[0].ID}},
		{Kind: RequestClose, Plans: []string{"nope"}},
		{Kind: RequestCombine, Plans: []string{d.Plan.ID, d.Plan.ID}},
	} {
		if _, err := create(in); err == nil {
			t.Errorf("%+v was stored", in)
		}
	}
	// A spin-off keeps its tasks' numbers, and the request outlives the plan.
	r, err = create(NewRequest{Kind: RequestSpinOff, Plans: []string{d.Plan.ID}, Tasks: []string{d.Tasks[0].ID}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != "Spin off: 1 task of "+d.Plan.Title || len(r.Tasks) != 1 || r.Tasks[0].TaskSlug != d.Tasks[0].Slug {
		t.Errorf("spin-off: %+v", r)
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Delete(ctx, d.Plan.ID); return err }); err != nil {
		t.Fatal(err)
	}
	var all []Request
	if err := s.View(ctx, func(tx *Tx) error { all, err = tx.Requests(ctx); return err }); err != nil {
		t.Fatal(err)
	}
	if len(all) != 5 || all[4].Plans[0].PlanSlug != d.Plan.Slug || len(all[4].Tasks) != 1 {
		t.Errorf("after the plan was deleted: %d requests, %+v", len(all), all[len(all)-1])
	}
}
