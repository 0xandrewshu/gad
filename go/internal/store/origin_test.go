package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestMigratePlanRepo: a database from before plans had a repo keeps its rows, and its plan gets a repo
// when it's next stored; history has it too. Undoing the migration keeps the rows as well.
func TestMigratePlanRepo(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "gad.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test cleanup
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO plans (id, slug, title, updated_at) VALUES ('p', 'demo', 'Demo', '2026-12-01T00:00:00.000000Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}

	for _, repo := range []string{"github.com/acme/shop", "github.com/acme/other"} { // the first one stays
		if err := s.Update(ctx, func(tx *Tx) error { return tx.SetPlanOrigin(ctx, "p", repo, "", "~/code/shop") }); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("%v, %v", list, err)
	}
	if l := list[0]; l.Repo == nil || *l.Repo != "github.com/acme/shop" || l.Branch != nil || l.Worktree == nil || *l.Worktree != "~/code/shop" ||
		l.UpdatedAt != "2026-12-01T00:00:00.000000Z" {
		t.Errorf("plan: %+v", l)
	}
	var items []ChangeItem
	if err := s.View(ctx, func(tx *Tx) (err error) { _, items, err = tx.Changes(ctx, "p"); return err }); err != nil {
		t.Fatal(err)
	}
	if n := len(items); n == 0 || !strings.Contains(string(items[n-1].Row), `"repo":"github.com/acme/shop"`) {
		t.Errorf("history: %+v", items)
	}

	if _, err := p.DownTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT count(*) FROM plans WHERE slug = 'demo'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("after undoing it: %d plans, %v", n, err)
	}
}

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
