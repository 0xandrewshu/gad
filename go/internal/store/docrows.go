package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Only blockers block. A blockers row is a condition: a task to
// finish (kind task, one per plan and task, which everything in the plan that waits on that task shares), a question or
// an action for the user, or something outside gad. blocker_waits says what waits on it: a task, or a question or an
// action that isn't the user's turn yet.
//
// A plan document keeps the shape it had: each task's wait on a task or an external blocker is a row of its
// ## Blockers, of that kind, and a question's wait on a task is a wait with blocking_task_id. The store translates:
//   - a document row of kind task is the task's wait, under the row's ID, on the plan's blocker for the task it waits on;
//   - one of kind external is that blocker, under the row's ID, with its task's wait under plan.OldWaitID of it. One
//     that a deleted task left behind (tasks_before_delete) is under its wait's ID: the trigger gives each task that
//     waited on the task a blocker of its own, so each is resolved by itself;
//   - a question or an action is its blockers row;
//   - a wait on a question or an action is its row, and a question's wait on a task its row on the task's blocker.

// docBlocker is one of a plan document's blockers, as stored.
type docBlocker struct {
	ID             string
	PlanID         string
	TaskID         sql.NullString // kind task or external: the task that waits
	BlockingTaskID sql.NullString // kind task: the task it waits on
	Slug           string         // a question's or an action's number; for the other kinds, derived on load
	Title          string
	Kind           string
	Body           sql.NullString
	RelevantFiles  sql.NullString
	Status         string
	Step           sql.NullString
	Outcome        sql.NullString
	ResolvedAt     sql.NullString
	Priority       string
	CreatedAt      string
	UpdatedAt      string

	blockerID string // the blockers row: for a question or an action, ID
	waitID    string // kind task or external: the task's blocker_waits row
}

// docWait is one of a plan document's waits, as stored: what waits on a question or an action, or a question's wait
// on a task.
type docWait struct {
	ID                string
	PlanID            string
	TaskID            sql.NullString
	BlockerID         sql.NullString // what waits, when it's a question or an action
	BlockingTaskID    sql.NullString // what it waits on, when that's a task
	BlockingBlockerID sql.NullString // what it waits on, when that's a question or an action
	CreatedAt         string
	UpdatedAt         string

	blockerID string // the blockers row it waits on
}

// Waiting is the ID of what waits.
func (w docWait) Waiting() string { return w.TaskID.String + w.BlockerID.String }

// On is the ID of what w waits on, a task or a blocker.
func (w docWait) On() string { return w.BlockingTaskID.String + w.BlockingBlockerID.String }

// onUser reports whether a blockers row of kind k is a question or an action.
func onUser(k string) bool { return plan.BlockerKind(k).OnUser() }

