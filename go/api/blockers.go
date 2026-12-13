package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// BlockersPlan is an active plan as the Blockers page gets it: its header, and its page's (mdplan.Page) questions and
// actions. The page decides what's open with the same code as a plan's own page (ui/src/needs.ts).
type BlockersPlan struct {
	Slug      string              `json:"slug"`
	Title     string              `json:"title"`
	Repo      *string             `json:"repo"`
	Tags      []string            `json:"tags,omitempty"` // left out when it has none, as on GET /api/plans
	Questions []mdplan.PageTask   `json:"questions"`
	Actions   []mdplan.PageAction `json:"actions"`
	Work      []PageWork          `json:"work"`      // its questions and actions that are read before the user is asked
	Summaries map[string]string   `json:"summaries"` // by blocker number (B1): its background, in short
}

// BlockersRequest is an open request with blockers that wait on the user. Its repos and tags are those of the plans it's
// about, for the page's filters.
type BlockersRequest struct {
	Slug     string        `json:"slug"` // its number
	Title    string        `json:"title"`
	Repos    []string      `json:"repos,omitempty"`
	Tags     []string      `json:"tags,omitempty"`
	Blockers []BlockersRow `json:"blockers"`
}

// BlockersRow is a question or an action on a request, to answer, or with a reply that isn't sent yet.
type BlockersRow struct {
	Slug      string        `json:"slug"` // B1
	Title     string        `json:"title"`
	Kind      string        `json:"kind"`   // user_question or user_action
	Status    string        `json:"status"` // open or ready
	Priority  plan.Priority `json:"priority"`
	Summary   string        `json:"summary"` // its background, in short
	CreatedAt string        `json:"created_at"`
}

// getBlockers is GET /api/blockers: every active plan's questions and actions, and the blockers of open requests that
// wait on the user, read at one moment.
func (c Config) getBlockers(w http.ResponseWriter, r *http.Request) {
	plans, err := c.Store.List(r.Context())
	out, requests := []BlockersPlan{}, []BlockersRequest{}
	if err == nil {
		err = c.Store.View(r.Context(), func(tx *store.Tx) error {
			work, err := c.filedWork(r.Context(), tx)
			if err != nil {
				return err
			}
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
				filed := work[p.ID]
				if filed == nil {
					filed = []PageWork{}
				}
				out = append(out, BlockersPlan{p.Slug, p.Title, p.Repo, p.Tags, page.Questions, page.Actions, filed, summaries(doc)})
			}
			requests, err = blockersRequests(r.Context(), tx, plans)
			return err
		})
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, map[string]any{"plans": out, "requests": requests})
}

// blockersRequests are the open requests with blockers that wait on the user, by number.
func blockersRequests(ctx context.Context, tx *store.Tx, plans []plan.StoredPlan) ([]BlockersRequest, error) {
	all, err := tx.Requests(ctx)
	if err != nil {
		return nil, err
	}
	out := []BlockersRequest{}
	for _, q := range all {
		if !store.OpenRequest(q.Status) {
			continue
		}
		blockers, err := tx.RequestBlockers(ctx, q.ID)
		if err != nil {
			return nil, err
		}
		in := BlockersRequest{Slug: q.Slug, Title: q.Title}
		for _, b := range blockers {
			if b.Status != store.StatusOpen && b.Status != store.StatusReady {
				continue
			}
			row := BlockersRow{Slug: b.Slug, Title: b.Title, Kind: b.Kind, Status: b.Status, Priority: b.Priority, CreatedAt: b.CreatedAt}
			if b.Body != nil {
				row.Summary = mdplan.Summary(*b.Body)
			}
			in.Blockers = append(in.Blockers, row)
		}
		if len(in.Blockers) == 0 {
			continue
		}
		for _, about := range q.Plans {
			i := slices.IndexFunc(plans, func(p plan.StoredPlan) bool { return p.ID == about.PlanID })
			if i < 0 {
				continue // deleted since
			}
			if p := plans[i]; p.Repo != nil && !slices.Contains(in.Repos, *p.Repo) {
				in.Repos = append(in.Repos, *p.Repo)
			}
			for _, t := range plans[i].Tags {
				if !slices.Contains(in.Tags, t) {
					in.Tags = append(in.Tags, t)
				}
			}
		}
		out = append(out, in)
	}
	return out, nil
}

// summaries is what the Blockers page shows under each of a plan's questions and actions, by number.
func summaries(doc plan.Document) map[string]string {
	out := map[string]string{}
	for _, bl := range doc.Blockers {
		if bl.Kind.OnUser() && bl.Body != nil {
			out[bl.Slug] = mdplan.Summary(*bl.Body)
		}
	}
	return out
}
