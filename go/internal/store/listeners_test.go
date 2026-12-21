package store

import (
	"context"
	"testing"
	"time"
)

// A wait that tells again keeps one row and moves seen_at; one not seen for a day is deleted; only the repos asked for show.
func TestListeners(t *testing.T) {
	t.Parallel()
	s, _ := openTemp(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	see := func(l Listener, at time.Time) {
		t.Helper()
		if err := s.Update(ctx, func(tx *Tx) error { return tx.SeeListener(ctx, l, at) }); err != nil {
			t.Fatal(err)
		}
	}
	now := t0.Add(time.Minute)
	list := func(repos ...string) []Listener {
		t.Helper()
		var out []Listener
		if err := s.View(ctx, func(tx *Tx) (err error) { out, err = tx.Listeners(ctx, repos, now); return err }); err != nil {
			t.Fatal(err)
		}
		return out
	}
	see(Listener{Session: "s1", Title: "~/code/shop", Repo: "acme/shop"}, t0)
	see(Listener{Session: "s1", Title: "~/code/shop", Repo: "acme/shop"}, t0.Add(time.Minute))
	see(Listener{Session: "s2", Title: "~/code/other", Repo: "acme/other"}, t0.Add(time.Minute))
	see(Listener{Repo: "acme/shop"}, t0) // no session: nothing recorded
	if got := list("acme/shop"); len(got) != 1 || got[0].Session != "s1" || got[0].SeenAt != t0.Add(time.Minute).Format(timeFormat) {
		t.Errorf("shop: %+v", got)
	}
	if got := list(); len(got) != 2 {
		t.Errorf("all: %+v", got)
	}
	now = t0.Add(ListenerKept + 2*time.Minute) // nobody waits any more, so nothing deleted them
	if got := append(list(), list("acme/shop")...); len(got) != 0 {
		t.Errorf("not seen for a day: %+v", got)
	}
	see(Listener{Session: "s2", Title: "~/code/other", Repo: "acme/other"}, now)
	if got := list(); len(got) != 1 || got[0].Session != "s2" {
		t.Errorf("after a day: %+v", got)
	}
}
