package store

import (
	"context"
	"slices"
	"testing"

	"gad/internal/plan"
)

// A plan's tags: SetPlanTags sorts them and keeps each once, changes nothing when they're
// the same, and reads back in Load and List. A save of the document without tags keeps them, and an undo of the
// change puts the old ones back.
func TestPlanTags(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	d := save(t, s, basic(t)).Doc
	set := func(tags ...string) bool {
		t.Helper()
		tick()
		var changed bool
		if err := s.Update(ctx, func(tx *Tx) (err error) { changed, err = tx.SetPlanTags(ctx, d.Plan.ID, tags); return err }); err != nil {
			t.Fatal(err)
		}
		return changed
	}
	tags := func() []string {
		t.Helper()
		got, err := s.Load(ctx, d.Plan.Slug)
		if err != nil {
			t.Fatal(err)
		}
		return got.Plan.Tags
	}

	if !set("ui", "batch-2", "ui") {
		t.Fatal("setting tags changed nothing")
	}
	if got := tags(); !slices.Equal(got, []string{"batch-2", "ui"}) {
		t.Errorf("tags %q, want sorted and each once", got)
	}
	if set("batch-2", "ui") {
		t.Error("setting the same tags reported a change")
	}
	listed, err := s.List(ctx)
	if err != nil || len(listed) != 1 || !slices.Equal(listed[0].Tags, []string{"batch-2", "ui"}) {
		t.Fatalf("List: %+v, %v", listed, err)
	}

	// A document saved without tags, as a push from markdown is, keeps them.
	tick()
	save(t, s, d)
	if got := tags(); !slices.Equal(got, []string{"batch-2", "ui"}) {
		t.Errorf("after a save without tags: %q", got)
	}

	set("infra")
	var last string
	if err := s.DB().QueryRow(`SELECT max(id) FROM changes`).Scan(&last); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Undo(ctx, []string{last}, UndoStop); return err }); err != nil {
		t.Fatal(err)
	}
	if got := tags(); !slices.Equal(got, []string{"batch-2", "ui"}) {
		t.Errorf("after undo: %q, want the old tags", got)
	}

	if !set() {
		t.Error("clearing tags changed nothing")
	}
	if got := tags(); got != nil {
		t.Errorf("cleared tags read back as %q", got)
	}
	var col *string
	if err := s.DB().QueryRow(`SELECT tags FROM plans WHERE id = ?`, d.Plan.ID).Scan(&col); err != nil || col != nil {
		t.Errorf("cleared tags stored as %v, %v; want NULL", col, err)
	}
}

// The tag rule: what a plan may carry.
func TestTagProblem(t *testing.T) {
	for _, ok := range []string{"ui", "batch-2", "a", "0", "abcdefghijklmnopqrstuvwxyz012345"} {
		if msg := plan.TagProblem(ok); msg != "" {
			t.Errorf("%q: %s", ok, msg)
		}
	}
	for _, bad := range []string{"", "UI", "-ui", "a b", "a_b", "a,b", "é", "abcdefghijklmnopqrstuvwxyz0123456"} {
		if plan.TagProblem(bad) == "" {
			t.Errorf("%q was let through", bad)
		}
	}
}
