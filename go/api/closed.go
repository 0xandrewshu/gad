package api

import (
	"context"
	"net/http"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// A plan that's completed or archived takes no answers: nobody works on it, so nobody would read them. Its page
// says so, and links to the plan that replaced it.

// PageNext is the plan that a closed one goes on in.
type PageNext struct {
	Title string `json:"title"`
	Href  string `json:"href"`
	// Same has the questions and actions that both plans have, by their key in the closed one's Blockers tab: a
	// question's number, or an action's ID.
	Same map[string]PageSame `json:"same"`
}

// PageSame is a question or an action in the plan that replaced this one.
type PageSame struct {
	Href string `json:"href"`
	Open bool   `json:"open"`
}

func closed(p plan.Plan) bool { return p.Status != "" && p.Status != plan.PlanActive }

// refuseClosed refuses a write to a plan that's closed.
func refuseClosed(p plan.Plan) error {
	if !closed(p) {
		return nil
	}
	return refuse(http.StatusConflict, "this plan is %s, so it doesn't take answers", p.Status)
}

// nextPlan finds the plan that a closed one goes on in, or nil. When that one was replaced too, it's the last.
func nextPlan(ctx context.Context, tx *store.Tx, doc plan.Document) (*PageNext, error) {
	at, seen := doc, map[string]bool{doc.Plan.ID: true}
	for closed(at.Plan) {
		next, err := replacement(ctx, tx, at, seen)
		if err != nil {
			return nil, err
		}
		if next == nil {
			break
		}
		at = *next
		seen[at.Plan.ID] = true
	}
	if at.Plan.ID == doc.Plan.ID {
		return nil, nil
	}
	n := &PageNext{Title: at.Plan.Title, Href: mdplan.PlanHref(at.Plan.Slug), Same: map[string]PageSame{}}
	for _, b := range doc.Blockers {
		for _, o := range at.Blockers {
			if sameBlocker(b, o) {
				n.Same[blockerKey(b)] = PageSame{n.Href + "#blockers-" + blockerKey(o), o.ResolvedAt == nil}
			}
		}
	}
	return n, nil
}

// replacement is the plan that a plan's replaced_by link names. Most have none, since a plan that's replaced isn't
// written to. It's then the one that names this plan as its origin and has the most of what was left open here, the
// newest of several. One that has nothing of it was spun off.
func replacement(ctx context.Context, tx *store.Tx, doc plan.Document, seen map[string]bool) (*plan.Document, error) {
	for _, l := range doc.Links {
		if l.Kind == plan.LinkReplacedBy && l.FromTaskID == "" && l.ToTaskID == "" && l.ToPlanID != "" && !seen[string(l.ToPlanID)] {
			next, err := tx.LoadByID(ctx, string(l.ToPlanID))
			return &next, err
		}
	}
	_, ids, err := tx.LinksInto(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	var best *plan.Document
	most, looked := 0, map[string]bool{}
	for _, id := range ids {
		if seen[id] || looked[id] {
			continue
		}
		looked[id] = true
		other, err := tx.LoadByID(ctx, id)
		if err != nil {
			return nil, err
		}
		if n := carried(doc, other); n > 0 && n >= most {
			best, most = &other, n
		}
	}
	return best, nil
}

// carried counts what was left open in a plan that another one, which names it as its origin, has too.
func carried(from, to plan.Document) int {
	origin := false
	for _, l := range to.Links {
		origin = origin || l.Kind == plan.LinkOrigin && l.FromTaskID == "" && string(l.ToPlanID) == from.Plan.ID && l.ToTaskID == ""
	}
	if !origin {
		return 0
	}
	n := 0
	for _, t := range from.Tasks {
		if t.Status == plan.StatusCompleted || t.Status == plan.StatusSkipped {
			continue
		}
		for _, o := range to.Tasks {
			if t.Kind == o.Kind && sameTitle(t.Title, o.Title) {
				n++
				break
			}
		}
	}
	for _, b := range from.Blockers {
		if b.ResolvedAt != nil {
			continue
		}
		for _, o := range to.Blockers {
			if sameBlocker(b, o) {
				n++
				break
			}
		}
	}
	return n
}

// sameBlocker compares the text, since a new plan can number its questions anew.
func sameBlocker(a, b plan.Blocker) bool {
	return a.Kind.OnUser() && a.Kind == b.Kind && sameTitle(a.Title, b.Title)
}

func sameTitle(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// blockerKey is what the address of the Blockers tab calls a question or an action.
func blockerKey(b plan.Blocker) string {
	if b.Kind == plan.BlockerQuestion {
		return b.Slug
	}
	return b.ID
}
