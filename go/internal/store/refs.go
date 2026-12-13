package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Blockers and links. They save like the
// plan's other rows: matched by ID, then (unless byID) by slug, which save derives on the
// incoming document first, so a re-import of markdown without ID comments keeps their IDs. Rows
// the document dropped are deleted first, before any task, so the delete triggers don't turn them
// external or orphan only for them to be deleted anyway. Their targets may be in other plans: those are
// checked to exist, and a task blocker may not close a loop through them.

// refRows are the stored blockers and links of the plan being saved, and how the document's
// rows match them.
type refRows struct {
	blockers     map[string]docBlocker
	waits        []docWait
	unshown      []string        // waits the document can't show: a question's wait on something outside gad, which goes
	keptTasks    map[string]bool // the stored tasks this save keeps, for refuseHeld
	links        map[string]db.Link
	blockerMatch matching
	linkMatch    matching
	planID       string
}

func (sv *saver) matchRefs(ctx context.Context, planID string, doc plan.Document) (refRows, error) {
	q := sv.q
	r := refRows{blockers: map[string]docBlocker{}, links: map[string]db.Link{}, planID: planID}
	bs, ws, err := loadDocRows(ctx, q, planID)
	if err != nil {
		return r, err
	}
	// Their slugs, as the stored document has them, for the slug match.
	stored, err := sv.storedSlugs(ctx, planID)
	if err != nil {
		return r, err
	}
	for _, b := range bs {
		if !onUser(b.Kind) {
			b.Slug = stored[b.ID]
		}
		r.blockers[b.ID] = b
	}
	r.waits = ws
	raw, err := q.ListBlockerWaitsByPlan(ctx, planID)
	if err != nil {
		return r, err
	}
	for _, w := range raw {
		if !slices.ContainsFunc(ws, func(d docWait) bool { return d.ID == w.ID }) && w.WaitingBlockerID.Valid {
			r.unshown = append(r.unshown, w.ID)
		}
	}
	ls, err := q.ListLinksByPlan(ctx, planID)
	if err != nil {
		return r, err
	}
	for _, l := range ls {
		r.links[l.ID] = l
	}
	if r.blockerMatch, err = match(ctx, doc.Blockers, r.blockers,
		func(b plan.Blocker) (string, string) { return b.ID, b.Slug },
		func(b docBlocker) string { return b.Slug },
		func(id string) (string, error) { x, err := docBlockerByID(ctx, q, id); return x.PlanID, err },
		"blocker", sv.byID); err != nil {
		return r, err
	}
	if r.linkMatch, err = match(ctx, doc.Links, r.links,
		func(l plan.Link) (string, string) { return l.ID, l.Slug },
		func(l db.Link) string { return l.Slug },
		func(id string) (string, error) { x, err := q.GetLinkByID(ctx, id); return x.PlanID, err },
		"link", sv.byID); err != nil {
		return r, err
	}
	sv.kept += r.blockerMatch.kept + r.linkMatch.kept
	return r, nil
}

// deleteDropped deletes the stored blockers and links the document no longer has.
// keptTasks are the stored tasks that stay. One that waits on an open question or action keeps it: deleting
// that would free the task without an answer.
func (sv *saver) deleteDroppedRefs(ctx context.Context, r refRows, keptTasks map[string]bool) error {
	for id, b := range r.blockers {
		if !r.blockerMatch.claimed[id] {
			if err := sv.keepAsked(b); err != nil {
				return err
			}
			if onUser(b.Kind) && !b.ResolvedAt.Valid {
				if err := sv.refuseHeld(ctx, b, r, keptTasks); err != nil {
					return err
				}
			}
			if err := sv.deleteDocBlocker(ctx, b); err != nil {
				return err
			}
		}
	}
	// Before any task goes: a task blocker on one would turn external (tasks_before_delete).
	if err := sv.q.DeleteUnwaitedBlockers(ctx, r.planID); err != nil {
		return err
	}
	for id := range r.links {
		if !r.linkMatch.claimed[id] {
			if err := sv.q.DeleteLink(ctx, id); err != nil {
				return err
			}
			sv.changed = true
		}
	}
	return nil
}

