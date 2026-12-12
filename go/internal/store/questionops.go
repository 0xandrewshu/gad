package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"
)

// Changes for questions: a change set or a request's proposal can drop a
// question or an action, replace it with a new one, or have it stop holding up a task. Each lets go of something the
// user may have written on, so each needs their consent, checked here whoever makes the change: a request is carried
// out as actor gad, which every other guard takes for the user (forUser), so these can't rely on those.

// questionOps are the ops on a plan's questions and actions. Like new_plan and move_task, each is saved at once, before
// the plans are loaded for the rest of the changes, so that a task a dropped question held can then be skipped.
var questionOps = []string{"drop_question", "replace_question", "free_task"}

// questions makes the question ops of changes, in order, after checking the consent for all of them first: dropping
// the question that carries the user's note doesn't take away the consent the note gave for the others it names.
func (c *carry) questions(changes []Proposed) error {
	type op struct {
		i    int
		p    Proposed
		doc  *plan.Document
		b    plan.Blocker
		task *plan.Task // free_task's
	}
	var ops []op
	for i, p := range changes {
		if !slices.Contains(questionOps, p.Op) {
			continue
		}
		d, b, err := c.question(p.Question)
		if err != nil {
			return fmt.Errorf("change %d (%s): %w", i+1, p.Op, err)
		}
		o := op{i: i, p: p, doc: d, b: b}
		if p.Op == "free_task" {
			if _, o.task, err = c.task(p.Task, true); err != nil {
				return fmt.Errorf("change %d (%s): %w", i+1, p.Op, err)
			}
		}
		// Applying drafts is the user's own yes to each of them (Apply on the page, or gad requests apply).
		if !c.r.Drafted() {
			if err := c.t.consents(c.ctx, d.Plan.ID, b, c.r); err != nil {
				return fmt.Errorf("change %d (%s): %w", i+1, p.Op, err)
			}
		}
		ops = append(ops, o)
	}
	for _, o := range ops {
		c.t.AllowBlockerChange(o.b.ID)
	}
	for _, o := range ops {
		step, err := c.question1(o.p, o.doc, o.b, o.task)
		if err != nil {
			return fmt.Errorf("change %d (%s): %w", o.i+1, o.p.Op, err)
		}
		if o.p.Why != "" {
			step += ". Why: " + o.p.Why
		}
		c.steps = append(c.steps, step)
	}
	// The plans are loaded again for the rest, as they are now.
	for _, slug := range slices.Clone(c.order) {
		delete(c.docs, slug)
	}
	c.order = nil
	return nil
}

// question finds an open question or action given as <plan>:<number>, in a plan the changes are about.
func (c *carry) question(ref string) (*plan.Document, plan.Blocker, error) {
	slug, number, ok := strings.Cut(ref, ":")
	if !ok {
		return nil, plan.Blocker{}, fmt.Errorf("question %q: want <plan>:<number>, such as my-plan:B3", ref)
	}
	d, err := c.doc(slug, true)
	if err != nil {
		return nil, plan.Blocker{}, err
	}
	i := slices.IndexFunc(d.Blockers, func(b plan.Blocker) bool { return b.Slug == number && b.Kind.OnUser() })
	if i < 0 {
		return nil, plan.Blocker{}, fmt.Errorf("plan %s has no question or action %s", slug, number)
	}
	b := d.Blockers[i]
	if b.ResolvedAt != nil {
		return nil, plan.Blocker{}, fmt.Errorf("%s is closed already", ref)
	}
	return d, b, nil
}