// docRows makes a plan's document blockers and waits from its blockers and blocker_waits rows. blockers are the plan's
// own; a wait on a blocker that isn't among them is on another plan's question or action.
func docRows(blockers []db.Blocker, waits []db.BlockerWait) ([]docBlocker, []docWait) {
	byID := map[string]db.Blocker{}
	for _, b := range blockers {
		byID[b.ID] = b
	}
	var bs []docBlocker
	var ws []docWait
	for _, b := range blockers {
		if onUser(b.Kind) {
			bs = append(bs, docBlocker{
				ID: b.ID, PlanID: b.PlanID.String, Slug: b.Slug, Title: b.Title, Kind: b.Kind, Body: b.Body,
				RelevantFiles: b.RelevantFiles, Status: b.Status, Step: b.Step, Outcome: b.Outcome, ResolvedAt: b.ResolvedAt,
				Priority: b.Priority, CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt, blockerID: b.ID,
			})
		}
	}
	for _, w := range waits {
		b, own := byID[w.BlockerID]
		switch {
		case !own || onUser(b.Kind):
			ws = append(ws, docWait{
				ID: w.ID, PlanID: w.PlanID, TaskID: w.TaskID, BlockerID: w.WaitingBlockerID,
				BlockingBlockerID: nullID(w.BlockerID), CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt, blockerID: w.BlockerID,
			})
		case w.WaitingBlockerID.Valid:
			// A question's wait on a task. One on something outside gad is left out, as the cascade did before:
			// saving the plan deletes it (refRows.unshown).
			if b.Kind == string(plan.BlockerTask) {
				ws = append(ws, docWait{
					ID: w.ID, PlanID: w.PlanID, BlockerID: w.WaitingBlockerID, BlockingTaskID: b.WatchedTaskID,
					CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt, blockerID: b.ID,
				})
			}
		case b.Kind == string(plan.BlockerTask):
			bs = append(bs, docBlocker{
				ID: w.ID, PlanID: w.PlanID, TaskID: w.TaskID, BlockingTaskID: b.WatchedTaskID, Kind: b.Kind, Status: b.Status, Step: b.Step,
				Priority: b.Priority, CreatedAt: w.CreatedAt, UpdatedAt: max(w.UpdatedAt, b.UpdatedAt), blockerID: b.ID, waitID: w.ID,
			})
		default: // external
			id := w.ID
			if w.ID == plan.OldWaitID(b.ID) {
				id = b.ID
			}
			bs = append(bs, docBlocker{
				ID: id, PlanID: w.PlanID, TaskID: w.TaskID, Title: b.Title, Kind: b.Kind, Status: b.Status, Step: b.Step, Outcome: b.Outcome,
				ResolvedAt: b.ResolvedAt, Priority: b.Priority, CreatedAt: min(w.CreatedAt, b.CreatedAt), UpdatedAt: max(w.UpdatedAt, b.UpdatedAt),
				blockerID: b.ID, waitID: w.ID,
			})
		}
	}
	slices.SortFunc(bs, func(a, b docBlocker) int {
		return cmp.Or(strings.Compare(a.CreatedAt, b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return bs, ws
}

// loadDocRows reads a plan's document blockers and waits.
func loadDocRows(ctx context.Context, q *db.Queries, planID string) ([]docBlocker, []docWait, error) {
	blockers, err := q.ListBlockersByPlan(ctx, planID)
	if err != nil {
		return nil, nil, err
	}
	waits, err := q.ListBlockerWaitsByPlan(ctx, planID)
	if err != nil {
		return nil, nil, err
	}
	bs, ws := docRows(blockers, waits)
	return bs, ws, nil
}

// docBlockerByID finds a stored document blocker of any plan by its ID: a blocker's, or a task's wait's.
func docBlockerByID(ctx context.Context, q *db.Queries, id string) (docBlocker, error) {
	planID := ""
	if b, err := q.GetBlockerByID(ctx, id); err == nil {
		planID = b.PlanID.String
		if !b.PlanID.Valid {
			return docBlocker{}, sql.ErrNoRows // a request's
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return docBlocker{}, err
	} else if w, err := q.GetBlockerWaitByID(ctx, id); err == nil {
		planID = w.PlanID
	} else {
		return docBlocker{}, err
	}
	bs, _, err := loadDocRows(ctx, q, planID)
	if err != nil {
		return docBlocker{}, err
	}
	for _, b := range bs {
		if b.ID == id {
			return b, nil
		}
	}
	return docBlocker{}, sql.ErrNoRows
}

// watchedBlocker is the ID of the plan's blocker for the task to finish, which it makes when there's none.
func (sv *saver) watchedBlocker(ctx context.Context, planID, taskID string) (string, error) {
	b, err := sv.q.GetWatchedBlocker(ctx, db.GetWatchedBlockerParams{WatchedTaskID: taskID, PlanID: planID})
	if err == nil {
		return b.ID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	id := sv.newID()
	if err := sv.q.InsertBlocker(ctx, db.InsertBlockerParams{
		ID: id, PlanID: nullID(planID), WatchedTaskID: nullID(taskID), Slug: tempSlug(id), Kind: string(plan.BlockerTask),
		CreatedAt: sv.now, UpdatedAt: sv.now,
	}); err != nil {
		return "", err
	}
	sv.changed = true
	return id, nil
}

// insertWait adds a wait.
func (sv *saver) insertWait(ctx context.Context, id, planID, taskID, waitingID, blockerID string) error {
	err := sv.q.InsertBlockerWait(ctx, db.InsertBlockerWaitParams{
		ID: id, PlanID: planID, TaskID: nullID(taskID), WaitingBlockerID: nullID(waitingID), BlockerID: blockerID,
		CreatedAt: sv.now, UpdatedAt: sv.now,
	})
	sv.changed = sv.changed || err == nil
	return err
}

// deleteDocBlocker deletes what a stored document blocker is: a question or an action, or a task's wait. A blocker
// that nothing waits on any more goes at the end of the save (DeleteUnwaitedBlockers).
func (sv *saver) deleteDocBlocker(ctx context.Context, b docBlocker) error {
	var err error
	if b.waitID != "" {
		err = sv.q.DeleteBlockerWait(ctx, b.waitID)
	} else {
		err = sv.q.DeleteBlocker(ctx, b.blockerID)
	}
	sv.changed = sv.changed || err == nil
	return err
}

// docSlugs sets the slug of each document blocker that isn't a question or an action, and of each section's note, as
// DeriveSlugs makes it. Those are rows of blocker_waits, and a column of the plan's row, which have none. d's display refs must be filled.
func docSlugs(d *plan.Document) {
	c := *d
	c.Notes, c.Blockers, c.Links = slices.Clone(d.Notes), slices.Clone(d.Blockers), slices.Clone(d.Links)
	c.DeriveSlugs()
	for i := range d.Blockers {
		if !d.Blockers[i].Kind.OnUser() {
			d.Blockers[i].Slug = c.Blockers[i].Slug
		}
	}
	for i := range d.Notes { // a section's note has no row to keep a slug in
		if k := d.Notes[i].Kind; k == plan.NoteBackground || k == plan.NoteInstructions {
			d.Notes[i].Slug = c.Notes[i].Slug
		}
	}
}

// blockerSlugs sets the slug of each of a plan's task and external blockers: task_1.3, or task_<plan>:1.3 for another
// plan's task; an external one takes the slug of the document row with its ID, and keeps its own otherwise. own maps
// the plan's task IDs to their slugs, and doc is the plan's document as stored.
func (sv *saver) blockerSlugs(ctx context.Context, planID string, own map[string]string, doc plan.Document) error {
	blockers, err := sv.q.ListBlockersByPlan(ctx, planID)
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	want := map[string]string{}
	docSlug := map[string]string{}
	for _, b := range doc.Blockers {
		docSlug[b.ID] = b.Slug
	}
	for _, b := range blockers {
		if onUser(b.Kind) {
			taken[b.Slug] = true
		}
	}
	for _, b := range blockers {
		var base string
		switch {
		case onUser(b.Kind):
			continue
		case b.WatchedTaskID.Valid:
			ref, ok := own[b.WatchedTaskID.String]
			if !ok {
				if ref, err = taskRef(ctx, sv.q, b.WatchedTaskID.String); err != nil {
					return err
				}
			}
			base = "task_" + ref
		case docSlug[b.ID] != "":
			base = docSlug[b.ID]
		case !strings.HasPrefix(b.Slug, "\x00"):
			base = b.Slug
		default:
			base = "external_" + b.ID
		}
		slug := base
		for n := 2; taken[slug]; n++ {
			slug = base + "_" + strconv.Itoa(n)
		}
		taken[slug] = true
		if slug != b.Slug {
			want[b.ID] = slug
		}
	}
	for id := range want {
		if err := sv.q.SetBlockerSlug(ctx, db.SetBlockerSlugParams{Slug: tempSlug(id), ID: id}); err != nil {
			return err
		}
	}
	for id, slug := range want {
		if err := sv.q.SetBlockerSlug(ctx, db.SetBlockerSlugParams{Slug: slug, ID: id}); err != nil {
			return err
		}
	}
	if len(want) > 0 {
		sv.changed = true
	}
	return nil
}

// storedSlugs returns the slug of each of the plan's stored document blockers, by ID, as its stored document has
// them: none when the plan isn't stored yet.
func (sv *saver) storedSlugs(ctx context.Context, planID string) (map[string]string, error) {
	p, err := sv.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]string{}, nil
	}
	d, err := loadRow(ctx, sv.q, p, err)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(d.Blockers))
	for _, b := range d.Blockers {
		out[b.ID] = b.Slug
	}
	return out, nil
}
