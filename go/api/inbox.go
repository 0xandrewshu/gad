package api

import (
	"errors"
	"net/http"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// InboxPlan is an active plan as the Inbox page gets it: its header, and the parts of its page (mdplan.Page) that hold
// its open work. The page decides what's open with the same code as a plan's own page (ui/src/needs.ts).
type InboxPlan struct {
	Slug      string              `json:"slug"`
	Title     string              `json:"title"`
	Repo      *string             `json:"repo"`
	Tags      []string            `json:"tags,omitempty"` // left out when it has none, as on GET /api/plans
	Phases    []mdplan.PagePhase  `json:"phases"`
	Questions []mdplan.PageTask   `json:"questions"`
	Actions   []mdplan.PageAction `json:"actions"`
	Summaries map[string]string   `json:"summaries"` // by task number or blocker number (B1): its design, or its question's background, in short
}

// getInbox is GET /api/inbox: every active plan's tasks, questions and actions, read at one moment.
func (c Config) getInbox(w http.ResponseWriter, r *http.Request) {
	plans, err := c.Store.List(r.Context())
	out := []InboxPlan{}
	if err == nil {
		err = c.Store.View(r.Context(), func(tx *store.Tx) error {
			for _, p := range plans {
				if !p.Status.Worked() {
					continue
				}
				doc, page, err := c.loadPage(r.Context(), tx, p.Slug, p)
				if errors.Is(err, store.ErrNotFound) {
					continue // deleted since it was listed
				}
				if err != nil {
					return err
				}
				out = append(out, InboxPlan{p.Slug, p.Title, p.Repo, p.Tags, page.Phases, page.Questions, page.Actions, summaries(doc)})
			}
			return nil
		})
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, map[string][]InboxPlan{"plans": out})
}

// summaries is what the Inbox shows under each of a plan's tasks and questions and actions, by number.
func summaries(doc plan.Document) map[string]string {
	out := map[string]string{}
	for _, t := range doc.Tasks {
		if t.Design != nil {
			out[t.Slug] = mdplan.Summary(*t.Design)
		}
	}
	for _, bl := range doc.Blockers {
		if bl.Kind.OnUser() && bl.Body != nil {
			out[bl.Slug] = mdplan.Summary(*bl.Body)
		}
	}
	return out
}
