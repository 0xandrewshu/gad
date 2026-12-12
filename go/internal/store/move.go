package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
)

// MoveTask (gad tasks move, and a request that combines or spins off) copies task id into phase phaseID of another plan (as slug, or the phase's next
// number), skips the original, links the two (render's "Moved to <plan>:<slug>"), carries its
// open blockers to the copy, repoints blockers in any plan that wait on it, adds a Work Log entry
// to both plans, and saves every plan it touched. It returns the original and the copy as stored, and a line for stderr naming the move.
func (tx *Tx) MoveTask(ctx context.Context, newID func() string, id, phaseID, slug string) (string, string, error) {
	if newID == nil {
		newID = tx.newID
	}
	src, i, err := moveSource(ctx, tx, id)
	if err != nil {
		return "", "", err
	}
	t := src.Tasks[i]
	switch {
	case t.Kind.Or() == plan.KindTodo:
		return "", "", fmt.Errorf("%s %s is a Future to-do; only a Task List task moves", src.Plan.Slug, t.Slug)
	case t.Status == plan.StatusCompleted || t.Status == plan.StatusSkipped:
		return "", "", fmt.Errorf("%s %s is %s: only open work moves", src.Plan.Slug, t.Slug, t.Status)
	}
	if !plan.ValidID(phaseID) {
		return "", "", fmt.Errorf("phase_id %q isn't a lowercase UUIDv7 or <plan-slug>:<phase>", phaseID)
	}
	dstID, err := tx.PhasePlanID(ctx, phaseID)
	if errors.Is(err, ErrNotFound) {
		return "", "", fmt.Errorf("phase not found: %s", phaseID)
	}
	if err != nil {
		return "", "", err
	}
	if dstID == src.Plan.ID {
		return "", "", fmt.Errorf("phase %s is in the task's own plan; to move a task within its plan: gad tasks update %s '{\"phase_id\": \"%s\"}'", phaseID, id, phaseID)
	}
	dst, err := tx.LoadByID(ctx, dstID)
	if err != nil {
		return "", "", err
	}
	ph := dst.Phases[findPhase(dst, phaseID)]
	switch {
	case slug == "":
		slug = plan.NextTaskSlug(dst, ph.Slug)
	case !plan.ValidTaskSlug(slug):
		return "", "", fmt.Errorf("slug %q doesn't look like 1.1 or 2B.3", slug)
	case !strings.HasPrefix(slug, ph.Slug+"."):
		return "", "", fmt.Errorf("slug %s isn't in phase %s (want %s.<n>)", slug, ph.Slug, ph.Slug)
	}
	for _, x := range dst.Tasks {
		if x.Slug == slug {
			return "", "", fmt.Errorf("slug %s is taken in %s by task %s", slug, dst.Plan.Slug, x.ID)
		}
	}

	docs := movePlans{ctx: ctx, tx: tx, docs: map[string]*plan.Document{dst.Plan.ID: &dst, src.Plan.ID: &src}, order: []string{dst.Plan.ID, src.Plan.ID}}
	day, to := tx.Now()[:10], fmt.Sprintf("%s:%s", dst.Plan.Slug, slug)

	from := fmt.Sprintf("Moved from %s:%s", src.Plan.Slug, t.Slug)
	cp := plan.Task{
		ID: newID(), PlanID: dst.Plan.ID, PhaseID: plan.NullID(phaseID), Slug: slug, Title: t.Title,
		Kind: t.Kind.Or(), Status: t.Status, Priority: t.Priority, Comments: &from,
		Design: t.Design, RelevantFiles: t.RelevantFiles, Unknowns: t.Unknowns, Verification: t.Verification,
	}
	dst.Tasks = append(dst.Tasks, cp)

	// Notes stay with the original. A Breakdown entry in free text is a note, not the four fields,
	// so the copy arrives without it: say so.
	for _, n := range src.Notes {
		if n.Kind == plan.NoteBreakdown && string(n.TaskID) == id && strings.TrimSpace(n.Body) != "" {
			tx.Warn("%s:%s: its Task Breakdown entry is free text, which stays there (note %s); copy what %s needs", src.Plan.Slug, t.Slug, n.ID, to)
		}
	}

	// The task's open blockers go with it; the original's are resolved, so its ## Blockers rows
	// show no open wait on a ⏩ task.
	carried := 0
	for k := range src.Blockers {
		b := &src.Blockers[k]
		if string(b.TaskID) != id || b.ResolvedAt != nil {
			continue
		}
		priority := b.Priority
		if b.Kind == plan.BlockerTask && (slices.ContainsFunc(dst.Blockers, func(o plan.Blocker) bool { return o.BlockingTaskID == b.BlockingTaskID }) ||
			slices.ContainsFunc(dst.Waits, func(w plan.Wait) bool { return w.BlockingTaskID == b.BlockingTaskID })) {
			priority = "" // a task or a question of the plan waits on that task already, with a priority of its own
		}
		dst.Blockers = append(dst.Blockers, plan.Blocker{
			ID: newID(), PlanID: dst.Plan.ID, TaskID: plan.NullID(cp.ID), BlockingTaskID: b.BlockingTaskID,
			Title: b.Title, Kind: b.Kind, Priority: priority,
		})
		now, outcome := tx.Now(), "moved to "+to
		b.ResolvedAt, b.Outcome = &now, &outcome
		carried++
	}

	// So does its wait on a question or an action that's still open, which stays where it is.
	src.Waits = slices.DeleteFunc(src.Waits, func(w plan.Wait) bool {
		if string(w.TaskID) != id || w.BlockingOpen != nil && !*w.BlockingOpen ||
			slices.ContainsFunc(src.Blockers, func(b plan.Blocker) bool { return b.ID == w.On() && b.ResolvedAt != nil }) {
			return false
		}
		dst.Waits = append(dst.Waits, plan.Wait{ID: plan.WaitID(cp.ID, w.On()), PlanID: dst.Plan.ID, TaskID: plan.NullID(cp.ID), BlockingBlockerID: w.BlockingBlockerID})
		tx.AllowBlockerChange(w.On()) // the copy waits on it instead, so nothing is let go
		carried++
		return true
	})

	// Blockers in any plan that wait on the original wait on the copy instead.
	waiting, err := tx.PlansWaitingOn(ctx, id)
	if err != nil {
		return "", "", err
	}
	repointed, plans := 0, []string{}
	for _, pid := range waiting {
		doc, err := docs.plan(pid)
		if err != nil {
			return "", "", err
		}
		for k := range doc.Blockers {
			if b := &doc.Blockers[k]; string(b.BlockingTaskID) == id && b.ResolvedAt == nil {
				b.BlockingTaskID, b.BlockingTaskRef = plan.NullID(cp.ID), nil
				repointed++
			}
		}
		for k := range doc.Waits {
			if w := &doc.Waits[k]; string(w.BlockingTaskID) == id {
				w.BlockingTaskID, w.BlockingRef, w.BlockingOpen = plan.NullID(cp.ID), nil, nil
				repointed++
			}
		}
		plans = append(plans, doc.Plan.Slug)
	}

	// The link is the "Moved to <plan>:<slug>": render writes it at the front of the original's
	// Brief comments, so the comments themselves stay as they are.
	src.Tasks[i].Status = plan.StatusSkipped
	src.Links = append(src.Links, plan.Link{
		ID: newID(), PlanID: src.Plan.ID, FromTaskID: plan.NullID(id), ToPlanID: plan.NullID(dst.Plan.ID),
		ToTaskID: plan.NullID(cp.ID), Title: "moved", Kind: plan.LinkReplacedBy,
	})

	// One Work Log entry in each plan, naming the other side. The target's isn't keyed to the
	// copy: a task with a Work Log entry returns from 🚫 to ⌛ rather than ⬜, and the copy
	// hasn't been worked on in its new plan.
	what := ""
	if carried+repointed > 0 {
		what = fmt.Sprintf("; open blockers carried: %d, blockers repointed to %s: %d", carried, to, repointed)
	}
	src.Notes = append(src.Notes, plan.Note{
		ID: newID(), PlanID: src.Plan.ID, TaskID: plan.NullID(id), Title: "Task " + t.Slug, Kind: plan.NoteLog,
		Body: fmt.Sprintf("- **%s ⏩ (%s)**: moved to %s with `gad tasks move`%s.", t.Slug, day, to, what),
	})
	src.SortNotes()
	dst.Notes = append(dst.Notes, plan.Note{
		ID: newID(), PlanID: dst.Plan.ID, Kind: plan.NoteLog,
		Body: fmt.Sprintf("- **Moved in (%s)**: %s:%s (%s) is now %s, with `gad tasks move`%s.", day, src.Plan.Slug, t.Slug, t.Title, slug, what),
	})
	dst.SortNotes()

	// The target first, since everything else names the copy; the original's plan last, since
	// once it's ⏩ a blocker still waiting on it would count as satisfied and unblock its task.
	order := []string{dst.Plan.ID}
	for _, pid := range docs.order {
		if pid != dst.Plan.ID && pid != src.Plan.ID {
			order = append(order, pid)
		}
	}
	for _, pid := range append(order, src.Plan.ID) {
		doc := docs.docs[pid]
		if _, err := tx.SaveByID(ctx, *doc); err != nil {
			return "", "", fmt.Errorf("%s: %w", doc.Plan.Slug, err)
		}
	}

	note := fmt.Sprintf("moved %s:%s to %s (%s ⏩, replaced_by link added)", src.Plan.Slug, t.Slug, to, t.Slug)
	if carried > 0 {
		note += "; carried " + countOf(carried, "open blocker")
	}
	if repointed > 0 {
		note += fmt.Sprintf("; repointed %s waiting on it, in %s", countOf(repointed, "blocker"), strings.Join(plans, ", "))
	}
	return cp.ID, note, nil
}

