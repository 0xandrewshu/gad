package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gad/internal/plan"
)

// TestActivityGroups: which changes become one entry.
func TestActivityGroups(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return now }
	d := basic(t)
	d.Blockers = append(d.Blockers, plan.Blocker{ID: plan.NewID(), PlanID: d.Plan.ID, Kind: plan.BlockerQuestion, Slug: "B1", Title: "Which?"})
	q := len(d.Blockers) - 1
	d = save(t, s, d).Doc
	edit := func(after time.Duration, actor, session string, task int, text string) {
		t.Helper()
		now = now.Add(after)
		s.SetChange(Change{Actor: actor, Command: "tasks update", Session: session})
		d = clone(d)
		if task < 0 { // the question
			at := "2026-12-04T09:00:00Z"
			d.Blockers[q].ResolvedAt, d.Blockers[q].Outcome = &at, &text
		} else {
			d.Tasks[task].Comments = &text
		}
		d = save(t, s, d).Doc
	}
	edit(time.Hour, "", "a", 1, "1")
	edit(50*time.Second, "", "a", 1, "2") // within a minute: the same entry
	edit(5*time.Second, "", "b", 1, "3")  // another session, in between
	edit(40*time.Second, "", "a", 1, "4") // still within a minute of a's last one
	edit(2*time.Minute, "", "a", 1, "5")
	edit(time.Second, "", "", 1, "6") // no session: it could be anyone
	edit(time.Second, "", "", 1, "7")
	edit(time.Hour, "user", "human", -1, "8")
	edit(10*time.Minute, "user", "human", -1, "9") // the same question again
	edit(10*time.Minute, "user", "human", 1, "10")

	counts := func(f ActivityFilter) (n []int) {
		t.Helper()
		err := s.View(ctx, func(tx *Tx) error {
			a, err := tx.Activity(ctx)
			if err != nil {
				return err
			}
			gs, err := a.Groups(ctx, f)
			for _, g := range gs {
				n = append(n, len(g.Changes))
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	yes, no := true, false
	for _, tc := range []struct {
		f    ActivityFilter
		want []int
	}{
		{ActivityFilter{}, []int{1, 2, 1, 1, 1, 3, 1, 1}}, // newest first; the last is the plan being stored
		{ActivityFilter{User: &yes}, []int{1, 2}},
		{ActivityFilter{User: &no}, []int{1, 1, 1, 3, 1, 1}},
		{ActivityFilter{Plan: d.Plan.Slug}, []int{1, 2, 1, 1, 1, 3, 1, 1}},
		{ActivityFilter{Plan: "other"}, nil},
		{ActivityFilter{Repo: "github.com/acme/other"}, nil},
	} {
		if got := counts(tc.f); !slices.Equal(got, tc.want) {
			t.Errorf("%+v: %v, want %v", tc.f, got, tc.want)
		}
	}
}

// Two machines' edits in one session, as GAD_SESSION=human gives them, are separate entries, so a filter by machine
// shows each machine's own.
func TestActivityGroupsByMachine(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return now }
	d := save(t, s, basic(t)).Doc
	for i, m := range []*Machine{{ID: "01a24ead-0000-7000-8000-00000000000a", Host: "a"}, {ID: "01a24ead-0000-7000-8000-00000000000b", Host: "b"}, {ID: "01a24ead-0000-7000-8000-00000000000a", Host: "a"}} {
		now = now.Add(10 * time.Second)
		s.SetChange(Change{Actor: "user", Command: "tasks update", Session: "human", Machine: m})
		d = clone(d)
		text := fmt.Sprint(i)
		d.Tasks[1].Comments = &text
		d = save(t, s, d).Doc
	}
	var got []string
	if err := s.View(ctx, func(tx *Tx) error {
		a, err := tx.Activity(ctx)
		if err != nil {
			return err
		}
		gs, err := a.Groups(ctx, ActivityFilter{})
		for _, g := range gs {
			if g.Changes[0].Command == "tasks update" {
				got = append(got, fmt.Sprintf("%s×%d", *g.Changes[0].MachineID, len(g.Changes)))
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if want := "01a24ead-0000-7000-8000-00000000000a×2 01a24ead-0000-7000-8000-00000000000b×1"; strings.Join(got, " ") != want {
		t.Errorf("groups %v; want %s", got, want)
	}
}

// The tag filter lets through the changes to plans with any of Tags and none of NotTags,
// by the tags a plan has now, or had when it was deleted.
func TestActivityGroupsByTag(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	kept := save(t, s, basic(t)).Doc
	gone := reID(basic(t))
	gone.Plan.Slug = "gone"
	gone = save(t, s, gone).Doc
	err := s.Update(ctx, func(tx *Tx) error {
		if _, err := tx.SetPlanTags(ctx, kept.Plan.ID, []string{"ui"}); err != nil {
			return err
		}
		if _, err := tx.SetPlanTags(ctx, gone.Plan.ID, []string{"cli"}); err != nil {
			return err
		}
		_, err := tx.Delete(ctx, gone.Plan.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slugs := func(f ActivityFilter) []string {
		t.Helper()
		seen := []string{}
		err := s.View(ctx, func(tx *Tx) error {
			a, err := tx.Activity(ctx)
			if err != nil {
				return err
			}
			gs, err := a.Groups(ctx, f)
			for _, g := range gs {
				p, err := a.Plan(ctx, g.PlanID)
				if err != nil {
					return err
				}
				if !slices.Contains(seen, p.Slug) {
					seen = append(seen, p.Slug)
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(seen)
		return seen
	}
	for _, tc := range []struct {
		f    ActivityFilter
		want []string
	}{
		{ActivityFilter{}, []string{kept.Plan.Slug, "gone"}},
		{ActivityFilter{Tags: []string{"ui"}}, []string{kept.Plan.Slug}},
		{ActivityFilter{Tags: []string{"cli"}}, []string{"gone"}}, // its tags when it was deleted
		{ActivityFilter{Tags: []string{"ui", "cli"}}, []string{kept.Plan.Slug, "gone"}},
		{ActivityFilter{NotTags: []string{"ui"}}, []string{"gone"}},
		{ActivityFilter{Tags: []string{"other"}}, []string{}},
	} {
		if got := slugs(tc.f); !slices.Equal(got, tc.want) {
			t.Errorf("%+v: %v, want %v", tc.f, got, tc.want)
		}
	}
}
