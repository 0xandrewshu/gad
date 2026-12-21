package ops

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// NextInput names the plan whose next task `gad tasks next <plan>` picks.
type NextInput struct {
	PlanID string
}

// Next returns the task to work on next in a plan, under its rule (the plan template's "How to
// pick the next task"): the first ⌛ task, else the first ⬜ by priority, in Task List order. A
// question that the user sent back comes before a ⬜ task. It passes over ⏸️ and 🚫 tasks, any task
// with an open blocker, and what another session started and hasn't finished, and lists them.
// A paused plan is refused. It's a write: it first brings 🚫 statuses up to date in every plan, which the store reports.
// A blocker satisfied only because its task was ⏩ skipped is warned about.
func Next(ctx context.Context, tx *store.Tx, _ Deps, in NextInput) (plan.NextTask, error) {
	if _, err := tx.Unblock(ctx); err != nil {
		return plan.NextTask{}, err
	}
	doc, err := LoadPlan(ctx, tx, in.PlanID)
	if err != nil {
		return plan.NextTask{}, err
	}
	if err := refusePaused(doc.Plan); err != nil {
		return plan.NextTask{}, err
	}
	return Pick(ctx, tx, doc)
}

// NextAllInput picks the plans `gad tasks next` with no plan covers.
type NextAllInput struct {
	PlanStatus string   // only plans with this status, or "all"
	Repos      []string // only plans of these repos; none for every repo
}

// NextAll is Next for each plan of in.Repos with status in.PlanStatus, in `plans list` order: one
// pick per plan, not one across them, since priority ranks tasks only within a plan
// . A plan with nothing picked and nothing passed over is left out, and so is a paused
// one, whose tasks don't start: a pick there would read as the next work.
func NextAll(ctx context.Context, tx *store.Tx, _ Deps, in NextAllInput) (plan.NextAll, error) {
	var all plan.NextAll
	if _, err := tx.Unblock(ctx); err != nil {
		return all, err
	}
	docs, err := Plans(ctx, tx, nil, in.PlanStatus, in.Repos)
	if err != nil {
		return all, err
	}
	for _, doc := range docs {
		if doc.Plan.Status == plan.PlanPaused {
			continue
		}
		n, err := Pick(ctx, tx, doc)
		if err != nil {
			return all, err
		}
		if n.Task != nil || n.Question != nil || len(n.Skipped) > 0 {
			all.Plans = append(all.Plans, plan.PlanNext{PlanID: doc.Plan.ID, Slug: doc.Plan.Slug, NextTask: n})
		}
	}
	return all, nil
}