// taskTarget returns the stored ID and plan of a task a blocker or link points at: a task of
// this document (by its incoming ID), or a stored task in any plan.
func (sv *saver) taskTarget(ctx context.Context, id, planID string, taskID map[string]string) (string, string, error) {
	if sid, ok := taskID[id]; ok {
		return sid, planID, nil
	}
	t, err := sv.q.GetTaskByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", fmt.Errorf("%s is not a stored task", id)
	}
	return t.ID, t.PlanID, err
}

func nullID(id string) sql.NullString { return sql.NullString{String: id, Valid: id != ""} }

// saveBlockers inserts and updates the document's blockers, after its tasks are saved. taskID
// maps incoming task IDs to stored ones.
func (sv *saver) saveBlockers(ctx context.Context, planID string, blockers []plan.Blocker, r refRows, taskID map[string]string) error {
	for _, b := range blockers {
		id := r.blockerMatch.storedID(b.ID)
		var blocking string
		kind, title := b.Kind, b.Title
		switch {
		case b.BlockingTaskID != "":
			sid, _, err := sv.taskTarget(ctx, string(b.BlockingTaskID), planID, taskID)
			if err != nil {
				return fmt.Errorf("blocker %s: blocking_task_id %w", b.Slug, err)
			}
			blocking = sid
		case b.Kind == plan.BlockerTask && b.BlockingTaskRef != nil:
			// From markdown: "plan-b:1.1", found by slugs.
			ps, ts, _ := plan.SplitTaskRef(*b.BlockingTaskRef)
			t, err := sv.q.GetTaskBySlug(ctx, db.GetTaskBySlugParams{PlanSlug: ps, TaskSlug: ts})
			switch {
			case err == nil:
				blocking = t.ID
			case errors.Is(err, sql.ErrNoRows):
				kind, title = plan.BlockerExternal, *b.BlockingTaskRef
				if b.Title != "" {
					title += ": " + b.Title
				}
				sv.warn("blocker %s: waits on %s, which isn't stored; saved as an external blocker", b.Slug, *b.BlockingTaskRef)
			default:
				return err
			}
		}
		st, ok := r.blockers[id]
		if ok && st.Kind != string(kind) && (!onUser(st.Kind) || !kind.OnUser()) {
			// Another kind is another row: a wait, or a blockers row. An open question or action that something
			// else still waits on isn't deleted this way either.
			if err := sv.keepAsked(st); err != nil {
				return err
			}
			if onUser(st.Kind) && !st.ResolvedAt.Valid {
				if err := sv.refuseHeld(ctx, st, r, r.keptTasks); err != nil {
					return err
				}
			}
			if err := sv.deleteDocBlocker(ctx, st); err != nil {
				return err
			}
			if err := sv.freeBlockerID(ctx, id, st, r); err != nil {
				return err
			}
			ok = false
		}
		task := taskID[string(b.TaskID)]
		var err error
		switch kind {
		case plan.BlockerTask:
			err = sv.saveTaskWait(ctx, planID, id, task, blocking, b, st, ok)
		case plan.BlockerExternal:
			err = sv.saveExternal(ctx, planID, id, task, title, b, st, ok)
		default:
			err = sv.saveUserBlocker(ctx, planID, id, title, kind, b, blockers, st, ok)
		}
		if err == nil && b.Priority != "" && (kind != plan.BlockerTask || b.ResolvedAt == nil) {
			err = sv.saveBlockerPriority(ctx, planID, id, blocking, b.Priority, st, ok)
		}
		if err != nil {
			return fmt.Errorf("blocker %s: %w", b.Slug, err)
		}
	}
	// The new waits after every changed one is gone, so that two rows can trade what they wait on.
	for _, w := range sv.pending {
		if err := sv.insertWait(ctx, w.id, planID, w.task, "", w.on); err != nil {
			return fmt.Errorf("blocker %s: %w", w.slug, err)
		}
		sv.noteWrote(w.on, w.task, w.created)
	}
	sv.pending = nil
	return nil
}

