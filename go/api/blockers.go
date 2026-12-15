package api

import (
	"context"
	"maps"
	"net/http"
	"slices"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// BlockersPlan is an active plan as the Blockers page gets it: its header, and its page's (mdplan.Page) questions and
// actions that aren't done or dropped. Every active plan is there, for the page's filters. The page decides what's open with the same code as a plan's own page (ui/src/needs.ts).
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

// getBlockers is GET /api/blockers: every active plan's unsettled questions and actions, and the blockers of open requests that
// wait on the user, read at one moment.
func (c Config) getBlockers(w http.ResponseWriter, r *http.Request) {
	out, requests := []BlockersPlan{}, []BlockersRequest{}
	err := c.Store.View(r.Context(), func(tx *store.Tx) error {
		plans, err := tx.List(r.Context())
		if err != nil {
			return err
		}
		work, err := c.filedWork(r.Context(), tx)
		if err != nil {
			return err
		}
		for _, p := range plans {
			if !p.Status.Worked() {
				continue
			}
			in := BlockersPlan{
				Slug: p.Slug, Title: p.Title, Repo: p.Repo, Tags: p.Tags,
				Questions: []mdplan.PageTask{}, Actions: []mdplan.PageAction{}, Work: []PageWork{}, Summaries: map[string]string{},
			}
			// Rendering a plan's page is the slow part, and a plan with no open blockers has nothing here to show.
			if p.OpenBlockers > 0 {
				doc, page, err := c.loadPage(r.Context(), tx, p.Slug, p)
				if err != nil {
					return err
				}
				in.Questions = slices.DeleteFunc(page.Questions, func(q mdplan.PageTask) bool { return q.Question == nil || settled(q.Question.Status) })
				in.Actions = slices.DeleteFunc(page.Actions, func(a mdplan.PageAction) bool { return settled(a.Status) })
				numbers := map[string]bool{}
				for _, q := range in.Questions {
					numbers[q.Slug] = true
				}
				for _, a := range in.Actions {
					numbers[a.Number] = true
				}
				in.Summaries = summaries(doc)
				maps.DeleteFunc(in.Summaries, func(number, _ string) bool { return !numbers[number] })
				if filed := work[p.ID]; filed != nil {
					in.Work = filed
				}
			}
			out = append(out, in)
		}
		requests, err = blockersRequests(r.Context(), tx, plans)
		return err
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, map[string]any{"plans": out, "requests": requests})
}

// getBlockersCount is GET /api/blockers/count: how many rows GET /api/blockers gives the Blockers page, for the count in the
// other pages' top bar, which then loads no plan.
func (c Config) getBlockersCount(w http.ResponseWriter, r *http.Request) {
	count := 0
	err := c.Store.View(r.Context(), func(tx *store.Tx) error {
		plans, err := tx.List(r.Context())
		if err != nil {
			return err
		}
		rows, err := tx.BlockerRows(r.Context())
		if err != nil {
			return err
		}
		for _, p := range plans {
			if p.Status.Worked() {
				count += rows[p.ID]
			}
		}
		requests, err := blockersRequests(r.Context(), tx, plans)
		for _, q := range requests {
			count += len(q.Blockers)
		}
		return err
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, map[string]int{"count": count})
}

// settled says whether a blocker's status is one that nothing reopens by itself.
func settled(status string) bool { return status == store.StatusDone || status == store.StatusDropped }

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