// Pick returns the task to work on next in doc, as Next does, without bringing 🚫 statuses up to
// date first.
func Pick(ctx context.Context, tx *store.Tx, doc plan.Document) (plan.NextTask, error) {
	stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
	if err != nil {
		return plan.NextTask{}, err
	}
	blockers, err := StoredBlockers(ctx, tx, doc)
	if err != nil {
		return plan.NextTask{}, err
	}
	openBy := map[string][]plan.StoredBlocker{}
	for _, b := range blockers {
		if b.Open {
			for _, id := range append(slices.Clone(b.Holds), string(b.TaskID)) {
				openBy[id] = append(openBy[id], b)
			}
		}
	}
	if err := openElsewhere(ctx, tx, doc, openBy); err != nil {
		return plan.NextTask{}, err
	}
	if err := flagSkippedBlockers(ctx, tx, doc, blockers); err != nil {
		return plan.NextTask{}, err
	}

	runs, err := tx.UnfinishedRuns(ctx, doc.Plan.ID)
	if err != nil {
		return plan.NextTask{}, err
	}
	others := func(id string) *plan.OthersRun { // another session's start on it, if that isn't finished
		u, ok := runs[id]
		if !ok || !tx.OthersRun(u) {
			return nil
		}
		return &plan.OthersRun{
			Session: u.Session, Directory: u.Directory, Branch: u.Branch, StartedAt: u.StartedAt, LastWriteAt: u.LastWrite,
		}
	}

	var out plan.NextTask
	var pick *plan.Task
	taken := false
	for i := range doc.Tasks {
		t := &doc.Tasks[i]
		if !t.Kind.InTaskList() {
			continue
		}
		switch {
		case t.Status == plan.StatusPaused:
			out.Skipped = append(out.Skipped, plan.SkippedTask{Task: Stored(WithoutFields(*t), stamps), Reason: "paused", Blockers: openBy[t.ID]})
		case t.Status == plan.StatusBlocked || (len(openBy[t.ID]) > 0 && (t.Status == plan.StatusTodo || t.Status == plan.StatusInProgress)):
			if len(openBy[t.ID]) == 0 {
				tx.Warn("%s %s: %s", doc.Plan.Slug, t.Slug, store.InvalidBlockedMsg)
			}
			out.Skipped = append(out.Skipped, plan.SkippedTask{Task: Stored(WithoutFields(*t), stamps), Reason: "blocked", Blockers: openBy[t.ID]})
		case t.Status == plan.StatusInProgress && others(t.ID) != nil:
			taken = true
			out.Skipped = append(out.Skipped, plan.SkippedTask{Task: Stored(WithoutFields(*t), stamps), Reason: "started", Run: others(t.ID)})
		case t.Status == plan.StatusInProgress:
			if pick == nil || pick.Status != plan.StatusInProgress {
				pick = t
			}
		case t.Status == plan.StatusTodo:
			if pick == nil || (pick.Status != plan.StatusInProgress && t.Priority.Rank() < pick.Priority.Rank()) {
				pick = t
			}
		}
	}
	// A reply that's with the agents and that none has started on: a review unblocks tasks, so it comes before a new
	// one. Also one that waits on something: only its answer needs that.
	copied, err := tx.Copied(ctx)
	if err != nil {
		return plan.NextTask{}, err
	}
	toReview := func(b plan.StoredBlocker) bool {
		if !b.Replied() || b.Status != store.StatusReview {
			return false
		}
		if copied.Has(b.ID, b.UpdatedAt) {
			tx.Warn("%s %s: the user's reply was sent in the shared database, which this one is a copy of, and waits for an agent there, so it's passed over", doc.Plan.Slug, b.Slug)
			return false
		}
		u := others(b.ID)
		if u != nil {
			taken = true
			tx.Warn("%s %s: the user's reply is to be dealt with, and another agent started on it at %s, so it's passed over", doc.Plan.Slug, b.Slug, u.StartedAt)
		}
		return u == nil
	}
	if i := slices.IndexFunc(blockers, toReview); i >= 0 && (pick == nil || pick.Status != plan.StatusInProgress) {
		q := blockers[i]
		out.Question = &q
		name := doc.Plan.Slug + ":" + q.Slug
		if !q.SentBack() {
			tx.Warn("%s %s: review the user's answer (its outcome) before the tasks it holds up go on. First say that you start on it: "+
				"gad runs start %s. Then check it against the code and the plan, and close it only if what it was raised for is now met "+
				"(a decision made, or every step of an action done; answering what they asked isn't enough): gad blockers update %s '{\"review\": \"what you checked\"}'. "+
				"If not, ask again: gad blockers update %s '{\"outcome\": null, \"review\": \"what's wrong\", \"updated_at\": \"%s\"}'",
				doc.Plan.Slug, q.Slug, name, name, name, q.UpdatedAt)
			return out, nil
		}
		reply, err := replyPlace(ctx, tx, q.Blocker)
		if err != nil {
			return out, err
		}
		if plan.IsOther(*q.Outcome) {
			tx.Warn("%s", otherSteps(doc.Plan.Slug, q, reply))
			return out, nil
		}
		tx.Warn("%s %s: the user sent this question back, and its outcome says why. Answer what they asked %s. "+
			"Its title and body stay as filed. For \"Request changes:\", make the changes to what it's about; when the question itself "+
			"has to change, replace it (gad blockers create, with replaces and why). For \"Clarify:\", if the question is no longer right, "+
			"ask them in your reply whether to replace it. Unless you replaced it, set its outcome to null, which asks it again. Don't answer it yourself. First say that you "+
			"start on it, so that no other agent does: gad runs start %s",
			doc.Plan.Slug, q.Slug, reply, name)
		return out, nil
	}
	if pick != nil {
		st := Stored(*pick, stamps)
		out.Task = &st
	} else if taken {
		tx.Warn("%s: other agents have started on all that's left to do, and haven't finished. If the last start was over %d minutes ago, ask the user if you should take one over.",
			doc.Plan.Slug, int(store.RunRecent.Minutes()))
	}
	return out, nil
}