// saveBlockerPriority sets the priority of the blocker that a document's row is, once the row is saved: the plan's
// blocker for the task blocking, or the row's own. A row that has the stored priority changes nothing, since another
// that waits on the same task may have the new one. One that waits on another task now brings its priority along, unless
// something waited on that task already, or an earlier row of this save does now.
func (sv *saver) saveBlockerPriority(ctx context.Context, planID, id, blocking string, p plan.Priority, st docBlocker, ok bool) error {
	moved, rowID := ok && st.BlockingTaskID.String != blocking, id
	if ok && !moved && string(p) == st.Priority {
		return nil
	}
	var err error
	if blocking != "" {
		if id, err = sv.watchedBlocker(ctx, planID, blocking); err != nil {
			return err
		}
	} else if ok {
		id = st.blockerID
	}
	row, err := sv.q.GetBlockerByID(ctx, id)
	if err != nil || row.Priority == string(p) {
		return err
	}
	if moved && string(p) == st.Priority {
		if slices.ContainsFunc(sv.pending, func(w pendingWait) bool { return w.on == id && w.id != rowID }) {
			return nil // saveBlockers adds that row's wait later
		}
		if waits, err := sv.q.ListWaitsOnBlocker(ctx, id); err != nil || len(waits) > 0 {
			return err
		}
	}
	sv.changed = true
	return sv.q.SetBlockerPriority(ctx, db.SetBlockerPriorityParams{Priority: string(p), ID: id})
}

// freeBlockerID makes way for a row of another kind under id, the ID of st, a task's wait that's gone now. When the blockers row it waited on has that ID too (an external blocker's, or a task blocker that migration
// 00014 named after its first wait), that row goes; whatever else waits on it moves to a copy under a new ID.
func (sv *saver) freeBlockerID(ctx context.Context, id string, st docBlocker, r refRows) error {
	if st.waitID == "" || st.blockerID != id {
		return nil
	}
	b, err := sv.q.GetBlockerByID(ctx, id)
	if err != nil {
		return err
	}
	waits, err := sv.q.ListWaitsOnBlocker(ctx, id)
	if err != nil {
		return err
	}
	for _, w := range waits {
		if err := sv.q.DeleteBlockerWait(ctx, w.ID); err != nil {
			return err
		}
	}
	if err := sv.q.DeleteBlocker(ctx, id); err != nil {
		return err
	}
	sv.changed = true
	held := slices.ContainsFunc(sv.pending, func(w pendingWait) bool { return w.on == id })
	if len(waits) == 0 && !held {
		return nil
	}
	moved := sv.newID()
	b.ID, b.Slug, b.UpdatedAt = moved, tempSlug(moved), sv.now
	if err := sv.q.InsertBlocker(ctx, db.InsertBlockerParams{
		ID: b.ID, PlanID: b.PlanID, RequestID: b.RequestID, WatchedTaskID: b.WatchedTaskID, Slug: b.Slug, Title: b.Title, Kind: b.Kind,
		Body: b.Body, RelevantFiles: b.RelevantFiles, Outcome: b.Outcome, ResolvedAt: b.ResolvedAt, CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt,
	}); err != nil {
		return err
	}
	if err := sv.q.SetBlockerPriority(ctx, db.SetBlockerPriorityParams{Priority: b.Priority, ID: moved}); err != nil {
		return err
	}
	for _, w := range waits {
		w.BlockerID = moved
		if err := sv.q.InsertBlockerWait(ctx, db.InsertBlockerWaitParams(w)); err != nil {
			return err
		}
	}
	for i := range sv.pending {
		if sv.pending[i].on == id {
			sv.pending[i].on = moved
		}
	}
	for k, x := range r.blockers {
		if x.blockerID == id {
			x.blockerID = moved
			r.blockers[k] = x
		}
	}
	return nil
}

// pendingWait is a task's wait that saveBlockers adds once it has deleted the ones that changed.
type pendingWait struct {
	id, task, on, slug string
	created            bool
}

// noteWrote records, for the status sync, that a task now waits on blocker, or with task "" that the blocker itself
// was made or changed.
func (sv *saver) noteWrote(blocker, task string, created bool) {
	key := blocker
	if task != "" {
		key += "/" + task
	}
	sv.wrote = append(sv.wrote, key)
	if created {
		if sv.newBlockers == nil {
			sv.newBlockers = map[string]bool{}
		}
		sv.newBlockers[key] = true
	}
}

