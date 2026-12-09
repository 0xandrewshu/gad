package api

import (
	"context"
	"errors"
	"html"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// nameOutside puts the titles of tasks in other plans in front of their references, and what each of them needs from the
// user after it: "2026-12-01-demo:3.2" alone doesn't tell anyone what they're waiting for.
func nameOutside(ctx context.Context, tx *store.Tx, page *mdplan.Page) error {
	docs := map[string]*plan.Document{}
	name := func(ws []mdplan.PageWaitOn) error {
		for i := range ws {
			w := &ws[i]
			slug, task, ok := plan.SplitTaskRef(w.Text)
			if w.Kind != plan.BlockerTask || w.Task != "" || !ok {
				continue
			}
			if _, ok := docs[slug]; !ok {
				d, err := tx.Load(ctx, slug)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					return err
				}
				docs[slug] = &d // empty when it isn't stored
			}
			for _, t := range docs[slug].Tasks {
				if t.Slug != task {
					continue
				}
				w.TextHTML = mdplan.TitleHTML(t.Title) + " (" + html.EscapeString(w.Text) + ")"
				stamps, err := tx.BlockerStamps(ctx, docs[slug].Plan.ID)
				if err != nil {
					return err
				}
				var yours []string
				for _, b := range docs[slug].Blockers {
					if b.Kind.OnUser() && b.ResolvedAt == nil && stamps[b.ID].Status != store.StatusReview && holds(*docs[slug], b, t.ID) {
						yours = append(yours, "“"+mdplan.TitleHTML(b.Title)+"”")
					}
				}
				if len(yours) > 0 {
					w.TextHTML += ", which waits for you: " + strings.Join(yours, ", ")
				}
			}
		}
		return nil
	}
	tasks := func(ts []mdplan.PageTask) error {
		for i := range ts {
			if err := name(ts[i].WaitsOn); err != nil {
				return err
			}
		}
		return nil
	}
	if err := tasks(page.Questions); err != nil {
		return err
	}
	for _, ph := range page.Phases {
		if err := tasks(ph.Tasks); err != nil {
			return err
		}
	}
	for i := range page.Actions {
		if err := name(page.Actions[i].WaitsOn); err != nil {
			return err
		}
	}
	return nil
}

func holds(d plan.Document, b plan.Blocker, taskID string) bool {
	for _, id := range d.Holds(b) {
		if id == taskID {
			return true
		}
	}
	return false
}
