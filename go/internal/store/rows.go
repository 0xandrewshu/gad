package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Lookups for the blockers and links commands (cli/refs.go), like NoteStamps and
// NotePlanID for notes.

// BlockerStamps returns the timestamps of every blocker of a plan, by blocker ID.
func (t *Tx) BlockerStamps(ctx context.Context, planID string) (map[string]Stamps, error) {
	rows, err := t.q.ListBlockersByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]Stamps, len(rows))
	for _, r := range rows {
		m[r.ID] = Stamps{CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	return m, nil
}

// LinkStamps returns the timestamps of every link of a plan, by link ID.
func (t *Tx) LinkStamps(ctx context.Context, planID string) (map[string]Stamps, error) {
	rows, err := t.q.ListLinksByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]Stamps, len(rows))
	for _, r := range rows {
		m[r.ID] = Stamps{CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	return m, nil
}

// BlockerPlanID returns the ID of the plan the blocker with the given ID belongs to.
func (t *Tx) BlockerPlanID(ctx context.Context, id string) (string, error) {
	b, err := t.q.GetBlockerByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return b.PlanID, err
}

// LinkPlanID returns the ID of the plan the link with the given ID belongs to.
func (t *Tx) LinkPlanID(ctx context.Context, id string) (string, error) {
	l, err := t.q.GetLinkByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return l.PlanID, err
}

// OpenBlockerIDs returns the plan's open blockers (the open_blockers view), as a set of IDs.
func (t *Tx) OpenBlockerIDs(ctx context.Context, planID string) (map[string]bool, error) {
	rows, err := t.q.ListOpenBlockersByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]bool, len(rows))
	for _, r := range rows {
		m[r.ID] = true
	}
	return m, nil
}

// PlanIDs returns every stored plan's ID, in `plans list` order.
func (t *Tx) PlanIDs(ctx context.Context, repos ...string) ([]string, error) {
	rows, err := t.q.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		if InRepo(strPtr(r.Repo), repos) {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}

// InRepo reports whether a plan first stored in repo belongs to one of repos, a repo's names. No repos
// means every plan does. So does a plan with no repo: it can't be told to be another's.
func InRepo(repo *string, repos []string) bool {
	return repo == nil || len(repos) == 0 || slices.Contains(repos, *repo)
}

// SetPlanOrigin records the repo, branch and checkout a plan was first stored from, unless it has a repo
// already. An empty branch is stored as NULL.
func (t *Tx) SetPlanOrigin(ctx context.Context, planID, repo, branch, worktree string) error {
	return t.q.SetPlanOrigin(ctx, db.SetPlanOriginParams{
		Repo: nullStr(nonEmpty(repo)), Branch: nullStr(nonEmpty(branch)), Worktree: nullStr(nonEmpty(worktree)), ID: planID,
	})
}

// LinksInto returns the IDs of links from other plans into the plan or its tasks, each with the
// ID of the plan that holds it.
func (t *Tx) LinksInto(ctx context.Context, planID string) (ids, planIDs []string, err error) {
	rows, err := t.q.ListLinksToPlan(ctx, nullID(planID))
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rows {
		ids = append(ids, r.ID)
		planIDs = append(planIDs, r.PlanID)
	}
	return ids, planIDs, nil
}

// Now is the transaction's timestamp (RFC 3339, UTC), the one its writes record.
func (t *Tx) Now() string { return t.now }

// Warn adds a warning, printed on stderr once the transaction commits.
func (t *Tx) Warn(format string, a ...any) { t.warnf(format, a...) }

// resolveOrphans links the orphan links of other plans whose text names the plan just saved
// : "x", "plans/x.md", "`x`", each optionally
// followed by a task number ("x:1.1", or before the colon form "x 1.1", "plans/x.md Task 1.1"). Only the last path element is
// compared with the slug, so a repo prefix or an archive folder doesn't matter. Text naming a task
// the plan doesn't have stays an orphan. Each link it links is reported as a warning.
func (t *Tx) resolveOrphans(ctx context.Context, planID, slug string) (bool, error) {
	rows, err := t.q.ListOrphanLinks(ctx)
	if err != nil {
		return false, err
	}
	touched := map[string]bool{}
	for _, l := range rows {
		if l.PlanID == planID || !l.ToRef.Valid {
			continue
		}
		f := splitRefTarget(l.ToRef.String)
		if f == nil || refSlug(f[1]) != slug {
			continue
		}
		var taskID sql.NullString
		if f[2] != "" {
			tk, err := t.q.GetTaskBySlug(ctx, db.GetTaskBySlugParams{PlanSlug: slug, TaskSlug: f[2]})
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return false, err
			}
			if l.FromTaskID.Valid && l.FromTaskID.String == tk.ID {
				continue
			}
			taskID = nullID(tk.ID)
		}
		if err := t.q.UpdateLink(ctx, db.UpdateLinkParams{
			FromTaskID: l.FromTaskID, ToPlanID: nullID(planID), ToTaskID: taskID,
			Title: l.Title, Kind: l.Kind, Orphan: 0, ToRef: sql.NullString{}, UpdatedAt: t.now, ID: l.ID,
		}); err != nil {
			return false, err
		}
		touched[l.PlanID] = true
		from, err := t.q.GetPlanByID(ctx, l.PlanID)
		if err != nil {
			return false, err
		}
		t.warnf("%s %s: linked to %s (it was text, %q)", from.Slug, l.Slug, map[bool]string{true: plan.TaskRef(slug, f[2]), false: slug}[f[2] != ""], l.ToRef.String)
	}
	return len(touched) > 0, t.touch(ctx, touched)
}