// saveTaskWait saves a document row of kind task: the task's wait, under the row's ID, on the plan's blocker for the
// task it waits on. Resolving one by hand ends it: a wait has no state of its own.
func (sv *saver) saveTaskWait(ctx context.Context, planID, id, task, blocking string, b plan.Blocker, st docBlocker, ok bool) error {
	if b.ResolvedAt != nil {
		if ok {
			return sv.deleteDocBlocker(ctx, st)
		}
		return nil
	}
	on, err := sv.watchedBlocker(ctx, planID, blocking)
	if err != nil {
		return err
	}
	if ok && st.TaskID.String == task && st.blockerID == on {
		return nil
	}
	if ok {
		if err := sv.deleteDocBlocker(ctx, st); err != nil {
			return err
		}
	}
	sv.pending = append(sv.pending, pendingWait{id: id, task: task, on: on, slug: b.Slug, created: !ok})
	return nil
}

// saveExternal saves a document row of kind external: its blocker, and its task's wait on it.
func (sv *saver) saveExternal(ctx context.Context, planID, id, task, title string, b plan.Blocker, st docBlocker, ok bool) error {
	outcome, resolved := nullStr(b.Outcome), nullStr(b.ResolvedAt)
	if ok && sameDay(st.ResolvedAt, resolved) {
		resolved = st.ResolvedAt // markdown carries only the day
	}
	if !ok {
		if err := sv.q.InsertBlocker(ctx, db.InsertBlockerParams{
			ID: id, PlanID: nullID(planID), Slug: tempSlug(id), Title: title, Kind: string(plan.BlockerExternal),
			Outcome: outcome, ResolvedAt: resolved, CreatedAt: sv.now, UpdatedAt: sv.now,
		}); err != nil {
			return err
		}
		if err := sv.insertWait(ctx, plan.OldWaitID(id), planID, task, "", id); err != nil {
			return err
		}
		sv.noteWrote(id, "", true)
		return nil
	}
	if st.Title != title || st.Outcome != outcome || st.ResolvedAt != resolved {
		if err := sv.q.UpdateBlocker(ctx, db.UpdateBlockerParams{
			Title: title, Kind: string(plan.BlockerExternal), Outcome: outcome, ResolvedAt: resolved, UpdatedAt: sv.now, ID: st.blockerID,
		}); err != nil {
			return err
		}
		sv.changed = true
		sv.noteWrote(st.blockerID, "", false)
	}
	if st.TaskID.String != task {
		if err := sv.q.DeleteBlockerWait(ctx, st.waitID); err != nil {
			return err
		}
		sv.pending = append(sv.pending, pendingWait{id: st.waitID, task: task, on: st.blockerID, slug: b.Slug})
	}
	return nil
}

// saveUserBlocker saves a question or an action: its blockers row.
func (sv *saver) saveUserBlocker(ctx context.Context, planID, id, title string, kind plan.BlockerKind, b plan.Blocker, blockers []plan.Blocker, st docBlocker, ok bool) error {
	body, files, outcome, resolved := nullStr(b.Body), nullStr(b.RelevantFiles), nullStr(b.Outcome), nullStr(b.ResolvedAt)
	if ok && sameDay(st.ResolvedAt, resolved) {
		resolved = st.ResolvedAt // markdown carries only the day
	}
	slug := b.Slug
	if slug == "" && !ok {
		var err error
		if slug, err = sv.nextNumber(ctx, planID, blockers); err != nil {
			return err
		}
	}
	if ok && onUser(st.Kind) {
		if sv.tx.rewords != id {
			words, text, err := frozenAs(st, title, kind, b)
			if err != nil {
				return err
			}
			title, body = words, nullStr(text)
		}
		if outcome != st.Outcome && !st.ResolvedAt.Valid {
			if err := sv.tx.keepReply(ctx, planID, id, st.Outcome.String); err != nil {
				return err
			}
		}
		if outcome != st.Outcome && strings.HasPrefix(outcome.String, plan.MarkDropped) {
			may, err := sv.tx.mayLetGo(ctx, planID, id, st.Outcome.String)
			if err != nil {
				return err
			}
			if !may {
				return fmt.Errorf("it can't be dropped: %s", theirsToDecide)
			}
		}
	}
	var err error
	switch {
	case !ok:
		err = sv.q.InsertBlocker(ctx, db.InsertBlockerParams{
			ID: id, PlanID: nullID(planID), Slug: slug, Title: title, Kind: string(kind), Body: body, RelevantFiles: files,
			Outcome: outcome, ResolvedAt: resolved, CreatedAt: sv.now, UpdatedAt: sv.now,
		})
	case st.Title != title || st.Kind != string(kind) || st.Body != body || st.RelevantFiles != files || st.Outcome != outcome || st.ResolvedAt != resolved:
		err = sv.q.UpdateBlocker(ctx, db.UpdateBlockerParams{
			Title: title, Kind: string(kind), Body: body, RelevantFiles: files, Outcome: outcome, ResolvedAt: resolved, UpdatedAt: sv.now, ID: id,
		})
	default:
		return nil
	}
	if err != nil {
		return err
	}
	sv.changed = true
	sv.noteWrote(id, "", !ok)
	return nil
}

