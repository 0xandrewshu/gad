package ops

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/store"

	"gad/internal/plan"
)

// CountChanges counts the phases, tasks, notes, blockers, links and artifacts a save created, changed and deleted.
func CountChanges(before *plan.Document, after plan.Document) (created, updated, deleted int) {
	key := func(d plan.Document) map[string]string {
		m := map[string]string{}
		add := func(id string, v any) { b, _ := json.Marshal(v); m[id] = string(b) }
		for _, x := range d.Phases {
			add(x.ID, x)
		}
		for _, x := range d.Tasks {
			add(x.ID, x)
		}
		for _, x := range d.Notes {
			add(x.ID, x)
		}
		for _, x := range d.Blockers {
			add(x.ID, x)
		}
		for _, x := range d.Links {
			add(x.ID, x)
		}
		for _, x := range d.Artifacts {
			add(x.ID, x)
		}
		return m
	}
	a := key(after)
	b := map[string]string{}
	if before != nil {
		b = key(*before)
	}
	for id, v := range a {
		old, ok := b[id]
		switch {
		case !ok:
			created++
		case old != v:
			updated++
		}
	}
	for id := range b {
		if _, ok := a[id]; !ok {
			deleted++
		}
	}
	return created, updated, deleted
}

// ChangeSummary says how many of what a save added, changed and deleted, for stderr.
func ChangeSummary(before, after plan.Document) string {
	var out []string
	count := func(one string, a, b plan.Document) {
		c, u, d := CountChanges(&a, b)
		for _, x := range []struct {
			n    int
			what string
		}{{c, "added"}, {u, "changed"}, {d, "deleted"}} {
			if x.n > 0 {
				out = append(out, CountOf(x.n, one)+" "+x.what)
			}
		}
	}
	head := func(d plan.Document) plan.Plan { d.Plan.Status = cmp.Or(d.Plan.Status, plan.PlanActive); return d.Plan }
	if a, b := head(before), head(after); a.Title != b.Title || !eqStr(a.Objective, b.Objective) {
		out = append(out, "the header changed")
	}
	count("phase", plan.Document{Phases: before.Phases}, plan.Document{Phases: after.Phases})
	count("task", plan.Document{Tasks: before.Tasks}, plan.Document{Tasks: after.Tasks})
	count("note", plan.Document{Notes: before.Notes}, plan.Document{Notes: after.Notes})
	count("blocker", plan.Document{Blockers: before.Blockers}, plan.Document{Blockers: after.Blockers})
	count("link", plan.Document{Links: before.Links}, plan.Document{Links: after.Links})
	count("artifact", plan.Document{Artifacts: before.Artifacts}, plan.Document{Artifacts: after.Artifacts})
	if len(out) == 0 {
		return "no changes"
	}
	return strings.Join(out, ", ")
}

// CountOf is "1 task" or "2 tasks".
func CountOf(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

// MaxPlan is the size of a plan's markdown that an agent can still read whole. A git hook kept plans under it while
// they were committed in a repo.
const MaxPlan = 100 << 10

// BigPlans warns of each of the plans ids that is over MaxPlan: it should go on in a new plan. A plan that's gone is
// left out.
func BigPlans(ctx context.Context, tx *store.Tx, ids []string) []string {
	var out []string
	for _, id := range ids {
		doc, err := tx.LoadByID(ctx, id)
		if err != nil {
			continue // deleted
		}
		version, err := tx.PlanVersion(ctx, id)
		if err != nil {
			continue
		}
		if n := len(mdplan.RenderAt(doc, version)); n > MaxPlan {
			out = append(out, fmt.Sprintf("plan %s is %d KB, over the %d KB that an agent can read whole. Go on in a new plan: /plan-spinoff replace", doc.Plan.Slug, n>>10, MaxPlan>>10))
		}
	}
	return out
}
