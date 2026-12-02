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
	blockers     map[string]db.Blocker
	links        map[string]db.Link
	blockerMatch matching
	linkMatch    matching
}

func (sv *saver) matchRefs(ctx context.Context, planID string, doc plan.Document) (refRows, error) {
	q := sv.q
	r := refRows{blockers: map[string]db.Blocker{}, links: map[string]db.Link{}}
	bs, err := q.ListBlockersByPlan(ctx, planID)
	if err != nil {
		return r, err
	}
	for _, b := range bs {
		r.blockers[b.ID] = b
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
		func(b db.Blocker) string { return b.Slug },
		func(id string) (string, error) { x, err := q.GetBlockerByID(ctx, id); return x.PlanID, err },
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
func (sv *saver) deleteDroppedRefs(ctx context.Context, r refRows) error {
	for id := range r.blockers {
		if !r.blockerMatch.claimed[id] {
			if err := sv.q.DeleteBlocker(ctx, id); err != nil {
				return err
			}
			sv.changed = true
		}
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
		var blocking sql.NullString
		kind, title := b.Kind, b.Title
		switch {
		case b.BlockingTaskID != "":
			sid, _, err := sv.taskTarget(ctx, string(b.BlockingTaskID), planID, taskID)
			if err != nil {
				return fmt.Errorf("blocker %s: blocking_task_id %w", b.Slug, err)
			}
			blocking = nullID(sid)
		case b.Kind == plan.BlockerTask && b.BlockingTaskRef != nil:
			// From markdown: "plan-b:1.1", found by slugs.
			ps, ts, _ := plan.SplitTaskRef(*b.BlockingTaskRef)
			t, err := sv.q.GetTaskBySlug(ctx, db.GetTaskBySlugParams{PlanSlug: ps, TaskSlug: ts})
			switch {
			case err == nil:
				blocking = nullID(t.ID)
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
		row := db.Blocker{
			TaskID: taskID[b.TaskID], BlockingTaskID: blocking, Title: title, Kind: string(kind),
			NotBefore: nullStr(b.NotBefore), Outcome: nullStr(b.Outcome), ClearedAt: nullStr(b.ClearedAt),
		}
		st, ok := r.blockers[id]
		if ok && sameDay(st.ClearedAt, row.ClearedAt) {
			row.ClearedAt = st.ClearedAt // markdown carries only the day
		}
		var err error
		switch {
		case !ok:
			err = sv.q.InsertBlocker(ctx, db.InsertBlockerParams{
				ID: id, PlanID: planID, TaskID: row.TaskID, BlockingTaskID: row.BlockingTaskID,
				Slug: tempSlug(id), Title: row.Title, Kind: row.Kind, NotBefore: row.NotBefore,
				Outcome: row.Outcome, ClearedAt: row.ClearedAt, CreatedAt: sv.now, UpdatedAt: sv.now,
			})
		case st.TaskID != row.TaskID || st.BlockingTaskID != row.BlockingTaskID || st.Title != row.Title ||
			st.Kind != row.Kind || st.NotBefore != row.NotBefore || st.Outcome != row.Outcome || st.ClearedAt != row.ClearedAt:
			err = sv.q.UpdateBlocker(ctx, db.UpdateBlockerParams{
				TaskID: row.TaskID, BlockingTaskID: row.BlockingTaskID, Title: row.Title, Kind: row.Kind,
				NotBefore: row.NotBefore, Outcome: row.Outcome, ClearedAt: row.ClearedAt, UpdatedAt: sv.now, ID: id,
			})
		default:
			continue
		}
		if err != nil {
			return fmt.Errorf("blocker %s: %w", b.Slug, err)
		}
		sv.changed = true
		sv.wrote = append(sv.wrote, id)
		if !ok {
			if sv.newBlockers == nil {
				sv.newBlockers = map[string]bool{}
			}
			sv.newBlockers[id] = true
		}
	}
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

// checkLoops refuses a task blocker of this plan that closes a loop through another plan.
// (Validate already refused loops within the document.) It runs after the blockers are saved,
// so it reads every plan's blockers as they will be. Cleared blockers don't wait, so they're
// skipped, as in Validate.
func (sv *saver) checkLoops(ctx context.Context, planID string) error {
	bs, err := sv.q.ListBlockersByPlan(ctx, planID)
	if err != nil {
		return err
	}
	waitsOn := func(taskID string) ([]string, error) {
		rows, err := sv.q.ListBlockersByTask(ctx, taskID)
		if err != nil {
			return nil, err
		}
		var out []string
		for _, b := range rows {
			if b.Kind == string(plan.BlockerTask) && !b.ClearedAt.Valid && b.BlockingTaskID.Valid {
				out = append(out, b.BlockingTaskID.String)
			}
		}
		return out, nil
	}
	for _, b := range bs {
		if b.Kind != string(plan.BlockerTask) || b.ClearedAt.Valid || !b.BlockingTaskID.Valid {
			continue
		}
		target, err := sv.q.GetTaskByID(ctx, b.BlockingTaskID.String)
		if err != nil {
			return err
		}
		if target.PlanID == planID {
			continue // a loop through this plan alone was caught by Validate
		}
		// Is there a path from the blocking task back to the blocked one?
		seen := map[string]bool{}
		var path []string
		var find func(id string) (bool, error)
		find = func(id string) (bool, error) {
			path = append(path, id)
			if id == b.TaskID {
				return true, nil
			}
			if seen[id] {
				path = path[:len(path)-1]
				return false, nil
			}
			seen[id] = true
			next, err := waitsOn(id)
			if err != nil {
				return false, err
			}
			for _, n := range next {
				if ok, err := find(n); ok || err != nil {
					return ok, err
				}
			}
			path = path[:len(path)-1]
			return false, nil
		}
		found, err := find(target.ID)
		if err != nil {
			return err
		}
		if found {
			names, err := sv.taskNames(ctx, append([]string{b.TaskID}, path...))
			if err != nil {
				return err
			}
			return fmt.Errorf("blocker %s would close a loop: %s", b.Slug, strings.Join(names, " → "))
		}
	}
	return nil
}

// taskNames names tasks "<plan-slug>:<task-slug>", for errors.
func (sv *saver) taskNames(ctx context.Context, ids []string) ([]string, error) {
	out := make([]string, len(ids))
	for i, id := range ids {
		ref, err := taskRef(ctx, sv.q, id)
		if err != nil {
			return nil, err
		}
		out[i] = ref
	}
	return out, nil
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

// buildRefs converts blockers and links rows to the document's, oldest first.
func buildRefs(d *plan.Document, blockers []db.Blocker, links []db.Link) {
	slices.SortFunc(blockers, func(a, b db.Blocker) int {
		return cmp.Or(strings.Compare(a.CreatedAt, b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	slices.SortFunc(links, func(a, b db.Link) int {
		return cmp.Or(strings.Compare(a.CreatedAt, b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	d.Blockers = make([]plan.Blocker, 0, len(blockers))
	for _, b := range blockers {
		d.Blockers = append(d.Blockers, plan.Blocker{
			ID: b.ID, PlanID: b.PlanID, TaskID: b.TaskID, BlockingTaskID: plan.NullID(b.BlockingTaskID.String),
			Slug: b.Slug, Title: b.Title, Kind: plan.BlockerKind(b.Kind), NotBefore: strPtr(b.NotBefore),
			Outcome: strPtr(b.Outcome), ClearedAt: strPtr(b.ClearedAt),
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

// sameDay reports that in is a markdown cleared_at (a day, at 00:00:00Z) on the day of stored.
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
