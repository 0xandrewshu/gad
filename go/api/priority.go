package api

import (
	"errors"
	"net/http"
	"slices"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// readPriority reads a body of {"priority": "high"}.
func readPriority(w http.ResponseWriter, r *http.Request) (plan.Priority, error) {
	var in struct {
		Priority plan.Priority `json:"priority"`
	}
	if err := readBody(w, r, &in); err != nil {
		return "", err
	}
	return in.Priority, checkPriority(in.Priority)
}

// checkPriority refuses a priority that isn't one of the five.
func checkPriority(p plan.Priority) error {
	if p.Valid() {
		return nil
	}
	return refuse(http.StatusBadRequest, "priority %q: want %s", p, plan.PriorityNames)
}

// setTaskPriority is POST /api/plans/{slug}/tasks/{number}/priority, {"priority": "high"}. It changes the task as gad tasks update does, and is recorded as the user's, so the Activity page can undo
// it. The priority it has already is no change, and not an error.
func (c Config) setTaskPriority(w http.ResponseWriter, r *http.Request) {
	p, err := readPriority(w, r)
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	number := r.PathValue("number")
	page, err := c.change(r.Context(), r.PathValue("slug"), func(tx *store.Tx, doc *plan.Document, _ mdplan.Page) error {
		i := slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.Slug == number })
		if i < 0 {
			return refuse(http.StatusNotFound, "plan %s has no task %s", doc.Plan.Slug, number)
		}
		if doc.Tasks[i].Priority == p {
			return nil
		}
		doc.Tasks[i].Priority = p
		_, err := tx.SaveByID(r.Context(), *doc)
		return err
	}, nil)
	if err != nil {
		writeRefusal(w, err, page)
		return
	}
	writeValue(w, http.StatusOK, page)
}

// setPlanPriority is POST /api/plans/{slug}/priority, {"priority": "high"}: the control beside the status on the plan's
// page. It's recorded as the user's, as setTaskPriority's change is.
func (c Config) setPlanPriority(w http.ResponseWriter, r *http.Request) {
	p, err := readPriority(w, r)
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	page, err := c.change(r.Context(), r.PathValue("slug"), func(tx *store.Tx, doc *plan.Document, _ mdplan.Page) error {
		_, err := tx.SetPlanPriority(r.Context(), doc.Plan.ID, p)
		return err
	}, nil)
	if err != nil {
		writeRefusal(w, err, page)
		return
	}
	writeValue(w, http.StatusOK, page)
}

// setPlanReview is POST /api/plans/{slug}/review, {"reviewed": true}: the user's review box on the plan's page. Ticked,
// it records that they reviewed the plan now; cleared, that they haven't. The same again changes nothing.
func (c Config) setPlanReview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reviewed *bool `json:"reviewed"`
	}
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	if in.Reviewed == nil {
		writeRefusal(w, refuse(http.StatusBadRequest, "reviewed: want true or false"), Page{})
		return
	}
	page, err := c.change(r.Context(), r.PathValue("slug"), func(tx *store.Tx, doc *plan.Document, _ mdplan.Page) error {
		_, err := tx.SetHumanReview(r.Context(), doc.Plan.ID, *in.Reviewed)
		return err
	}, nil)
	if err != nil {
		writeRefusal(w, err, page)
		return
	}
	writeValue(w, http.StatusOK, page)
}

// setBlockerPriority is POST /api/plans/{slug}/blockers/{id}/priority, {"priority": "high"}, for a blocker of any kind, by
// its ID, or a question's or an action's number. Two tasks that wait on the same thing outside gad have a blocker each,
// which the page shows as one, so they're set together. It needs no updated_at, and leaves the blocker's alone, so that ranking
// a question never refuses the answer someone is writing to it.
func (c Config) setBlockerPriority(w http.ResponseWriter, r *http.Request) {
	p, err := readPriority(w, r)
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	id := r.PathValue("id")
	page, err := c.change(r.Context(), r.PathValue("slug"), func(tx *store.Tx, doc *plan.Document, _ mdplan.Page) error {
		i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == id || b.Kind.OnUser() && b.Slug == id })
		if i < 0 {
			return refuse(http.StatusNotFound, "plan %s has no blocker %s", doc.Plan.Slug, id)
		}
		for _, b := range doc.Blockers {
			if b.ID != doc.Blockers[i].ID && (b.Kind != plan.BlockerExternal || doc.Blockers[i].Kind != b.Kind || b.Title != doc.Blockers[i].Title) {
				continue
			}
			if _, err := tx.SetBlockerPriority(r.Context(), b.ID, p); err != nil {
				return err
			}
		}
		return nil
	}, nil)
	if err != nil {
		writeRefusal(w, err, page)
		return
	}
	writeValue(w, http.StatusOK, page)
}

