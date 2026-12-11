package api

import (
	"errors"
	"net/http"
	"slices"

	"gad/internal/plan"
	"gad/internal/store"
)

// TagsInput is what POST /api/plans/tags takes: the plans to change, by slug, the tags to put on each and the tags to
// take off each.
type TagsInput struct {
	Plans  []string `json:"plans"`
	Add    []string `json:"add"`
	Remove []string `json:"remove"`
}

// PlanTags is one plan's tags after a change, as POST /api/plans/tags answers them.
type PlanTags struct {
	Slug string   `json:"slug"`
	Tags []string `json:"tags"`
}

// TagsOutput is what POST /api/plans/tags answers: each plan's tags now, in the order asked.
type TagsOutput struct {
	Plans []PlanTags `json:"plans"`
}

// editTags is POST /api/plans/tags, the Plans page's tag editor: it puts tags on several plans and takes others off,
// in one transaction and so one change the user can undo. Each plan's stored tags are read in that transaction, so a
// tag an agent added meanwhile stays. A plan that isn't there, or a tag that breaks the rule, saves nothing.
func (c Config) editTags(w http.ResponseWriter, r *http.Request) {
	var in TagsInput
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	if err := checkTagsInput(in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	out := TagsOutput{Plans: make([]PlanTags, 0, len(in.Plans))}
	err := c.Store.Update(r.Context(), func(tx *store.Tx) error {
		out.Plans = out.Plans[:0] // a retried transaction starts again
		for _, slug := range in.Plans {
			id, err := tx.PlanIDBySlug(r.Context(), slug)
			if errors.Is(err, store.ErrNotFound) {
				return refuse(http.StatusNotFound, "no plan %q", slug)
			}
			if err != nil {
				return err
			}
			stored, err := tx.PlanTags(r.Context(), id)
			if err != nil {
				return err
			}
			tags := plan.EditTags(stored, in.Add, in.Remove)
			if _, err := tx.SetPlanTags(r.Context(), id, tags); err != nil {
				return err
			}
			if tags == nil {
				tags = []string{}
			}
			out.Plans = append(out.Plans, PlanTags{Slug: slug, Tags: tags})
		}
		return nil
	})
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusOK, out)
}

// checkTagsInput refuses a call that names no plan, changes nothing, or has a tag that breaks the rule or is both put
// on and taken off.
func checkTagsInput(in TagsInput) error {
	switch {
	case len(in.Plans) == 0:
		return refuse(http.StatusBadRequest, "name the plans to tag")
	case len(in.Add) == 0 && len(in.Remove) == 0:
		return refuse(http.StatusBadRequest, "name tags to add or remove")
	}
	for _, tag := range append(slices.Clone(in.Add), in.Remove...) {
		if msg := plan.TagProblem(tag); msg != "" {
			return refuse(http.StatusBadRequest, "%s", msg)
		}
	}
	for _, tag := range in.Add {
		if slices.Contains(in.Remove, tag) {
			return refuse(http.StatusBadRequest, "tag %q is both added and removed", tag)
		}
	}
	return nil
}