// saveLinks inserts and updates the document's links, after its tasks are saved. docPlanID is
// the document's plan ID, which a link to one of the plan's own tasks names; planID is the
// plan's stored ID.
func (sv *saver) saveLinks(ctx context.Context, planID, docPlanID string, links []plan.Link, r refRows, taskID map[string]string) error {
	for _, l := range links {
		id := r.linkMatch.storedID(l.ID)
		row := db.Link{Title: l.Title, Kind: string(l.Kind)}
		if l.FromTaskID != "" {
			row.FromTaskID = nullID(taskID[string(l.FromTaskID)])
		}
		orphan := l.Orphan
		if orphan && l.ToRef != nil {
			// From markdown, a target outside the plan is text: link it when it names a stored
			// plan ("plan-b") or task ("plan-b:2.1").
			pid, tid, err := sv.refTarget(ctx, *l.ToRef)
			if err != nil {
				return err
			}
			self := (pid == planID && tid == "" && l.FromTaskID == "") || (tid != "" && tid == row.FromTaskID.String)
			if pid != "" && !self {
				orphan = false
				row.ToPlanID, row.ToTaskID = nullID(pid), nullID(tid)
			}
		}
		if orphan {
			row.Orphan, row.ToRef = 1, nullStr(l.ToRef)
		} else if !row.ToPlanID.Valid { // a stored target in the document (not one linked from its text above)
			// to_ref is display only for a stored target; the row has none.
			toPlan := string(l.ToPlanID)
			if toPlan == docPlanID {
				toPlan = planID
			}
			if l.ToTaskID != "" {
				sid, pid, err := sv.taskTarget(ctx, string(l.ToTaskID), planID, taskID)
				if err != nil {
					return fmt.Errorf("link %s: to_task_id %w", l.Slug, err)
				}
				if pid != toPlan {
					return fmt.Errorf("link %s: to_plan_id %s is not the plan of to_task_id %s (%s)", l.Slug, l.ToPlanID, l.ToTaskID, pid)
				}
				row.ToTaskID = nullID(sid)
			} else if toPlan != planID {
				if _, err := sv.q.GetPlanByID(ctx, toPlan); errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("link %s: to_plan_id %s is not a stored plan", l.Slug, toPlan)
				} else if err != nil {
					return err
				}
			}
			row.ToPlanID = nullID(toPlan)
		}
		st, ok := r.links[id]
		var err error
		switch {
		case !ok:
			err = sv.q.InsertLink(ctx, db.InsertLinkParams{
				ID: id, PlanID: planID, FromTaskID: row.FromTaskID, ToPlanID: row.ToPlanID, ToTaskID: row.ToTaskID,
				Slug: tempSlug(id), Title: row.Title, Kind: row.Kind, Orphan: row.Orphan,
				ToRef: row.ToRef, CreatedAt: sv.now, UpdatedAt: sv.now,
			})
		case st.FromTaskID != row.FromTaskID || st.ToPlanID != row.ToPlanID || st.ToTaskID != row.ToTaskID ||
			st.Title != row.Title || st.Kind != row.Kind || st.Orphan != row.Orphan || st.ToRef != row.ToRef:
			err = sv.q.UpdateLink(ctx, db.UpdateLinkParams{
				FromTaskID: row.FromTaskID, ToPlanID: row.ToPlanID, ToTaskID: row.ToTaskID, Title: row.Title,
				Kind: row.Kind, Orphan: row.Orphan, ToRef: row.ToRef, UpdatedAt: sv.now, ID: id,
			})
		default:
			continue
		}
		if err != nil {
			return fmt.Errorf("link %s: %w", l.Slug, err)
		}
		sv.changed = true
	}
	return nil
}

