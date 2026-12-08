package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// plans create's and plans update's work on the database.

// WaitsSummary says what each task of a new plan waits on, so that nobody has to read it again to check.
func WaitsSummary(doc plan.Document) string {
	n := 0
	var b strings.Builder
	for _, t := range doc.Tasks {
		var items []string
		for _, w := range mdplan.TaskWaits(t, doc) {
			items = append(items, w.Item)
		}
		if n += len(items); len(items) > 0 {
			fmt.Fprintf(&b, "\n  %s waits on %s", t.Slug, strings.Join(items, ", "))
		}
	}
	return ", " + CountOf(n, "wait") + b.String()
}

// CreatePlan stores doc as a new plan in tx: the core of `plans create`, which `sync push` shares
// for a markdown plan that isn't stored yet. A plan whose ID or slug is already stored is an error,
// ending with hint(the stored plan's ID, whether it matched by slug).
func CreatePlan(ctx context.Context, tx *store.Tx, doc plan.Document, name string, hint func(id string, bySlug bool) string) (store.SaveResult, error) {
	if _, err := tx.LoadByID(ctx, doc.Plan.ID); err == nil {
		return store.SaveResult{}, fmt.Errorf("%s: plan %s already exists; %s", name, doc.Plan.ID, hint(doc.Plan.ID, false))
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.SaveResult{}, err
	}
	if id, err := tx.PlanIDBySlug(ctx, doc.Plan.Slug); err == nil {
		return store.SaveResult{}, fmt.Errorf("%s: a plan with slug %s already exists (%s); %s", name, doc.Plan.Slug, id, hint(id, true))
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.SaveResult{}, err
	}
	return SaveDocument(ctx, tx, doc, name)
}

// SaveDocument saves a whole plan document in tx, naming the input in an error.
func SaveDocument(ctx context.Context, tx *store.Tx, doc plan.Document, name string) (store.SaveResult, error) {
	res, err := tx.Save(ctx, doc)
	if err != nil {
		return res, fmt.Errorf("%s: %w", name, err)
	}
	return res, nil
}

// SaveSummary is the stderr line saying what a whole-document save changed.
func SaveSummary(res store.SaveResult) string {
	msg := fmt.Sprintf("saved %s (%s): %d phases, %d tasks", res.Doc.Plan.Slug, res.Doc.Plan.ID, len(res.Doc.Phases), len(res.Doc.Tasks))
	if res.KeptIDs > 0 {
		msg += fmt.Sprintf(" (%d existing IDs kept)", res.KeptIDs)
	}
	if !res.Changed {
		msg += " (no changes)"
	}
	return msg
}

// UpdatePlanHeader changes the header fields given in obj on the stored plan, and saves it in tx.
func UpdatePlanHeader(ctx context.Context, tx *store.Tx, stored plan.Document, obj Object, name string) (store.SaveResult, error) {
	// updated_at, counts and stale are `plans list`'s read-only fields: accepted, so a list item
	// goes back in, and ignored.
	if err := obj.CheckKeys("id", "slug", "title", "objective", "created_at", "status", "updated_at", "counts", "open_blockers", "stale", "repo", "branch", "worktree", "copy_of"); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	p := &stored.Plan
	if err := obj.Unchanged("id", &p.ID); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	if err := obj.Unchanged("created_at", p.CreatedAt); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	slug, ok, err := obj.Str("slug")
	if err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	if ok {
		if err := CheckSlugFree(ctx, tx, p.ID, slug); err != nil {
			return store.SaveResult{}, err
		}
		p.Slug = slug
	}
	if title, ok, err := obj.Str("title"); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	} else if ok {
		p.Title = title
	}
	if objective, ok, err := obj.Nullable("objective"); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	} else if ok {
		p.Objective = objective
	}
	status, setStatus, err := obj.Str("status")
	if err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	if setStatus && !plan.PlanStatus(status).Valid() { // before the save, which would be kept with a status refused after it
		return store.SaveResult{}, Usage(fmt.Sprintf("%s: status %q: want one of %s", name, status, joinStatuses(plan.PlanStatuses)))
	}
	res, err := tx.Save(ctx, stored)
	if err != nil || !setStatus {
		return res, err
	}
	return WithStatus(ctx, tx, res, plan.PlanStatus(status))
}