// PlansWaitingOn returns the IDs of the plans holding a task blocker that waits on the given
// task and isn't cleared, in the order those blockers were created, each plan once.
func (t *Tx) PlansWaitingOn(ctx context.Context, taskID string) ([]string, error) {
	rows, err := t.q.ListBlockersByBlockingTask(ctx, nullID(taskID))
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range rows {
		if !r.ClearedAt.Valid && !slices.Contains(ids, r.PlanID) {
			ids = append(ids, r.PlanID)
		}
	}
	return ids, nil
}

// SaveCleared is SaveByID for a plan with blockers that the caller has just cleared, given by ID: it
// also adds each one to its task's Work Log. IDs of other plans' blockers are ignored.
//
// The entries go in after the 🚫 sync, so that a task the clear unblocks returns to ⌛ only if it
// already had an entry.
func (t *Tx) SaveCleared(ctx context.Context, doc plan.Document, cleared []string, newID plan.IDGen) (plan.Document, error) {
	res, err := t.SaveByID(ctx, doc)
	if err != nil {
		return doc, err
	}
	logged := false
	for _, id := range cleared {
		for _, bl := range res.Doc.Blockers {
			if bl.ID == id && bl.ClearedAt != nil {
				logCleared(&res.Doc, bl, newID)
				logged = true
			}
		}
	}
	if logged {
		res, err = t.SaveByID(ctx, res.Doc)
	}
	return res.Doc, err
}

// logCleared adds "- <day>: blocker cleared (<what it waited on>): <outcome>" to the Work Log of
// the blocker's task: to the task's last log entry, or a new "Task <slug>" one.
func logCleared(doc *plan.Document, bl plan.Blocker, newID plan.IDGen) {
	slugOf := func(id string) string {
		for _, t := range doc.Tasks {
			if t.ID == id {
				return t.Slug
			}
		}
		return ""
	}
	what := bl.Title
	switch bl.Kind {
	case plan.BlockerTask:
		on := slugOf(string(bl.BlockingTaskID))
		if on == "" && bl.BlockingTaskRef != nil {
			on = *bl.BlockingTaskRef
		}
		what = "waits on " + on
	case plan.BlockerUser:
		what = "user: " + bl.Title
	case plan.BlockerDate:
		what = "until " + *bl.NotBefore
	}
	line := fmt.Sprintf("- %s: blocker cleared (%s)", (*bl.ClearedAt)[:10], what)
	if bl.Outcome != nil && *bl.Outcome != "" {
		line += ": " + *bl.Outcome
	}
	for i := len(doc.Notes) - 1; i >= 0; i-- {
		if n := &doc.Notes[i]; n.Kind == plan.NoteLog && string(n.TaskID) == bl.TaskID {
			n.Body = strings.TrimRight(n.Body, "\n") + "\n" + line
			return
		}
	}
	doc.Notes = append(doc.Notes, plan.Note{
		ID: newID(), PlanID: doc.Plan.ID, TaskID: plan.NullID(bl.TaskID),
		Title: "Task " + slugOf(bl.TaskID), Kind: plan.NoteLog, Body: line,
	})
	doc.SortNotes()
}
