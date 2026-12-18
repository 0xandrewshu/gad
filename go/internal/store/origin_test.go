package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestBaselineHasRepo: the baseline change lists the same columns as the triggers.
func TestBaselineHasRepo(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "gad.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test cleanup
	if _, err := s.DB().Exec(`INSERT INTO plans (id, slug, title, repo, branch, worktree, updated_at) VALUES ('p', 'demo', 'Demo', 'r', 'b', 'w', 'now')`); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, func(*Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	var row string
	if err := s.DB().QueryRow(`SELECT row FROM change_items WHERE entity = 'plans'`).Scan(&row); err != nil || !strings.Contains(row, `"repo":"r","branch":"b","worktree":"w"`) {
		t.Errorf("baseline: %s, %v", row, err)
	}
}

func TestInRepo(t *testing.T) {
	shop := "github.com/acme/shop"
	for _, c := range []struct {
		repo  *string
		repos []string
		want  bool
	}{
		{&shop, nil, true},
		{&shop, []string{shop, "shop"}, true},
		{&shop, []string{"github.com/acme/other", "other"}, false},
		{nil, []string{shop}, true},
	} {
		if got := InRepo(c.repo, c.repos); got != c.want {
			t.Errorf("InRepo(%v, %v) = %v", c.repo, c.repos, got)
		}
	}
}

// TestPlanInsertedAt: gad keeps when it inserted a plan, and a later save leaves it alone.
func TestPlanInsertedAt(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	d := save(t, s, basic(t)).Doc
	tick()
	d.Plan.Title = "Renamed"
	save(t, s, d)
	var got string
	if err := s.View(ctx, func(tx *Tx) (err error) { got, err = tx.PlanInsertedAt(ctx, d.Plan.ID); return err }); err != nil || got != "2026-11-28T12:00:00.000000Z" {
		t.Errorf("inserted at: %q, %v", got, err)
	}
}
