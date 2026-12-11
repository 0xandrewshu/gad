package api

import (
	"net/http"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// setPlanStatus is POST /api/plans/{slug}/status, {"status": "paused" | "active"}: Pause and Resume on the plan's page
// . It changes the status directly, as gad plans update does, and
// is recorded the same way, so the Activity page can undo it. A closed plan is refused (change does), since closing and
// reopening go through a request. Pausing only hides the plan: its questions go to agents as before, so resuming has
// nothing to send.
func (c Config) setPlanStatus(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Status plan.PlanStatus `json:"status"`
	}
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	if in.Status != plan.PlanPaused && in.Status != plan.PlanActive {
		writeRefusal(w, refuse(http.StatusBadRequest, "status %q: want paused or active. A plan is closed or reopened by a request", in.Status), Page{})
		return
	}
	slug := r.PathValue("slug")
	page, err := c.change(r.Context(), slug, func(tx *store.Tx, doc *plan.Document, _ mdplan.Page) error {
		if doc.Plan.Status == in.Status {
			return refuse(http.StatusConflict, "plan %s is %s already", doc.Plan.Slug, in.Status)
		}
		_, err := tx.SetPlanStatus(r.Context(), doc.Plan.ID, in.Status)
		return err
	}, nil)
	if err != nil {
		writeRefusal(w, err, page)
		return
	}
	writeValue(w, http.StatusOK, page)
}