// question1 makes one question op, saved at once, and says what it did.
func (c *carry) question1(p Proposed, loaded *plan.Document, b plan.Blocker, task *plan.Task) (string, error) {
	ref := loaded.Plan.Slug + ":" + b.Slug
	d, err := c.t.LoadByID(c.ctx, loaded.Plan.ID) // as the ops before this one left it
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(d.Blockers, func(o plan.Blocker) bool { return o.ID == b.ID })
	if i < 0 || d.Blockers[i].ResolvedAt != nil {
		return "", fmt.Errorf("%s was closed by an earlier change", ref)
	}
	switch p.Op {
	case "drop_question":
		why := strings.Join(strings.Fields(p.Why), " ")
		if why == "" {
			return "", errors.New("say why nobody needs it anymore, in why")
		}
		now, outcome := c.t.Now(), plan.MarkDropped+" "+why
		d.Blockers[i].Outcome, d.Blockers[i].ResolvedAt = &outcome, &now
		if _, err := c.t.SaveByID(c.ctx, d); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s %s: dropped", ref, b.Title), nil
	case "replace_question":
		title := strings.TrimSpace(p.Title)
		if title == "" || strings.TrimSpace(p.Why) == "" {
			return "", errors.New("a question that replaces another needs a title, and why")
		}
		kind := b.Kind
		if p.Kind != "" {
			if kind = plan.BlockerKind(p.Kind); !kind.OnUser() {
				return "", fmt.Errorf("kind %q: want user_question or user_action", p.Kind)
			}
		}
		next := plan.Blocker{ID: c.t.newID(), PlanID: d.Plan.ID, Title: title, Kind: kind}
		if body := strings.TrimSpace(p.Body); body != "" {
			next.Body = &body
		}
		d.Blockers = append(d.Blockers, next)
		saved, err := c.t.SaveByID(c.ctx, d)
		if err != nil {
			return "", err
		}
		j := slices.IndexFunc(saved.Doc.Blockers, func(o plan.Blocker) bool { return o.ID == next.ID })
		if err := c.t.ReplaceQuestion(c.ctx, d.Plan.ID, b.ID, next.ID, strings.Join(strings.Fields(p.Why), " ")); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s %s: replaced by %s %s", ref, b.Title, saved.Doc.Blockers[j].Slug, title), nil
	case "free_task":
		// The wait is in the plan of what waits (plan.Wait), the task's, which may not be the question's.
		if task.PlanID != d.Plan.ID {
			if d, err = c.t.LoadByID(c.ctx, task.PlanID); err != nil {
				return "", err
			}
		}
		n := len(d.Waits)
		d.Waits = slices.DeleteFunc(d.Waits, func(w plan.Wait) bool {
			return string(w.TaskID) == task.ID && string(w.BlockingBlockerID) == b.ID
		})
		if len(d.Waits) == n {
			return "", fmt.Errorf("%s doesn't hold up %s", ref, p.Task)
		}
		if _, err := c.t.SaveByID(c.ctx, d); err != nil {
			return "", err
		}
		// A 🚫 task left with no blocker at all isn't unblocked by the save (blocked.go), so this does it.
		if err := c.t.unblockIfFree(c.ctx, task.ID); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s %s no longer holds up %s", ref, b.Title, p.Task), nil
	}
	return "", fmt.Errorf("unknown op %q", p.Op)
}

// consents reports whether the user allows letting go of the open question or action b of a plan, with an error that
// says why not. It's mayLetGo without counting actor gad as the user: nobody has written on it, or the user's own
// note asks for it ("Request changes:" or "Other:" on it, or an "Other:" note on another blocker of the plan that names it).
func (t *Tx) consents(ctx context.Context, planID string, b plan.Blocker, r Request) error {
	if t.allowed[b.ID] { // ConsentFirst checked it, before the note that gave it went
		return nil
	}
	stored := ""
	if b.Outcome != nil {
		stored = *b.Outcome
	}
	ok, err := t.userLetsGo(ctx, planID, b.ID, stored)
	if err != nil || ok {
		return err
	}
	if r.ID != "" {
		if ok, err := t.namedByRequest(ctx, r, planID, b.Slug); err != nil || ok {
			return err
		}
	}
	return fmt.Errorf("%s: the user has replied or commented on it, and no note of theirs asks for this: ask them in its thread", b.Slug)
}

// skipConsents checks that the user lets go of each open question and action that holds up task id, which skipping it
// does, for a request carried out on its own: that's actor gad, which the save's own guard (mayLetGo) takes for the
// user. Applying a draft is the user's own yes, and an agent's change set meets that guard as itself.
func (c *carry) skipConsents(id string) error {
	bs, err := c.t.q.ListBlockersByTask(c.ctx, id)
	if err != nil {
		return err
	}
	for _, b := range bs {
		if b.ResolvedAt.Valid || !plan.BlockerKind(b.Kind).OnUser() {
			continue
		}
		pb := plan.Blocker{ID: b.ID, Slug: b.Slug}
		if b.Outcome.Valid {
			pb.Outcome = &b.Outcome.String
		}
		if err := c.t.consents(c.ctx, b.PlanID.String, pb, c.r); err != nil {
			return err
		}
	}
	return nil
}

// ConsentFirst checks the user's consent for the question ops of changes on plan d's open questions, with d as it is
// now, and lets this transaction make them: for a save that takes away the note that gives the consent before it makes
// the changes (an Other run that keeps its question open). What it can't find is left for the change set to refuse.
func (t *Tx) ConsentFirst(ctx context.Context, d plan.Document, changes []Proposed) error {
	for i, p := range changes {
		if !slices.Contains(questionOps, p.Op) {
			continue
		}
		slug, number, _ := strings.Cut(p.Question, ":")
		j := slices.IndexFunc(d.Blockers, func(b plan.Blocker) bool { return b.Slug == number && b.Kind.OnUser() && b.ResolvedAt == nil })
		if slug != d.Plan.Slug || j < 0 {
			continue
		}
		if err := t.consents(ctx, d.Plan.ID, d.Blockers[j], Request{}); err != nil {
			return fmt.Errorf("change %d (%s): %w", i+1, p.Op, err)
		}
		t.AllowBlockerChange(d.Blockers[j].ID)
	}
	return nil
}

