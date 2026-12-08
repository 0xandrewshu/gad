package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// The plans a blockers, links or artifacts batch edits, and the checks they
// share.

// RefPlans is the plans a blockers or links batch has loaded, each edited by every item and saved
// once.
type RefPlans struct {
	Ctx   context.Context
	Tx    *store.Tx
	Docs  map[string]*plan.Document
	Order []string // plan IDs, in the order the batch first loaded them
}

// Plan returns the batch's copy of a plan, loading it on first use.
func (s *RefPlans) Plan(id string) (*plan.Document, error) {
	if d, ok := s.Docs[id]; ok {
		return d, nil
	}
	d, err := LoadPlan(s.Ctx, s.Tx, id)
	if err != nil {
		return nil, err
	}
	s.Docs[id] = &d
	s.Order = append(s.Order, id)
	return &d, nil
}

// TaskOf returns the plan holding a stored task, and the task.
func (s *RefPlans) TaskOf(field, id string) (*plan.Document, plan.Task, error) {
	if !plan.ValidID(id) {
		return nil, plan.Task{}, fmt.Errorf("%s %q isn't a lowercase UUIDv7", field, id)
	}
	pid, err := s.Tx.TaskPlanID(s.Ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, plan.Task{}, fmt.Errorf("%s %s is not a stored task", field, id)
	}
	if err != nil {
		return nil, plan.Task{}, err
	}
	d, err := s.Plan(pid)
	if err != nil {
		return nil, plan.Task{}, err
	}
	for _, t := range d.Tasks {
		if t.ID == id {
			return d, t, nil
		}
	}
	return nil, plan.Task{}, fmt.Errorf("%s %s is not a stored task", field, id)
}

// TaskSlugIn is the slug of the task with this ID in d, or "".
func TaskSlugIn(d plan.Document, id string) string {
	for _, t := range d.Tasks {
		if t.ID == id {
			return t.Slug
		}
	}
	return ""
}

// BadKind is the error for a kind that isn't one of kinds.
func BadKind[K ~string](kinds []K, k string) error {
	names := make([]string, len(kinds))
	for i, x := range kinds {
		names[i] = string(x)
	}
	return fmt.Errorf("unknown kind %q (want %s)", k, strings.Join(names, ", "))
}

// IgnoreSlug checks the slug of a new note, blocker or link, then drops it: gad derives those
// slugs at every save. It's accepted so that delete output, which carries the slug, restores the
// row.
func IgnoreSlug(obj Object) error {
	_, _, err := obj.Str("slug")
	return err
}
