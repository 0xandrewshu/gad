package store

import (
	"context"
	"testing"
	"time"
)

// PickMachine takes the machine that last changed the plan, else the one that used the repo last, among those whose
// daemon is up and that have the repo. What was done on the page doesn't count.
func TestPickMachine(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	defer s.Close() //nolint:errcheck // test cleanup
	now := time.Now()
	machines := map[string]*Machine{
		"a":    {ID: "01a24ead-0000-7000-8000-00000000000a", Host: "a"},
		"b":    {ID: "01a24ead-0000-7000-8000-00000000000b", Host: "b"},
		"page": {ID: "01a24ead-0000-7000-8000-00000000000c", Host: "page"},
	}
	doc := planB()
	saves := 0
	save := func(m, command, repo string) {
		t.Helper()
		s.SetChange(Change{Actor: "me", Command: command, Session: "s", Machine: machines[m], Place: func() Place {
			return Place{Host: m, Repo: repo, Directory: "~/" + m, Branch: "main"}
		}})
		saves++
		doc.Plan.Title += "."
		if err := s.Update(ctx, func(tx *Tx) (err error) {
			if saves == 1 {
				_, err = tx.Save(ctx, doc)
			} else {
				_, err = tx.SaveByID(ctx, doc)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		doc = load(t, s, doc.Plan.Slug)
	}
	polled := func(m string, ago time.Duration) {
		t.Helper()
		if _, err := s.db.Exec(`UPDATE machines SET polled_at = ? WHERE id = ?`, now.Add(-ago).UTC().Format(timeFormat), machines[m].ID); err != nil {
			t.Fatal(err)
		}
	}
	want := func(why, repo, name string) {
		t.Helper()
		if err := s.View(ctx, func(tx *Tx) error {
			p, ok, err := tx.PickMachine(ctx, doc.Plan.ID, repo, now)
			if got := p.ID; got != "" && got != machines[name].ID || ok != (name != "") {
				t.Errorf("%s: got %q %v, want %q", why, p.Name, ok, name)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	save("a", "plans create", "r")
	save("b", "tasks update", "r")
	save("a", "tasks update", "r")
	save("page", "serve", "r")
	want("no daemon", "r", "")
	polled("page", 0)
	polled("b", 0)
	polled("a", 2*time.Minute)
	want("a is silent, so b, which changed the plan before the page did", "r", "b")
	polled("a", 30*time.Second)
	want("a changed the plan last", "r", "a")
	want("no machine has the repo", "other", "")
}