// taskRef names a stored task "<plan-slug><sep><task-slug>".
func taskRef(ctx context.Context, q *db.Queries, id string) (string, error) {
	t, err := q.GetTaskByID(ctx, id)
	if err != nil {
		return "", err
	}
	p, err := q.GetPlanByID(ctx, t.PlanID)
	if err != nil {
		return "", err
	}
	return plan.TaskRef(p.Slug, t.Slug), nil
}

// buildRefs converts blockers, waits and links rows to the document's, oldest first.
func buildRefs(d *plan.Document, blockers []db.Blocker, waits []db.BlockerWait, links []db.Link) {
	slices.SortFunc(links, func(a, b db.Link) int {
		return cmp.Or(strings.Compare(a.CreatedAt, b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	slices.SortFunc(waits, func(a, b db.BlockerWait) int {
		return cmp.Or(strings.Compare(a.CreatedAt, b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	bs, ws := docRows(blockers, waits)
	d.Blockers = make([]plan.Blocker, 0, len(bs))
	for _, b := range bs {
		d.Blockers = append(d.Blockers, plan.Blocker{
			ID: b.ID, PlanID: b.PlanID, TaskID: plan.NullID(b.TaskID.String), BlockingTaskID: plan.NullID(b.BlockingTaskID.String),
			Slug: b.Slug, Title: b.Title, Kind: plan.BlockerKind(b.Kind), Body: strPtr(b.Body), RelevantFiles: strPtr(b.RelevantFiles),
			Outcome: strPtr(b.Outcome), ResolvedAt: strPtr(b.ResolvedAt), Priority: plan.Priority(b.Priority),
		})
	}
	d.Waits = make([]plan.Wait, 0, len(ws))
	for _, w := range ws {
		d.Waits = append(d.Waits, plan.Wait{
			ID: w.ID, PlanID: w.PlanID, TaskID: plan.NullID(w.TaskID.String), BlockerID: plan.NullID(w.BlockerID.String),
			BlockingTaskID: plan.NullID(w.BlockingTaskID.String), BlockingBlockerID: plan.NullID(w.BlockingBlockerID.String),
		})
	}
	d.Links = make([]plan.Link, 0, len(links))
	for _, l := range links {
		d.Links = append(d.Links, plan.Link{
			ID: l.ID, PlanID: l.PlanID, FromTaskID: plan.NullID(l.FromTaskID.String),
			ToPlanID: plan.NullID(l.ToPlanID.String), ToTaskID: plan.NullID(l.ToTaskID.String), Slug: l.Slug,
			Title: l.Title, Kind: plan.LinkKind(l.Kind), Orphan: l.Orphan != 0, ToRef: strPtr(l.ToRef),
		})
	}
}

// fillRefs sets the read-only display refs of targets in other plans, so the document renders
// without the database: blocking_task_ref "<plan-slug>:<task-slug>" with
// blocking_task_status, the task's status, and a stored link's
// to_ref "<plan-slug>" or "<plan-slug>:<task-slug>". A target that no longer exists (in a
// plan rebuilt from history) is left without one.
func fillRefs(ctx context.Context, q *db.Queries, d *plan.Document) error {
	ref := func(taskID string) (*string, error) {
		s, err := taskRef(ctx, q, taskID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return &s, err
	}
	own := map[string]bool{}
	for _, t := range d.Tasks {
		own[t.ID] = true
	}
	for i := range d.Blockers {
		b := &d.Blockers[i]
		if b.BlockingTaskID == "" || own[string(b.BlockingTaskID)] {
			continue
		}
		r, err := ref(string(b.BlockingTaskID))
		if err != nil {
			return err
		}
		b.BlockingTaskRef = r
		if r != nil {
			t, err := q.GetTaskByID(ctx, string(b.BlockingTaskID))
			if err != nil {
				return err
			}
			st := plan.Status(t.Status)
			b.BlockingTaskStatus = &st
		}
	}
	if err := fillWaits(ctx, q, d); err != nil {
		return err
	}
	for i := range d.Links {
		l := &d.Links[i]
		if l.Orphan || string(l.ToPlanID) == d.Plan.ID {
			continue
		}
		if l.ToTaskID != "" {
			r, err := ref(string(l.ToTaskID))
			if err != nil {
				return err
			}
			l.ToRef = r
			continue
		}
		p, err := q.GetPlanByID(ctx, string(l.ToPlanID))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		l.ToRef = &p.Slug
	}
	return nil
}

// fillTargetRefs is fillRefs for an incoming document: a target fillRefs can't find (not stored
// yet, or gone) keeps the ref the document gave it.
func fillTargetRefs(ctx context.Context, q *db.Queries, d *plan.Document) error {
	bRefs := make([]*string, len(d.Blockers))
	for i, b := range d.Blockers {
		bRefs[i] = b.BlockingTaskRef
	}
	lRefs := make([]*string, len(d.Links))
	for i, l := range d.Links {
		lRefs[i] = l.ToRef
	}
	if err := fillRefs(ctx, q, d); err != nil {
		return err
	}
	for i := range d.Blockers {
		if d.Blockers[i].BlockingTaskRef == nil {
			d.Blockers[i].BlockingTaskRef = bRefs[i]
		}
	}
	for i := range d.Links {
		if d.Links[i].ToRef == nil {
			d.Links[i].ToRef = lRefs[i]
		}
	}
	return nil
}

// sameDay reports that in is a markdown resolved_at (a day, at 00:00:00Z) on the day of stored.
func sameDay(stored, in sql.NullString) bool {
	return stored.Valid && in.Valid && strings.HasSuffix(in.String, "T00:00:00Z") &&
		len(stored.String) >= 10 && stored.String[:10] == in.String[:10]
}

var refTargetRe = regexp.MustCompile(`^(\S+)(?:\s+(?:Task\s+)?(\S+))?$`)

// splitRefTarget splits a link's text into ["", plan, task] (task "" for a plan), or nil.
func splitRefTarget(ref string) []string {
	ref = strings.TrimSpace(ref)
	if p, t, ok := plan.SplitTaskRef(ref); ok {
		return []string{ref, p, t}
	}
	return refTargetRe.FindStringSubmatch(ref)
}

// refTarget finds the stored plan, and task, that a link's text names: "plan-b" or "plan-b:2.1",
// where the plan may also be a path ("plans/plan-b.md", "`plan-b`"). Orphan text stored before
// the colon form names a task as "plan-b 2.1" or "plan-b Task 2.1", which it reads too. It
// returns "" when there's none.
func (sv *saver) refTarget(ctx context.Context, ref string) (planID, taskID string, err error) {
	m := splitRefTarget(ref)
	if m == nil {
		return "", "", nil
	}
	m[1] = refSlug(m[1])
	if m[2] != "" {
		t, err := sv.q.GetTaskBySlug(ctx, db.GetTaskBySlugParams{PlanSlug: m[1], TaskSlug: m[2]})
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", nil
		}
		return t.PlanID, t.ID, err
	}
	p, err := sv.q.GetPlanBySlug(ctx, m[1])
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return p.ID, "", err
}

// refSlug is the plan slug a link's text names: the last element of a path, without backticks
// and ".md" ("`../archive/plans/x.md`" → "x").
func refSlug(s string) string { return strings.TrimSuffix(path.Base(strings.Trim(s, "`")), ".md") }

// keepAsked refuses to delete a question or an action, which only the user may.
func (sv *saver) keepAsked(b docBlocker) error {
	if !onUser(b.Kind) || sv.tx.ForUser() {
		return nil
	}
	return fmt.Errorf("blocker %s can't be deleted: it was asked of the user. Close it with the outcome \"Dropped: why\", or replace it", b.Slug)
}