// setRequestPriority is POST /api/requests/{number}/priority, {"priority": "high"}, for a request that's open or finished.
// Requests have no history, so the Activity page doesn't show it. It leaves the request's updated_at alone, so a check under
// way goes on, and Apply on drafts that the page shows isn't refused.
func (c Config) setRequestPriority(w http.ResponseWriter, r *http.Request) {
	p, err := readPriority(w, r)
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	var page RequestPage
	err = c.Store.Update(r.Context(), func(tx *store.Tx) error {
		req, err := tx.Request(r.Context(), r.PathValue("number"))
		if errors.Is(err, store.ErrNotFound) {
			return refuse(http.StatusNotFound, "no request %s", r.PathValue("number"))
		}
		if err != nil {
			return err
		}
		if _, err := tx.SetRequestPriority(r.Context(), req, p); err != nil {
			return err
		}
		page, err = requestPage(r, tx)
		return err
	})
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusOK, page)
}

// setRequestBlockerPriority is POST /api/requests/{number}/blockers/{id}/priority, {"priority": "high"}, while the
// request is open. Requests have no history, so the Activity page doesn't show it.
func (c Config) setRequestBlockerPriority(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Priority plan.Priority `json:"priority"`
	}
	c.requestWrite(w, r, &in, func(tx *store.Tx, req store.Request, b store.RequestBlocker) error {
		if err := checkPriority(in.Priority); err != nil {
			return err
		}
		if !store.OpenRequest(req.Status) {
			return refuse(http.StatusConflict, "request %s is %s, so its blockers stay as they are", req.Slug, req.Status)
		}
		_, err := tx.SetBlockerPriority(r.Context(), b.ID, in.Priority)
		return err
	})
}

// PrioritiesInput is what POST /api/plans/priority takes: the plans to change, by slug, and the priority each gets.
type PrioritiesInput struct {
	Plans    []string      `json:"plans"`
	Priority plan.Priority `json:"priority"`
}

// PlanPriority is one plan's priority after a change, as POST /api/plans/priority answers it.
type PlanPriority struct {
	Slug     string        `json:"slug"`
	Priority plan.Priority `json:"priority"`
}

// PrioritiesOutput is what POST /api/plans/priority answers: each plan's priority now, in the order asked.
type PrioritiesOutput struct {
	Plans []PlanPriority `json:"plans"`
}

// setPlanPriorities is POST /api/plans/priority, for the plans picked on the Plans page: one transaction, and so one
// change the user can undo. A plan that isn't there or is closed saves nothing.
func (c Config) setPlanPriorities(w http.ResponseWriter, r *http.Request) {
	var in PrioritiesInput
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	if err := checkPriority(in.Priority); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	if len(in.Plans) == 0 {
		writeRefusal(w, refuse(http.StatusBadRequest, "name the plans to change"), Page{})
		return
	}
	out := PrioritiesOutput{Plans: make([]PlanPriority, 0, len(in.Plans))}
	err := c.Store.Update(r.Context(), func(tx *store.Tx) error {
		out.Plans = out.Plans[:0] // a retried transaction starts again
		for _, slug := range in.Plans {
			doc, err := tx.Load(r.Context(), slug)
			if errors.Is(err, store.ErrNotFound) {
				return refuse(http.StatusNotFound, "no plan %q", slug)
			}
			if err != nil {
				return err
			}
			if closed(doc.Plan) {
				return refuse(http.StatusConflict, "plan %s is %s, so its priority stays as it is", slug, doc.Plan.Status)
			}
			if _, err := tx.SetPlanPriority(r.Context(), doc.Plan.ID, in.Priority); err != nil {
				return err
			}
			out.Plans = append(out.Plans, PlanPriority{Slug: slug, Priority: in.Priority})
		}
		return nil
	})
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusOK, out)
}
