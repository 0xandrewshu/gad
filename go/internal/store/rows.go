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

// BlockerStamps returns the timestamps of every blocker and wait of a plan, by ID.
func (t *Tx) BlockerStamps(ctx context.Context, planID string) (map[string]Stamps, error) {
	rows, waits, err := loadDocRows(ctx, t.q, planID)
	if err != nil {
		return nil, err
	}
	now, err := t.staleStatuses(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[string]Stamps, len(rows)+len(waits))
	for _, r := range rows {
		s := Stamps{CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, Status: r.Status, Step: r.Step.String}
		if n, ok := now[r.blockerID]; ok {
			s.Status, s.Step = n.Status, n.Step
		}
		m[r.ID] = s
	}
	for _, w := range waits {
		s := m[w.ID] // a task's wait on a task is also a row above, with its status
		s.CreatedAt, s.UpdatedAt = w.CreatedAt, w.UpdatedAt
		m[w.ID] = s
	}
	return m, nil
}

// staleStatuses is what the stored status and step should be instead, by blocker ID, where they're behind what this
// write changed so far, or the clock (blockers.checking_until). It's only worked out here, not stored: a View can't
// write. The query reads every plan's blockers, so a read-only transaction asks once, however many plans it loads. A
// write asks each time, since its own changes move the answer.
func (t *Tx) staleStatuses(ctx context.Context) (map[string]db.BlockersStaleStatus, error) {
	if t.stale != nil {
		return t.stale, nil
	}
	rows, err := t.q.ListStaleBlockerStatuses(ctx)
	if err != nil {
		return nil, err
	}
	stale := make(map[string]db.BlockersStaleStatus, len(rows))
	for _, s := range rows {
		stale[s.ID] = s
	}
	if !t.write {
		t.stale = stale
	}
	return stale, nil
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
	b, err := docBlockerByID(ctx, t.q, id)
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

// OpenBlockerIDs returns the plan's open document blockers (by the open_blockers view), as a set of IDs: a question's
// or an action's, or for a task's wait on a task or an external blocker, the wait's row as the document has it.
func (t *Tx) OpenBlockerIDs(ctx context.Context, planID string) (map[string]bool, error) {
	rows, err := t.q.ListOpenBlockersByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	open := make(map[string]bool, len(rows))
	for _, r := range rows {
		open[r.ID] = true
	}
	bs, _, err := loadDocRows(ctx, t.q, planID)
	if err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, b := range bs {
		if open[b.blockerID] {
			m[b.ID] = true
		}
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

// Now is the transaction's timestamp (RFC 3339, UTC), the one its writes record. In a View it's later than every write
// this gad made before. To compare a time with saved ones, take it from here: the clock can be set back (lastTime).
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
// task and isn't resolved, or a question or an action that waits on it, each plan once.
func (t *Tx) PlansWaitingOn(ctx context.Context, taskID string) ([]string, error) {
	var ids []string
	waits, err := t.q.ListWaitsOnTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	for _, w := range waits {
		if !slices.Contains(ids, w.PlanID) {
			ids = append(ids, w.PlanID)
		}
	}
	return ids, nil
}

// SaveResolved is SaveByID for a plan with blockers that the caller has just resolved, given by ID: it
// also adds each one to its task's Work Log. IDs of other plans' blockers are ignored.
//
// The entries go in after the 🚫 sync, so that a task this unblocks returns to ⌛ only if it
// already had an entry.
func (t *Tx) SaveResolved(ctx context.Context, doc plan.Document, resolved []string, newID plan.IDGen) (plan.Document, error) {
	res, err := t.SaveByID(ctx, doc)
	if err != nil {
		return doc, err
	}
	logged := false
	for _, id := range resolved {
		// A task's wait on a task that was resolved is deleted with it: the document given still has it.
		blockers := res.Doc.Blockers
		if !slices.ContainsFunc(blockers, func(bl plan.Blocker) bool { return bl.ID == id }) {
			blockers = doc.Blockers
		}
		for _, bl := range blockers {
			if bl.ID == id && bl.ResolvedAt != nil && bl.Kind != plan.BlockerQuestion { // an answer is kept on its question
				logResolved(&res.Doc, bl, newID)
				logged = true
			}
		}
	}
	if logged {
		res, err = t.SaveByID(ctx, res.Doc)
	}
	return res.Doc, err
}

// logResolved adds "- <day>: blocker resolved (<what it waited on>): <outcome>" to the Work Log of
// each task that the blocker held up: to the task's last log entry, or a new "Task <slug>" one.
func logResolved(doc *plan.Document, bl plan.Blocker, newID plan.IDGen) {
	slugOf := func(id string) string {
		for _, t := range doc.Tasks {
			if t.ID == id {
				return t.Slug
			}
		}
		return ""
	}
	line := resolvedLine(bl, slugOf)
	for _, id := range doc.Holds(bl) {
		logLine(doc, id, slugOf(id), line, newID)
	}
	doc.SortNotes()
}

func resolvedLine(bl plan.Blocker, slugOf func(id string) string) string {
	what := bl.Title
	switch bl.Kind {
	case plan.BlockerTask:
		on := slugOf(string(bl.BlockingTaskID))
		if on == "" && bl.BlockingTaskRef != nil {
			on = *bl.BlockingTaskRef
		}
		what = "waits on " + on
	case plan.BlockerAction:
		what = "user: " + bl.Title
	}
	line := fmt.Sprintf("- %s: blocker resolved (%s)", (*bl.ResolvedAt)[:10], what)
	if bl.Outcome != nil && *bl.Outcome != "" {
		line += ": " + *bl.Outcome
	}
	return line
}

// ReopenAction takes back that an action is done. The line that SaveResolved added to the Work Logs goes too:
// with it, a task that nobody has worked on would count as started the next time it's unblocked.
func (t *Tx) ReopenAction(ctx context.Context, doc plan.Document, id string) error {
	i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == id && b.Kind == plan.BlockerAction })
	if i < 0 || doc.Blockers[i].Outcome == nil {
		return ErrNotFound
	}
	b := &doc.Blockers[i]
	line, held := "", doc.Holds(*b)
	if b.ResolvedAt != nil {
		line = resolvedLine(*b, nil)
	}
	doc.Notes = slices.DeleteFunc(doc.Notes, func(n plan.Note) bool { // the whole entry, when it has nothing else
		return n.Kind == plan.NoteLog && slices.Contains(held, string(n.TaskID)) && strings.TrimSpace(n.Body) == line
	})
	for i := range doc.Notes {
		if n := &doc.Notes[i]; n.Kind == plan.NoteLog && slices.Contains(held, string(n.TaskID)) {
			lines := strings.Split(n.Body, "\n")
			if at := slices.Index(lines, line); at >= 0 {
				n.Body = strings.Join(slices.Delete(lines, at, at+1), "\n")
			}
		}
	}
	b.Outcome, b.ResolvedAt = nil, nil
	_, err := t.SaveByID(ctx, doc)
	return err
}

// logLine adds a line to a task's last Work Log entry, or in a new one.
func logLine(doc *plan.Document, taskID, slug, line string, newID plan.IDGen) {
	for i := len(doc.Notes) - 1; i >= 0; i-- {
		if n := &doc.Notes[i]; n.Kind == plan.NoteLog && string(n.TaskID) == taskID {
			n.Body = strings.TrimRight(n.Body, "\n") + "\n" + line
			return
		}
	}
	doc.Notes = append(doc.Notes, plan.Note{
		ID: newID(), PlanID: doc.Plan.ID, TaskID: plan.NullID(taskID),
		Title: "Task " + slug, Kind: plan.NoteLog, Body: line,
	})
}

// HeldTasks returns the stored tasks that a question or an action holds up, in any plan, as task ID -> plan ID.
func (t *Tx) HeldTasks(ctx context.Context, blockerID string) (map[string]string, error) {
	rows, err := t.q.ListWaitsOnBlocker(ctx, blockerID)
	if err != nil {
		return nil, err
	}
	held := map[string]string{}
	for _, w := range rows {
		if w.TaskID.Valid {
			held[w.TaskID.String] = w.PlanID
		}
	}
	return held, nil
}

// PlanInsertedAt returns when gad inserted a plan's row (RFC 3339, UTC), or "" for a plan stored before it kept that.
func (t *Tx) PlanInsertedAt(ctx context.Context, planID string) (string, error) {
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("plan not found: %s: %w", planID, ErrNotFound)
	}
	return p.InsertedAt.String, err
}