// MoveQuestion moves an open question or action of plan from into plan to: the copy is new there, with a number of its
// own, what waits on it in any plan waits on the copy, and the original is resolved as dropped, moved. A request that
// combines or spins off moves them this way, so that none is left open in a plan it archives.
func (tx *Tx) MoveQuestion(ctx context.Context, from, id, to string) (string, error) {
	docs := movePlans{ctx: ctx, tx: tx, docs: map[string]*plan.Document{}}
	dst, err := docs.plan(to)
	if err != nil {
		return "", err
	}
	src, err := docs.plan(from)
	if err != nil {
		return "", err
	}
	k := slices.IndexFunc(src.Blockers, func(b plan.Blocker) bool { return b.ID == id })
	if k < 0 {
		return "", fmt.Errorf("no question %s in %s", id, src.Plan.Slug)
	}
	b := &src.Blockers[k]
	switch {
	case !b.Kind.OnUser():
		return "", fmt.Errorf("%s:%s isn't a question or an action", src.Plan.Slug, b.Slug)
	case b.ResolvedAt != nil:
		return "", fmt.Errorf("%s:%s is resolved: only open ones move", src.Plan.Slug, b.Slug)
	}
	tx.AllowBlockerChange(id) // it moves as it is, so nothing is let go
	cp := plan.Blocker{
		ID: tx.newID(), PlanID: dst.Plan.ID, Title: b.Title, Kind: b.Kind, Body: b.Body, RelevantFiles: b.RelevantFiles,
		Outcome: b.Outcome, Priority: b.Priority,
	}
	dst.Blockers = append(dst.Blockers, cp)

	// What it waits on goes with it.
	src.Waits = slices.DeleteFunc(src.Waits, func(w plan.Wait) bool {
		if string(w.BlockerID) != id {
			return false
		}
		dst.Waits = append(dst.Waits, plan.Wait{
			ID: plan.WaitID(cp.ID, w.On()), PlanID: dst.Plan.ID, BlockerID: plan.NullID(cp.ID),
			BlockingTaskID: w.BlockingTaskID, BlockingBlockerID: w.BlockingBlockerID,
		})
		return true
	})
	// What waits on it, in any plan, waits on the copy.
	rows, err := tx.q.ListWaitsOnBlocker(ctx, id)
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		doc, err := docs.plan(r.PlanID)
		if err != nil {
			return "", err
		}
		for j := range doc.Waits {
			if w := &doc.Waits[j]; string(w.BlockingBlockerID) == id {
				*w = plan.Wait{ID: plan.WaitID(string(w.TaskID+w.BlockerID), cp.ID), PlanID: w.PlanID, TaskID: w.TaskID, BlockerID: w.BlockerID, BlockingBlockerID: plan.NullID(cp.ID)}
			}
		}
	}
	now, why := tx.Now(), plan.MarkDropped+" moved to "+dst.Plan.Slug
	b.ResolvedAt, b.Outcome = &now, &why
	was := b.Slug

	// The copy's plan first, since the others name it, and the original's last.
	order := []string{dst.Plan.ID}
	for _, pid := range docs.order {
		if pid != dst.Plan.ID && pid != src.Plan.ID {
			order = append(order, pid)
		}
	}
	for _, pid := range append(order, src.Plan.ID) {
		if _, err := tx.SaveByID(ctx, *docs.docs[pid]); err != nil {
			return "", fmt.Errorf("%s: %w", docs.docs[pid].Plan.Slug, err)
		}
	}
	if err := tx.copyThread(ctx, src.Plan.ID, id, cp.ID); err != nil {
		return "", err
	}
	return fmt.Sprintf("moved the question %s:%s %s to %s", src.Plan.Slug, was, cp.Title, dst.Plan.Slug), nil
}