// WithStatus sets the saved plan's status, the one thing a save leaves alone, and returns the
// result with it.
func WithStatus(ctx context.Context, tx *store.Tx, res store.SaveResult, status plan.PlanStatus) (store.SaveResult, error) {
	if _, err := tx.SetPlanStatus(ctx, res.Doc.Plan.ID, status); err != nil {
		return res, err
	}
	if status == plan.PlanArchived {
		if err := WarnPointing(ctx, tx, res.Doc.Plan); err != nil {
			return res, err
		}
	}
	res.Doc.Plan.Status = status
	return res, nil
}

// UpdateWholePlan replaces a stored plan's contents with a full document, as a re-import does:
// rows are matched by ID, then slug, and keep their stored IDs. The document's plan ID may differ
// from the stored one (convert makes new IDs), unless it belongs to another stored plan.
func UpdateWholePlan(ctx context.Context, tx *store.Tx, stored plan.Document, data []byte, name string) (store.SaveResult, error) {
	doc, err := plan.Decode(bytes.NewReader(data))
	if err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	id := stored.Plan.ID
	if doc.Plan.ID != id {
		if _, err := tx.LoadByID(ctx, doc.Plan.ID); err == nil {
			return store.SaveResult{}, fmt.Errorf("%s: id can't be updated: plan id %s is another stored plan", name, doc.Plan.ID)
		} else if !errors.Is(err, store.ErrNotFound) {
			return store.SaveResult{}, err
		}
		given := doc.Plan.ID
		doc.Plan.ID = id
		for i := range doc.Phases {
			doc.Phases[i].PlanID = id
		}
		for i := range doc.Tasks {
			doc.Tasks[i].PlanID = id
		}
		for i := range doc.Notes {
			doc.Notes[i].PlanID = id
		}
		for i := range doc.Blockers {
			doc.Blockers[i].PlanID = id
		}
		for i := range doc.Artifacts {
			doc.Artifacts[i].PlanID = id
		}
		for i := range doc.Links {
			doc.Links[i].PlanID = id
			if string(doc.Links[i].ToPlanID) == given { // a link to one of the plan's own tasks
				doc.Links[i].ToPlanID = plan.NullID(id)
			}
		}
	}
	if !eqStr(doc.Plan.CreatedAt, stored.Plan.CreatedAt) {
		return store.SaveResult{}, fmt.Errorf("%s: created_at can't be updated (stored %s, got %s)", name, Show(stored.Plan.CreatedAt), Show(doc.Plan.CreatedAt))
	}
	if err := CheckSlugFree(ctx, tx, id, doc.Plan.Slug); err != nil {
		return store.SaveResult{}, err
	}
	res, err := SaveDocument(ctx, tx, doc, name)
	if err != nil || doc.Plan.Status == "" {
		return res, err
	}
	return WithStatus(ctx, tx, res, doc.Plan.Status) // a document that names a status sets it
}

// agent moves those to the copy.
func WarnPointing(ctx context.Context, tx *store.Tx, p plan.Plan) error {
	ptrs, err := tx.PointingAt(ctx, p.ID)
	if err != nil || len(ptrs) == 0 {
		return err
	}
	var names []string
	for _, x := range ptrs {
		names = append(names, fmt.Sprintf("%s:%s (%s)", x.PlanSlug, x.Slug, x.What))
	}
	tx.Warn("%s is archived, and other plans still point at it: %s. If a copy goes on in its place, point them at the copy",
		p.Slug, strings.Join(names, ", "))
	return nil
}