// UpdatePlanOrigin sets a plan's repo, branch and checkout (gad plans update); nil clears one. It reports whether they
// changed.
func (t *Tx) UpdatePlanOrigin(ctx context.Context, planID string, repo, branch, worktree *string) (bool, error) {
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("plan not found: %s: %w", planID, ErrNotFound)
	}
	if err != nil {
		return false, err
	}
	if eqPtr(strPtr(p.Repo), repo) && eqPtr(strPtr(p.Branch), branch) && eqPtr(strPtr(p.Worktree), worktree) {
		return false, nil
	}
	return true, t.q.UpdatePlanOrigin(ctx, db.UpdatePlanOriginParams{
		Repo: nullStr(repo), Branch: nullStr(branch), Worktree: nullStr(worktree), UpdatedAt: t.now, ID: planID,
	})
}

// PlanOrigin returns where a plan was first stored from: its repo, branch and checkout, with its ID and slug.
func (t *Tx) PlanOrigin(ctx context.Context, planID string) (plan.StoredPlan, error) {
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return plan.StoredPlan{}, fmt.Errorf("plan not found: %s: %w", planID, ErrNotFound)
	}
	if err != nil {
		return plan.StoredPlan{}, err
	}
	return plan.StoredPlan{Plan: plan.Plan{ID: p.ID, Slug: p.Slug, Title: p.Title}, Repo: strPtr(p.Repo), Branch: strPtr(p.Branch), Worktree: strPtr(p.Worktree)}, nil
}

// Warnings returns what the transaction has warned about so far, for a caller that reports them itself (a server
// sends them back with its answer).
func (t *Tx) Warnings() []string { return slices.Clone(t.warns) }

// SetForce makes this transaction's saves keep task statuses that disagree with the blockers, as Store.SetForce does for
// every transaction (--force, for one call to a server).
func (t *Tx) SetForce(force bool) { t.force = force }