// userLetsGo is what mayLetGo checks for anyone but the user.
func (t *Tx) userLetsGo(ctx context.Context, planID, id, stored string) (bool, error) {
	cs, err := t.Comments(ctx, planID)
	if err != nil {
		return false, err
	}
	// "Request changes:" asks for a new question, and "Other:" for whatever it says, but only when it's the user who
	// said it: an agent can write the same words as an outcome.
	if strings.HasPrefix(stored, plan.MarkChanges) || plan.IsOther(stored) {
		sent := true
		if plan.IsOther(stored) { // as for the questions it names (namedByOther)
			b, err := t.q.GetBlockerByID(ctx, id)
			if err != nil {
				return false, err
			}
			sent = b.Status == StatusReview
		}
		if sent && slices.ContainsFunc(cs, func(c plan.Comment) bool { return string(c.BlockerID) == id && c.Body == stored && Theirs(c) }) {
			return true, nil
		}
	} else if stored == "" && !slices.ContainsFunc(cs, func(c plan.Comment) bool {
		return string(c.BlockerID) == id && (c.Kind == plan.CommentAnswer || c.Kind == plan.CommentSendBack || Theirs(c))
	}) {
		return true, nil
	}
	return t.namedByOther(ctx, id, cs)
}

// namedByOther reports whether an "Other:" note of the user's that's still waiting (its blocker's outcome is that
// note) names the blocker id by its number: the note covers every question it names. cs are the plan's comments.
func (t *Tx) namedByOther(ctx context.Context, id string, cs []plan.Comment) (bool, error) {
	target, err := t.q.GetBlockerByID(ctx, id)
	if err != nil {
		return false, err
	}
	p, err := t.q.GetPlanByID(ctx, target.PlanID.String)
	if err != nil {
		return false, err
	}
	// B3 alone, or as <this plan>:B3: a number another plan qualifies (other-plan:B3) isn't this one.
	names := regexp.MustCompile(`(^|[^A-Za-z0-9_.:-])(` + regexp.QuoteMeta(p.Slug) + `:)?` + regexp.QuoteMeta(target.Slug) + `($|[^A-Za-z0-9_])`)
	for _, c := range cs {
		if c.Kind != plan.CommentSendBack || !plan.IsOther(c.Body) || !Theirs(c) || c.BlockerID == "" || !names.MatchString(c.Body) {
			continue
		}
		carrier, err := t.q.GetBlockerByID(ctx, string(c.BlockerID))
		if err != nil {
			return false, err
		}
		// Only a note that was sent: saved and not submitted yet (ready), or given back by an undo, it waits for the user.
		if !carrier.ResolvedAt.Valid && carrier.Status == StatusReview && carrier.Outcome.Valid && carrier.Outcome.String == c.Body {
			return true, nil
		}
	}
	return false, nil
}

// namedByRequest reports whether an "Other:" note of the user's on one of request r's blockers names question slug of
// plan planID: as <plan>:<slug>, or as <slug> alone when the request is about that plan only. The note counts while it's
// the user's last word on its blocker, also once the check that took it up closed the blocker.
func (t *Tx) namedByRequest(ctx context.Context, r Request, planID, slug string) (bool, error) {
	var mine []RequestPlan
	for _, p := range r.Plans {
		if p.Role != "removed" {
			mine = append(mine, p)
		}
	}
	i := slices.IndexFunc(mine, func(p RequestPlan) bool { return p.PlanID == planID })
	if i < 0 {
		return false, nil
	}
	p, err := t.q.GetPlanByID(ctx, planID)
	if err != nil {
		return false, err
	}
	plans := regexp.QuoteMeta(mine[i].PlanSlug) + "|" + regexp.QuoteMeta(p.Slug) // named as it was then, or is now
	name := "(" + plans + "):" + regexp.QuoteMeta(slug)
	if len(mine) == 1 {
		name = "((" + plans + "):)?" + regexp.QuoteMeta(slug)
	}
	names := regexp.MustCompile(`(^|[^A-Za-z0-9_.:-])` + name + `($|[^A-Za-z0-9_])`)
	bs, err := t.RequestBlockers(ctx, r.ID)
	if err != nil {
		return false, err
	}
	for _, b := range bs {
		if b.Status == StatusDropped {
			continue
		}
		for j := len(b.Thread) - 1; j >= 0; j-- {
			c := b.Thread[j]
			if !Theirs(c) || c.Kind != plan.CommentSendBack && c.Kind != plan.CommentAnswer {
				continue
			}
			if c.Kind == plan.CommentSendBack && plan.IsOther(c.Body) && names.MatchString(c.Body) {
				return true, nil
			}
			break // only their last word counts
		}
	}
	return false, nil
}

// unblockIfFree moves a 🚫 task with no open blocker left to ⬜ or ⌛, as the save's unblocking does for one that has
// closed blockers.
func (t *Tx) unblockIfFree(ctx context.Context, id string) error {
	tk, err := t.q.GetTaskByID(ctx, id)
	if err != nil || plan.Status(tk.Status) != plan.StatusBlocked {
		return err
	}
	if held, err := t.q.TaskHasOpenBlocker(ctx, id); err != nil || held != 0 {
		return err
	}
	touched := map[string]bool{}
	if err := t.unblockTask(ctx, tk, touched); err != nil {
		return err
	}
	return t.touch(ctx, touched)
}