// Origin is where a plan is from: the repo, branch and checkout (with ~ for the home directory) it was created in.
type Origin struct {
	Repo, Branch, Directory string
}

// NewPlanInput is a whole new plan for plans create, and the form it was given in: "markdown", "title" (a header
// object, started from the template) or "document".
type NewPlanInput struct {
	Doc    plan.Document
	Name   string // how errors name the input
	From   string
	Origin Origin
	DryRun bool
}

// NewPlanOut is the stored plan, and the line for stderr.
type NewPlanOut struct {
	Doc     plan.Document
	Summary string
}

// CreateNewPlan stores in.Doc as a new plan, from where it was created. A plan whose ID or slug is already stored is
// an error, with a hint for the form it was given in.
func CreateNewPlan(ctx context.Context, tx *store.Tx, _ Deps, in NewPlanInput) (NewPlanOut, error) {
	hint := func(id string, bySlug bool) string {
		switch {
		case in.From == "title":
			return "pass another \"slug\", or change the plan: gad plans update " + id
		case in.From == "markdown":
			return "pass another --slug, or change that plan: gad tasks update, gad notes update or gad plans replace (gad help markdown)"
		case bySlug:
			return "to re-import it:\n  gad plans update " + id + " < plan.json"
		}
		return "to change it:\n  gad plans update " + id
	}
	res, err := CreatePlan(ctx, tx, in.Doc, in.Name, hint)
	if err != nil {
		return NewPlanOut{}, err
	}
	if in.Origin.Repo != "" {
		if err := tx.SetPlanOrigin(ctx, res.Doc.Plan.ID, in.Origin.Repo, in.Origin.Branch, in.Origin.Directory); err != nil {
			return NewPlanOut{}, err
		}
	}
	if in.From == "markdown" {
		WarnNewQuestions(tx, nil, res.Doc)
	}
	summary := SaveSummary(res)
	if in.From == "markdown" {
		summary += WaitsSummary(res.Doc)
	}
	if in.From == "title" && !in.DryRun {
		// plans create only stores: say how to get the file.
		summary += "; to write the file: gad sync pull " + res.Doc.Plan.ID
	}
	return NewPlanOut{Doc: res.Doc, Summary: summary}, nil
}

// UpdatePlanInput is a plans update: a whole plan document (with a "plan" key), or header fields, for plan ID. Name
// is how errors name the input.
type UpdatePlanInput struct {
	ID   string
	Data []byte
	Name string
}

// UpdatePlan saves a plans update, and returns the plan, and for a whole document the line for stderr.
func UpdatePlan(ctx context.Context, tx *store.Tx, _ Deps, in UpdatePlanInput) (NewPlanOut, error) {
	obj, err := DecodeObject(in.Data)
	if err != nil {
		return NewPlanOut{}, fmt.Errorf("%s: %w (a plan document, or plan header fields)", in.Name, err)
	}
	stored, err := LoadPlan(ctx, tx, in.ID)
	if err != nil {
		return NewPlanOut{}, err
	}
	var res store.SaveResult
	_, whole := obj["plan"]
	if whole {
		res, err = UpdateWholePlan(ctx, tx, stored, in.Data, in.Name)
	} else {
		res, err = UpdatePlanHeader(ctx, tx, stored, obj, in.Name)
	}
	if err != nil {
		return NewPlanOut{}, err
	}
	out := NewPlanOut{Doc: res.Doc}
	if whole {
		out.Summary = SaveSummary(res)
	}
	return out, nil
}

// joinStatuses lists statuses for a message: "active, completed or archived".
func joinStatuses(ss []plan.PlanStatus) string {
	var b strings.Builder
	for i, s := range ss {
		switch {
		case i == 0:
		case i == len(ss)-1:
			b.WriteString(" or ")
		default:
			b.WriteString(", ")
		}
		b.WriteString(string(s))
	}
	return b.String()
}