// copyThread writes what was said on question from, of plan planID, on its copy to as well: the copy is as protected
// as the original was (frozen.go).
func (tx *Tx) copyThread(ctx context.Context, planID, from, to string) error {
	cs, err := tx.Comments(ctx, planID)
	if err != nil {
		return err
	}
	ids := map[string]string{}
	for _, c := range cs { // oldest first, so a reply comes after what it replies to
		if string(c.BlockerID) != from {
			continue
		}
		was := c.ID
		c.ID, c.PlanID, c.BlockerID, c.ParentID = "", "", plan.NullID(to), plan.NullID(ids[string(c.ParentID)])
		added, err := tx.AddComment(ctx, c)
		if err != nil {
			return err
		}
		ids[was] = added.ID
	}
	return nil
}

// moveSource loads the plan holding the task with the given ID, and the task's index in it.
func moveSource(ctx context.Context, tx *Tx, id string) (plan.Document, int, error) {
	planID, err := tx.TaskPlanID(ctx, id)
	if err == nil {
		var doc plan.Document
		if doc, err = tx.LoadByID(ctx, planID); err == nil {
			for i, t := range doc.Tasks {
				if t.ID == id {
					return doc, i, nil
				}
			}
			err = ErrNotFound
		}
	}
	if errors.Is(err, ErrNotFound) {
		return plan.Document{}, -1, fmt.Errorf("task not found: %s", id)
	}
	return plan.Document{}, -1, err
}

// findPhase returns the index of the phase with the given ID, or -1.
func findPhase(doc plan.Document, id string) int {
	return slices.IndexFunc(doc.Phases, func(ph plan.Phase) bool { return ph.ID == id })
}

// movePlans loads each plan a move touches once, in the order it was first needed.
type movePlans struct {
	ctx   context.Context
	tx    *Tx
	docs  map[string]*plan.Document
	order []string
}

func (s *movePlans) plan(id string) (*plan.Document, error) {
	if d, ok := s.docs[id]; ok {
		return d, nil
	}
	d, err := s.tx.LoadByID(s.ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("plan not found: %s", id)
	}
	if err != nil {
		return nil, err
	}
	s.docs[id] = &d
	s.order = append(s.order, id)
	return &d, nil
}

// countOf is "1 blocker", "2 blockers".
func countOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