// otherSteps is what an agent does with a question or an action that the user sent back with "Other:": what their note
// says, all or nothing, as gad serve's run does, with the changes an
// agent's reply may make (store.TierOf).
func otherSteps(slug string, q plan.StoredBlocker, reply string) string {
	name := slug + ":" + q.Slug
	what := "question"
	if q.Kind == plan.BlockerAction {
		what = "action"
	}
	return fmt.Sprintf("%s %s: the user didn't decide this %s, and its outcome (\"Other:\") says what to do instead. First say "+
		"that you start on it, so that no other agent does: gad runs start %s. Then do what the note says, and only that: tasks' "+
		"statuses and text, new tasks and to-dos, notes, waits and links, and, for this %s or a question or action the note "+
		"names by number, dropping it (outcome \"Dropped: why\"), replacing it (gad blockers create, with replaces and why) or "+
		"freeing a task it holds up (holds). Never delete a plan, a question or an action, answer a question for the user, "+
		"change a question's words, edit comments, or make or cancel requests. It's all or nothing: check every change first, and if any isn't allowed or the "+
		"note is unclear, change nothing, reply %s with what and why, and set its outcome to null (gad blockers update %s "+
		"'{\"outcome\": null, \"updated_at\": \"%s\"}'), which gives it back to them. Otherwise make the changes, say "+
		"what you changed %s, and close it with gad blockers update %s '{\"outcome\": \"Dropped: done as your note asks\", "+
		"\"updated_at\": \"%s\"}', unless the note keeps it open: then set its outcome to null instead, with the same "+
		"updated_at. If you replaced it, gad blockers create closed it already: don't close it again. If gad says it "+
		"changed since, the user wrote a new note while you worked: leave it as it is, and say so %s.",
		slug, q.Slug, what, name, what, reply, name, q.UpdatedAt, reply, name, q.UpdatedAt, reply)
}

// replyPlace says where to answer a question that was sent back: under the comment that holds why, which the page
// makes, or, when it was sent back some other way (gad blockers update, a push), in a comment on the question itself.
func replyPlace(ctx context.Context, tx *store.Tx, q plan.Blocker) (string, error) {
	comments, err := tx.Comments(ctx, q.PlanID)
	if err != nil {
		return "", err
	}
	if c, ok := plan.AnswerComment(comments, q); ok {
		return fmt.Sprintf(`in a reply under the comment they sent it back with: gad comments create '{"parent_id": "%s", "body": "…"}'`, c.ID), nil
	}
	return fmt.Sprintf(`in a comment on the question, since it was sent back with no comment to reply under: `+
		`gad comments create '{"blocker_id": "%s", "body": "…"}'`, q.ID), nil
}

// openElsewhere adds the open questions and actions of other plans that hold up doc's tasks.
func openElsewhere(ctx context.Context, tx *store.Tx, doc plan.Document, openBy map[string][]plan.StoredBlocker) error {
	for _, w := range doc.Waits {
		if w.TaskID == "" || w.BlockingOpen == nil || !*w.BlockingOpen {
			continue
		}
		pid, err := tx.BlockerPlanID(ctx, w.On())
		if err != nil {
			return err
		}
		other, err := LoadPlan(ctx, tx, pid)
		if err != nil {
			return err
		}
		bs, err := StoredBlockers(ctx, tx, other)
		if err != nil {
			return err
		}
		for _, b := range bs {
			if b.ID == w.On() {
				openBy[string(w.TaskID)] = append(openBy[string(w.TaskID)], b)
			}
		}
	}
	return nil
}

// flagSkippedBlockers warns about task blockers that no longer hold their task only because the
// task they wait on was ⏩ skipped: the work it stood for may not have happened.
func flagSkippedBlockers(ctx context.Context, tx *store.Tx, doc plan.Document, blockers []plan.StoredBlocker) error {
	others := map[string]*plan.Document{}
	for _, b := range blockers {
		if b.Kind != plan.BlockerTask || b.ResolvedAt != nil || b.BlockingTaskID == "" {
			continue
		}
		held, ok := findTask(doc, string(b.TaskID))
		if !ok || held.Status == plan.StatusCompleted || held.Status == plan.StatusSkipped {
			continue
		}
		on, ok := findTask(doc, string(b.BlockingTaskID))
		name := ""
		if ok {
			name = on.Slug
		} else {
			pid, err := tx.TaskPlanID(ctx, string(b.BlockingTaskID))
			if err != nil {
				continue
			}
			od, ok := others[pid]
			if !ok {
				d, err := LoadPlan(ctx, tx, pid)
				if err != nil {
					return err
				}
				od, others[pid] = &d, &d
			}
			if on, ok = findTask(*od, string(b.BlockingTaskID)); !ok {
				continue
			}
			name = od.Plan.Slug + " " + on.Slug
		}
		if on.Status == plan.StatusSkipped {
			tx.Warn("%s %s: %s waits on %s, which was skipped (⏩), so it no longer holds %s; check the work it stood for",
				doc.Plan.Slug, held.Slug, b.Slug, strings.TrimSpace(name), held.Slug)
		}
	}
	return nil
}

func findTask(d plan.Document, id string) (plan.Task, bool) {
	for _, t := range d.Tasks {
		if t.ID == id {
			return t, true
		}
	}
	return plan.Task{}, false
}

// WithoutFields returns t without its Task Breakdown fields: next prints them for the task it
// picks, and leaves them out of the tasks it passed over, as tasks list does.
func WithoutFields(t plan.Task) plan.Task {
	t.Design, t.RelevantFiles, t.Unknowns, t.Verification = nil, nil, nil, nil
	return t
}
