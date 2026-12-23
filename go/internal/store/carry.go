package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Carrying out a request: gad makes the changes that a check proposed, itself, in one
// transaction. It takes only the kinds of change it knows, and only to the plans the request is about, but for links,
// blockers, and a note in a parent plan. Code and docs aren't edited: the check makes those to-dos.

// ErrPlansChanged is a request whose plans changed after the check looked at them: it's checked again.
var ErrPlansChanged = errors.New("the plans changed since the check")

// CommandCarryOut is the command of the change that carries out a request.
const CommandCarryOut = "requests carry out"

// Proposed is one change that a check proposed (api.checkSchema).
type Proposed struct {
	Op     string `json:"op"`
	Plan   string `json:"plan"`
	Task   string `json:"task"`
	Status string `json:"status"`
	// Priority is a new task's or to-do's (task, todo; medium when left out), or the one task_priority gives a task.
	Priority string `json:"priority,omitempty"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Slug     string `json:"slug"`
	ToPlan   string `json:"to_plan"`
	Kind     string `json:"kind"`
	WaitsOn  string `json:"waits_on"`
	Old      string `json:"old"`
	New      string `json:"new"`
	Why      string `json:"why"`
	// Question is the question or action of drop_question, replace_question and free_task, as <plan>:<number>.
	Question string `json:"question"`
	// Asked quotes the user's own words that ask for this change, in a reply outside a request: with them it's made,
	// without, proposed (SortChanges).
	Asked string `json:"asked"`
	// Answer is the question, as <plan>:<number>, whose answer an edit follows from; then Asked quotes that answer
	// (Corrects).
	Answer string `json:"answer,omitempty"`
	// ReliesOn is what the agent read to write the change, apart from what it changes: <plan>:<number>, or
	// <plan>:<a section's title>. When one of these moved while it worked, the change can't be made (Moved).
	ReliesOn []string `json:"relies_on,omitempty"`
}

// CarryOut makes the changes a request's last check proposed, once it has no open issue, and marks it done. Each change
// says what it did as a step comment, and the history names the request, so undoing it undoes them all. ErrPlansChanged
// when a plan changed since the check: nothing is changed. Any other error leaves nothing changed either.
func (t *Tx) CarryOut(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if r.Status != StatusReview && !r.Drafted() || r.Proposal == nil {
		return r, fmt.Errorf("request %s is %s, with nothing to carry out", r.Slug, r.Status)
	}
	bs, err := t.RequestBlockers(ctx, r.ID)
	if err != nil {
		return r, err
	}
	for _, b := range bs {
		if b.Open() {
			return r, fmt.Errorf("request %s has an open blocker, %s: answer it first", r.Slug, b.Slug)
		}
	}
	versions := map[string]*string{}
	for _, p := range r.Plans {
		if p.Role == "source" {
			versions[p.PlanID] = p.PlanVersion
		}
	}
	var proposal struct {
		Changes []Proposed `json:"changes"`
	}
	c, err := t.newCarry(ctx, r, versions, func(id string) string {
		i := slices.IndexFunc(r.Plans, func(p RequestPlan) bool { return p.PlanID == id })
		return r.Plans[i].PlanSlug
	})
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(r.Proposal, &proposal); err != nil {
		return r, fmt.Errorf("the proposal isn't one gad can read: %w", err)
	}
	if err := c.run(proposal.Changes); err != nil {
		return r, err
	}
	if err := c.save(); err != nil {
		return r, err
	}
	changes := len(c.steps)
	if changes == 0 {
		c.steps = []string{"Nothing to change"}
	}
	for _, s := range c.steps {
		err := t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
			ID: t.newID(), RequestID: nullID(r.ID), Kind: "step", Body: s, Actor: "gad", CreatedAt: t.now, UpdatedAt: t.now,
		})
		if err != nil {
			return r, err
		}
	}
	if err := t.reviewed(ctx, r, "", nil); err != nil { // after its own changes, which are no changes since it
		return r, err
	}
	done := sql.NullString{String: t.now, Valid: true}
	if _, err := t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{Status: StatusDone, Step: nullStr(nonEmpty(doneStep(changes))), FinishedAt: done, UpdatedAt: t.now, ID: r.ID}); err != nil {
		return r, err
	}
	t.request = r.ID
	t.by.Command = CommandCarryOut
	return t.Request(ctx, r.ID)
}

// CommandAgentChanges is the command of the change that MakeChanges records: what an agent's reply asked gad to make.
const CommandAgentChanges = "agent changes"

// ChangeSet is changes to make outside a request (MakeChanges): an agent run's, which gad makes when it saves the reply.
type ChangeSet struct {
	Changes []Proposed
	// Versions are the plans it may change, each with its updated_at when the agent read it. A note may also go in a
	// parent of one of them, as in a request.
	Versions map[string]string
	By       Change // who it's recorded as: the agent, with the run's session, never gad
}

// Made is what MakeChanges did: the change it recorded, which undoing undoes all of it, and a line for each change.
type Made struct {
	ChangeID string // "" when nothing changed
	Steps    []string
}

// MakeChanges makes a change set the way CarryOut makes a request's, and records it as a change of its own, apart from
// what the transaction writes before and after it: undoing that change takes back the set and nothing else. The ops that need a request (new_plan, move_task, undo) are refused.
// ErrPlansChanged when a plan changed since its version: nothing is changed. Any error leaves nothing changed, and the
// caller's transaction must roll back.
func (t *Tx) MakeChanges(ctx context.Context, set ChangeSet) (Made, error) {
	if set.By.Actor == "" || set.By.Actor == "gad" || set.By.Actor == "user" {
		return Made{}, fmt.Errorf("a change set is made as an agent, not as %q", set.By.Actor)
	}
	for i, p := range set.Changes {
		if slices.Contains(requestOnly, p.Op) {
			return Made{}, fmt.Errorf("change %d (%s): only a request does that", i+1, p.Op)
		}
	}
	versions := map[string]*string{}
	for id, v := range set.Versions {
		versions[id] = &v
	}
	c, err := t.newCarry(ctx, Request{}, versions, func(id string) string { return id })
	if err != nil {
		return Made{}, err
	}
	if _, err := t.recordNow(ctx, t.by); err != nil { // what the transaction wrote so far is not the set's
		return Made{}, err
	}
	if err := c.run(set.Changes); err != nil {
		return Made{}, err
	}
	if err := c.save(); err != nil {
		return Made{}, err
	}
	by := set.By
	if by.Command == "" {
		by.Command = CommandAgentChanges
	}
	id, err := t.recordNow(ctx, by)
	if err != nil {
		return Made{}, err
	}
	return Made{ChangeID: id, Steps: c.steps}, nil
}

// recordNow records what the transaction wrote since the last change as a change of its own, made by by, and returns
// its ID ("" when it wrote nothing). What it writes next goes in the next change: the transaction's own at the end.
func (t *Tx) recordNow(ctx context.Context, by Change) (string, error) {
	if t.changeID == "" {
		t.changeID = t.newID()
	}
	id := t.changeID
	if err := t.recordChange(ctx, by, t.newID); err != nil {
		return "", err
	}
	t.changeID, t.request, t.undoes = "", "", nil
	if _, err := t.q.GetChange(ctx, id); errors.Is(err, sql.ErrNoRows) {
		return "", nil // it wrote nothing, or nothing that stayed
	} else if err != nil {
		return "", err
	}
	return id, nil
}

// newCarry starts a carry over the plans in versions, each with the version it was read at: ErrPlansChanged when one
// has changed since. r is the request it's for, or none. name says a plan by its ID, for a plan deleted since.
func (t *Tx) newCarry(ctx context.Context, r Request, versions map[string]*string, name func(id string) string) (*carry, error) {
	about := map[string]bool{}
	for id, v := range versions {
		about[id] = true
		now, err := t.PlanVersion(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("plan %s was deleted since it was asked about", name(id))
		}
		if err != nil {
			return nil, err
		}
		if v == nil || *v != now {
			return nil, ErrPlansChanged
		}
	}
	// A request may write a section in a parent plan of the plans it's about: one its plan came from, in the same repo, as
	// closing or archiving a plan does. An origin link to another repo's plan doesn't let it write there.
	parents := map[string]bool{}
	for id := range about {
		d, err := t.LoadByID(ctx, id)
		if err != nil {
			return nil, err
		}
		child, err := t.q.GetPlanByID(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, l := range d.Links {
			if l.Kind != plan.LinkOrigin || l.FromTaskID != "" || l.ToPlanID == "" || l.ToTaskID != "" {
				continue
			}
			parent, err := t.q.GetPlanByID(ctx, string(l.ToPlanID))
			if err != nil {
				return nil, err
			}
			if parent.Repo == child.Repo {
				parents[parent.ID] = true
			}
		}
	}
	return &carry{t: t, ctx: ctx, r: r, about: about, parents: parents, docs: map[string]*plan.Document{}, status: map[string]plan.PlanStatus{}}, nil
}

// run makes the changes in the loaded plans, in the order CarryOut always has: a spin-off's check, the undo, the plans
// made and the tasks moved into them, the questions a combine moves, then the rest as listed.
func (c *carry) run(changes []Proposed) error {
	r := c.r
	if r.Kind == RequestSpinOff {
		if err := c.spinsOff(changes); err != nil {
			return err
		}
	}
	if r.Kind == RequestUndo { // the undo first, all of it, then what gives the later work its place
		i := slices.IndexFunc(changes, func(p Proposed) bool { return p.Op == "undo" })
		if i < 0 {
			return errors.New("the proposal has no undo")
		}
		steps, err := c.undoNow(changes[i])
		if err != nil {
			return fmt.Errorf("change %d (undo): %w", i+1, err)
		}
		c.steps = append(c.steps, steps...)
	}
	if err := c.questions(changes); err != nil { // saved at once too, before the plans are loaded for the rest
		return err
	}
	for _, op := range []string{"new_plan", "move_task"} { // saved at once, before the plans are loaded for the rest
		for i, p := range changes {
			if p.Op != op {
				continue
			}
			step, err := c.reshape(p)
			if err != nil {
				return fmt.Errorf("change %d (%s): %w", i+1, p.Op, err)
			}
			if p.Why != "" {
				step += ". Why: " + p.Why
			}
			c.steps = append(c.steps, step)
		}
	}
	if r.Kind == RequestCombine && len(c.made) > 0 { // the plans are archived, and an archived plan takes no answers
		steps, err := c.moveAsks()
		if err != nil {
			return err
		}
		c.steps = append(c.steps, steps...)
	}
	for i, p := range changes {
		if p.Op == "new_plan" || p.Op == "move_task" || slices.Contains(questionOps, p.Op) {
			continue
		}
		if p.Op == "undo" {
			if r.Kind != RequestUndo {
				return fmt.Errorf("change %d (undo): only a request to undo undoes", i+1)
			}
			continue
		}
		step, err := c.make(p)
		if err != nil {
			return fmt.Errorf("change %d (%s): %w", i+1, p.Op, err)
		}
		if p.Why != "" {
			step += ". Why: " + p.Why
		}
		c.steps = append(c.steps, step)
	}
	return c.reopenBlocked()
}

// save saves the plans the changes loaded, then the statuses they set.
func (c *carry) save() error {
	for _, slug := range c.order {
		if _, err := c.t.Save(c.ctx, *c.docs[slug]); err != nil {
			return fmt.Errorf("saving %s: %w", slug, err)
		}
	}
	for _, a := range c.texts { // once the artifacts are rows
		if err := c.t.SetArtifactText(c.ctx, a.id, a.text); err != nil {
			return err
		}
	}
	for _, slug := range c.order {
		if s, ok := c.status[c.docs[slug].Plan.ID]; ok {
			if _, err := c.t.SetPlanStatus(c.ctx, c.docs[slug].Plan.ID, s); err != nil {
				return err
			}
		}
	}
	return nil
}

// who is what the changes are for, in an error: the request, or a change set.
func (c *carry) who() string {
	if c.r.ID == "" {
		return "this change set"
	}
	return "request " + c.r.Slug
}

// carry is one CarryOut: the plans it loaded, in the order they're first changed.
type carry struct {
	t        *Tx
	ctx      context.Context
	r        Request
	about    map[string]bool
	parents  map[string]bool // plans that may get a note: the parents of those it's about
	docs     map[string]*plan.Document
	order    []string
	status   map[string]plan.PlanStatus // by plan ID
	steps    []string
	made     map[string]string // the plans it made, slug to ID: where tasks may move
	reopened []reopened        // the tasks taken up again, to set 🚫 once all the changes are made
	texts    []artifactText    // the texts of the note artifacts the changes add, set once they're saved
}

// artifactText is a new note artifact's text.
type artifactText struct{ id, text string }

var notTargetChar = regexp.MustCompile(`[^a-z0-9]+`)

// noteTarget is the file a note titled title gets in d: notes/<plan slug>-<title in lowercase words>.md, with -2, -3...
// when another of its artifacts has it.
func noteTarget(d plan.Document, title string) string {
	base := strings.Trim(notTargetChar.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(base) > 40 {
		base = strings.TrimRight(base[:40], "-")
	}
	base = "notes/" + d.Plan.Slug + "-" + cmp.Or(base, "note")
	target := base + ".md"
	for n := 2; slices.ContainsFunc(d.Artifacts, func(a plan.Artifact) bool { return a.Target == target }); n++ {
		target = fmt.Sprintf("%s-%d.md", base, n)
	}
	return target
}

// reopened is a task that a change took up again: its plan, its ID, and the step that says so.
type reopened struct {
	doc  *plan.Document
	id   string
	step int    // its index in carry.steps
	head string // the step up to the status it sets
}

// reopenBlocked makes each task taken up again 🚫, not ⬜, when it still waits on an open blocker. A task blocker is
// open by the status the changes give its task, so a proposal can finish what a task waits on and take the task up
// again in either order.
func (c *carry) reopenBlocked() error {
	statusOf := func(id string) (plan.Status, error) {
		for _, d := range c.docs {
			if i := slices.IndexFunc(d.Tasks, func(t plan.Task) bool { return t.ID == id }); i >= 0 {
				return d.Tasks[i].Status, nil
			}
		}
		tk, err := c.t.q.GetTaskByID(c.ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil // the view counts a task blocker on no task as open
		}
		return plan.Status(tk.Status), err
	}
	for _, r := range c.reopened {
		i := slices.IndexFunc(r.doc.Tasks, func(t plan.Task) bool { return t.ID == r.id })
		if i < 0 || r.doc.Tasks[i].Status != plan.StatusTodo {
			continue
		}
		bs, err := c.t.q.ListBlockersByTask(c.ctx, r.id)
		if err != nil {
			return err
		}
		open := false
		for _, b := range bs {
			if b.ResolvedAt.Valid {
				continue
			}
			if plan.BlockerKind(b.Kind) != plan.BlockerTask || !b.WatchedTaskID.Valid {
				open = true
				break
			}
			st, err := statusOf(b.WatchedTaskID.String)
			if err != nil {
				return err
			}
			if !st.Done() {
				open = true
				break
			}
		}
		if !open {
			continue
		}
		r.doc.Tasks[i].Status = plan.StatusBlocked
		if r.step < len(c.steps) && strings.HasPrefix(c.steps[r.step], r.head+string(plan.StatusTodo)) {
			c.steps[r.step] = r.head + string(plan.StatusBlocked) + c.steps[r.step][len(r.head)+len(plan.StatusTodo):]
		}
	}
	return nil
}

// doc loads a plan by its slug, once. mine says it has to be one the request is about.
func (c *carry) doc(slug string, mine bool) (*plan.Document, error) {
	if d, ok := c.docs[slug]; ok {
		if mine && !c.about[d.Plan.ID] {
			return nil, fmt.Errorf("%s isn't about plan %s", c.who(), slug)
		}
		return d, nil
	}
	id, err := c.t.PlanIDBySlug(c.ctx, slug)
	if errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("no plan %q", slug)
	}
	if err != nil {
		return nil, err
	}
	if mine && !c.about[id] {
		return nil, fmt.Errorf("%s isn't about plan %s", c.who(), slug)
	}
	d, err := c.t.LoadByID(c.ctx, id)
	if err != nil {
		return nil, err
	}
	c.docs[slug] = &d
	c.order = append(c.order, slug)
	return &d, nil
}

// task finds a task given as <plan>:<number>.
func (c *carry) task(ref string, mine bool) (*plan.Document, *plan.Task, error) {
	slug, number, ok := strings.Cut(ref, ":")
	if !ok {
		return nil, nil, fmt.Errorf("task %q: want <plan>:<number>", ref)
	}
	d, err := c.doc(slug, mine)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(d.Tasks, func(t plan.Task) bool { return t.Slug == number })
	if i < 0 {
		return nil, nil, fmt.Errorf("no task %s", ref)
	}
	return d, &d.Tasks[i], nil
}

// make makes one change in the loaded plans, and says what it did.
func (c *carry) make(p Proposed) (string, error) {
	switch p.Op {
	case "plan_status":
		d, err := c.doc(p.Plan, true)
		if err != nil {
			return "", err
		}
		if c.made[d.Plan.Slug] != "" {
			return "", fmt.Errorf("the plan %s was made by this request: it stays active", d.Plan.Slug)
		}
		// Any request may close or archive a plan it's about: its kind is what the user asked first, and the check may
		// find, and ask, otherwise. It may also pause an open plan, or resume one.
		want := plan.PlanStatus(p.Status)
		switch {
		case !want.Valid():
			return "", fmt.Errorf("a plan's status can become completed, archived, paused, or active (to resume or reopen it), not %q", p.Status)
		case want == d.Plan.Status && !want.Closed():
			return "", fmt.Errorf("the plan %s is %s already", d.Plan.Slug, want)
		case want == plan.PlanPaused && d.Plan.Status.Closed():
			return "", fmt.Errorf("the plan %s is %s: only an open plan is paused. To take it up again, make it active", d.Plan.Slug, d.Plan.Status)
		}
		c.status[d.Plan.ID] = want // after the save, which doesn't set it
		return fmt.Sprintf("%s: status %s → %s", d.Plan.Slug, d.Plan.Status, want), nil
	case "task_status":
		d, t, err := c.task(p.Task, true)
		if err != nil {
			return "", err
		}
		to := plan.Status(p.Status)
		if to != plan.StatusCompleted && to != plan.StatusSkipped && to != plan.StatusTodo {
			return "", fmt.Errorf("a task's status %q: want completed, skipped, or todo to take it up again", p.Status)
		}
		if to == plan.StatusSkipped && c.r.ID != "" && !c.r.Drafted() {
			if err := c.skipConsents(t.ID); err != nil {
				return "", fmt.Errorf("skip %s:%s: %w", d.Plan.Slug, t.Slug, err)
			}
		}
		head := fmt.Sprintf("%s:%s %s: status %s → ", d.Plan.Slug, t.Slug, t.Title, t.Status)
		if to == plan.StatusTodo { // taken up again: whether it's 🚫 waits for the rest of the changes (reopenBlocked)
			c.reopened = append(c.reopened, reopened{doc: d, id: t.ID, step: len(c.steps), head: head})
		}
		t.Status = to
		return head + string(to), nil
	case "task_priority":
		d, t, err := c.task(p.Task, true)
		if err != nil {
			return "", err
		}
		to, err := ProposedPriority(p.Priority, false)
		if err != nil {
			return "", err
		}
		if to == t.Priority {
			return "", fmt.Errorf("%s:%s is %s already", d.Plan.Slug, t.Slug, to)
		}
		head := fmt.Sprintf("%s:%s %s: priority %s → %s", d.Plan.Slug, t.Slug, t.Title, t.Priority, to)
		t.Priority = to
		return head, nil
	case "note":
		d, err := c.doc(p.Plan, false)
		if err != nil {
			return "", err
		}
		if !c.about[d.Plan.ID] && !c.parents[d.Plan.ID] {
			return "", fmt.Errorf("%s isn't about plan %s, nor about a plan that it's the parent of", c.who(), p.Plan)
		}
		if strings.TrimSpace(p.Title) == "" || strings.TrimSpace(p.Body) == "" {
			return "", errors.New("a note needs a title and a body")
		}
		// A note artifact: a plan has no sections of its own any more.
		a := plan.Artifact{ID: c.t.newID(), PlanID: d.Plan.ID, Title: p.Title, Kind: plan.ArtifactNote, Target: noteTarget(*d, p.Title)}
		d.Artifacts = append(d.Artifacts, a)
		c.texts = append(c.texts, artifactText{a.ID, strings.TrimSpace(p.Body) + "\n"})
		return fmt.Sprintf("%s: added the note %s", d.Plan.Slug, p.Title), nil
	case "task":
		return c.addTask(p)
	case "edit":
		return c.edit(p)
	case "todo":
		d, err := c.doc(p.Plan, true)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(p.Title) == "" {
			return "", errors.New("a to-do needs a title")
		}
		priority, err := ProposedPriority(p.Priority, true)
		if err != nil {
			return "", err
		}
		t := plan.Task{ID: c.t.newID(), PlanID: d.Plan.ID, Slug: nextTodo(*d), Title: p.Title, Kind: plan.KindTodo, Status: plan.StatusTodo, Priority: priority}
		if b := strings.Join(strings.Fields(p.Body), " "); b != "" { // a to-do has no Task Breakdown entry: its brief comments
			t.Comments = &b
		}
		d.Tasks = append(d.Tasks, t)
		return fmt.Sprintf("%s: added the to-do %s %s", d.Plan.Slug, t.Slug, t.Title), nil
	case "link":
		d, err := c.doc(p.Plan, true) // it's written in that plan: one the request is about, or made
		if err != nil {
			return "", err
		}
		to, err := c.doc(p.ToPlan, false)
		if err != nil {
			return "", err
		}
		kind := plan.LinkKind(p.Kind)
		if kind != plan.LinkOrigin && kind != plan.LinkRelated {
			return "", fmt.Errorf("a link's kind %q: want origin or related", p.Kind)
		}
		d.Links = append(d.Links, plan.Link{ID: c.t.newID(), PlanID: d.Plan.ID, ToPlanID: plan.NullID(to.Plan.ID), Kind: kind, Title: p.Title})
		return fmt.Sprintf("%s: linked %s (%s)", d.Plan.Slug, to.Plan.Slug, kind), nil
	case "blocker":
		d, t, err := c.task(p.Task, true) // the waiting task's plan holds it
		if err != nil {
			return "", err
		}
		_, on, err := c.task(p.WaitsOn, false)
		if err != nil {
			return "", err
		}
		d.Blockers = append(d.Blockers, plan.Blocker{ID: c.t.newID(), PlanID: d.Plan.ID, TaskID: plan.NullID(t.ID), BlockingTaskID: plan.NullID(on.ID), Kind: plan.BlockerTask})
		return fmt.Sprintf("%s:%s now waits on %s", d.Plan.Slug, t.Slug, p.WaitsOn), nil
	}
	return "", fmt.Errorf("gad doesn't know the change %q", p.Op)
}

// reshape makes a new plan, or moves a task into one, for a request of any kind.
// Each is saved at once, in the request's transaction, so the changes after it see it.
func (c *carry) reshape(p Proposed) (string, error) {
	if p.Op == "new_plan" {
		return c.newPlan(p)
	}
	return c.moveTask(p)
}

// newPlan makes the request's new plan: its title is the one the user gave, else the agent's, and it names the plans it
// came from as its origin. It's in the repo of the first of them. The plan a spin-off came from names it as related.
func (c *carry) newPlan(p Proposed) (string, error) {
	if len(c.made) > 0 {
		return "", errors.New("a request makes one new plan")
	}
	title := strings.TrimSpace(p.Title)
	if c.r.NewTitle != nil && strings.TrimSpace(*c.r.NewTitle) != "" {
		title = strings.TrimSpace(*c.r.NewTitle)
	}
	if title == "" {
		return "", errors.New("a new plan needs a title")
	}
	slug := p.Slug
	if slug == "" {
		if slug = plan.KebabCase(title); slug == "" {
			return "", fmt.Errorf("title %q has no letters or digits to make a slug from", title)
		}
		slug = c.t.now[:10] + "-" + slug
	}
	if strings.ContainsAny(slug, "/\\: \t\n\r") {
		return "", fmt.Errorf("slug %q: want no spaces, slashes or colons", slug)
	}
	if _, err := c.t.PlanIDBySlug(c.ctx, slug); err == nil {
		return "", fmt.Errorf("there's a plan %s already", slug)
	} else if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	day := c.t.now[:10]
	d := plan.Document{Plan: plan.Plan{ID: c.t.newID(), Slug: slug, Title: title, CreatedAt: &day, Status: plan.PlanActive}}
	if o := strings.TrimSpace(p.Body); o != "" {
		d.Plan.Objective = &o
	}
	var first *db.Plan
	for _, rp := range c.r.Plans {
		if rp.Role != "source" {
			continue
		}
		d.Links = append(d.Links, plan.Link{ID: c.t.newID(), PlanID: d.Plan.ID, ToPlanID: plan.NullID(rp.PlanID), Kind: plan.LinkOrigin})
		if first == nil {
			row, err := c.t.q.GetPlanByID(c.ctx, rp.PlanID)
			if err != nil {
				return "", err
			}
			first = &row
		}
	}
	if _, err := c.t.Save(c.ctx, d); err != nil {
		return "", err
	}
	if c.r.Kind == RequestSpinOff { // the plan it came from stays open, and names it
		for _, rp := range c.r.Plans {
			src, err := c.t.LoadByID(c.ctx, rp.PlanID)
			if err != nil {
				return "", err
			}
			src.Links = append(src.Links, plan.Link{ID: c.t.newID(), PlanID: src.Plan.ID, ToPlanID: plan.NullID(d.Plan.ID), Kind: plan.LinkRelated, Title: "spun off"})
			if _, err := c.t.SaveByID(c.ctx, src); err != nil {
				return "", err
			}
		}
	}
	if first != nil && first.Repo.Valid {
		if err := c.t.SetPlanOrigin(c.ctx, d.Plan.ID, first.Repo.String, first.Branch.String, first.Worktree.String); err != nil {
			return "", err
		}
	} else if pl := c.t.by.place(); first == nil && pl.Repo != "" { // a request about no plan: the repo gad runs in
		if err := c.t.SetPlanOrigin(c.ctx, d.Plan.ID, pl.Repo, pl.Branch, pl.Directory); err != nil {
			return "", err
		}
	}
	if err := c.t.q.InsertRequestPlan(c.ctx, db.InsertRequestPlanParams{
		ID: c.t.newID(), RequestID: c.r.ID, PlanID: d.Plan.ID, PlanSlug: slug, Role: "new", CreatedAt: c.t.now, UpdatedAt: c.t.now,
	}); err != nil {
		return "", err
	}
	c.made = map[string]string{slug: d.Plan.ID}
	c.about[d.Plan.ID] = true // the changes after it may write in it
	return fmt.Sprintf("made the plan %s, %s", slug, title), nil
}

// moveTask moves an open task or question of a plan the request is about into the plan it made, as gad tasks move does. It goes to
// the phase of the same number, or of its new number's, which is made with the old phase's title when the plan has none.
func (c *carry) moveTask(p Proposed) (string, error) {
	to, ok := c.made[p.ToPlan]
	for slug, id := range c.made { // an agent may name it before it has a slug: by none, or by its title
		if !ok && (p.ToPlan == "" || plan.KebabCase(p.ToPlan) == strings.TrimPrefix(slug, c.t.now[:10]+"-")) {
			to, ok = id, true
		}
	}
	if !ok {
		return "", fmt.Errorf("a task moves only to the plan this request makes, not %q", p.ToPlan)
	}
	slug, number, ok := strings.Cut(p.Task, ":")
	if !ok {
		return "", fmt.Errorf("task %q: want <plan>:<number>", p.Task)
	}
	from, err := c.t.PlanIDBySlug(c.ctx, slug)
	if errors.Is(err, ErrNotFound) {
		return "", fmt.Errorf("no plan %q", slug)
	}
	if err != nil {
		return "", err
	}
	if !c.about[from] {
		return "", fmt.Errorf("%s isn't about plan %s", c.who(), slug)
	}
	src, err := c.t.LoadByID(c.ctx, from)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(src.Tasks, func(t plan.Task) bool { return t.Slug == number })
	if i < 0 { // a decision in the Task List is a question
		k := slices.IndexFunc(src.Blockers, func(b plan.Blocker) bool { return b.Slug == number && b.Kind.OnUser() })
		if k < 0 {
			return "", fmt.Errorf("no task or question %s", p.Task)
		}
		return c.t.MoveQuestion(c.ctx, from, src.Blockers[k].ID, to)
	}
	t := src.Tasks[i]
	phase := ""
	if k := findPhase(src, string(t.PhaseID)); k >= 0 {
		phase = src.Phases[k].Slug
	}
	if p.Slug != "" {
		if !plan.ValidTaskSlug(p.Slug) {
			return "", fmt.Errorf("number %q doesn't look like 1.1 or 2B.3: give one, or leave it out", p.Slug)
		}
		phase, _, _ = strings.Cut(p.Slug, ".")
	}
	if phase == "" {
		return "", fmt.Errorf("%s has no phase: give it a number, such as 1.1", p.Task)
	}
	dst, err := c.t.LoadByID(c.ctx, to)
	if err != nil {
		return "", err
	}
	k := slices.IndexFunc(dst.Phases, func(ph plan.Phase) bool { return ph.Slug == phase })
	if k < 0 {
		title := "Phase " + phase
		if j := findPhase(src, string(t.PhaseID)); j >= 0 {
			title = src.Phases[j].Title
		}
		dst.Phases = append(dst.Phases, plan.Phase{ID: c.t.newID(), PlanID: dst.Plan.ID, Slug: phase, Title: title})
		if _, err := c.t.SaveByID(c.ctx, dst); err != nil {
			return "", err
		}
		k = len(dst.Phases) - 1
	}
	_, note, err := c.t.MoveTask(c.ctx, nil, t.ID, dst.Phases[k].ID, p.Slug)
	return note, err
}

// spinsOff checks that a spin-off's proposal moves each task it asked for: the task its ID is now, by the number it has
// now, which is the one its check saw (the plan hasn't changed since). A task that has left the plan fails the request:
// its number could name another task by now. The proposal may move other tasks too, as any request may.
func (c *carry) spinsOff(changes []Proposed) error {
	tasks, err := c.t.SpinOffTasks(c.ctx, c.r)
	if err != nil {
		return err
	}
	from := ""
	if i := slices.IndexFunc(c.r.Plans, func(p RequestPlan) bool { return p.Role == "source" }); i >= 0 {
		row, err := c.t.q.GetPlanByID(c.ctx, c.r.Plans[i].PlanID)
		if err != nil {
			return err
		}
		from = row.Slug
	}
	for _, tk := range tasks {
		if tk.Slug == "" {
			return fmt.Errorf("task %s, which the spin-off asked to move, is no longer in plan %s: cancel the request, and ask again for the tasks you want", tk.AskedSlug, from)
		}
		if !slices.ContainsFunc(changes, func(p Proposed) bool { return p.Op == "move_task" && p.Task == from+":"+tk.Slug }) {
			was := ""
			if tk.AskedSlug != tk.Slug {
				was = fmt.Sprintf(" (%s when it was asked)", tk.AskedSlug)
			}
			return fmt.Errorf("the proposal doesn't move %s:%s%s, which the spin-off asked to move", from, tk.Slug, was)
		}
	}
	return nil
}

// moveAsks moves the questions and actions still open in the plans a combine archives into the plan it made.
func (c *carry) moveAsks() ([]string, error) {
	var to string
	for _, id := range c.made {
		to = id
	}
	var steps []string
	for _, rp := range c.r.Plans {
		if rp.Role != "source" {
			continue
		}
		d, err := c.t.LoadByID(c.ctx, rp.PlanID)
		if err != nil {
			return nil, err
		}
		for _, b := range d.Blockers {
			if !b.Kind.OnUser() || b.ResolvedAt != nil {
				continue
			}
			step, err := c.t.MoveQuestion(c.ctx, d.Plan.ID, b.ID, to)
			if err != nil {
				return nil, fmt.Errorf("moving %s:%s: %w", d.Plan.Slug, b.Slug, err)
			}
			steps = append(steps, step)
		}
	}
	return steps, nil
}

// nextTodo is todo-<n+1>, where n is the highest to-do number in the plan.
func nextTodo(d plan.Document) string {
	n := 0
	for _, t := range d.Tasks {
		if rest, ok := strings.CutPrefix(t.Slug, "todo-"); ok {
			if x, err := strconv.Atoi(rest); err == nil && x > n {
				n = x
			}
		}
	}
	return fmt.Sprintf("todo-%d", n+1)
}

// RequestChanges are the changes made for a request that are in effect: those to undo, to take it back.
func (t *Tx) RequestChanges(ctx context.Context, ref string) ([]string, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return nil, err
	}
	ids, err := t.q.ListRequestChangeIDs(ctx, nullID(r.ID))
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("request %s changed nothing", r.Slug)
	}
	if ids, err = t.InEffect(ctx, ids); err == nil && len(ids) == 0 {
		err = fmt.Errorf("what request %s changed is undone already", r.Slug)
	}
	return ids, err
}

// RequeueRequest queues a request in review for another check, as when its plans changed since the last.
// ErrRequestChanged when it isn't in review anymore, such as one cancelled meanwhile.
func (t *Tx) RequeueRequest(ctx context.Context, ref string) error {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return err
	}
	if r.Status != StatusReview {
		return ErrRequestChanged
	}
	return t.moveRequest(ctx, r, StatusReview, StepQueued, "")
}

// UndoneBy is the number of the request whose undo took back what this one changed, or "".
func (t *Tx) UndoneBy(ctx context.Context, id string) (string, error) {
	slug, err := t.q.RequestUndoneBy(ctx, nullID(id))
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return slug, err
}

// alone is the error for a plan of r that another open request holds, before r takes it again.
func (t *Tx) alone(ctx context.Context, r Request) error {
	for _, p := range r.Plans {
		open, err := t.inTheWay(ctx, p.PlanID, r.Kind, r.Slug)
		if err != nil {
			return err
		}
		if open != "" {
			return fmt.Errorf("plan %s has another open request, number %s: wait for it, or cancel it", p.PlanSlug, open)
		}
	}
	return nil
}

// RetryRequest queues a request that failed for another check: "Try again".
func (t *Tx) RetryRequest(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if r.Status != StatusOpen || deref(r.Step) != StepFailed && deref(r.Step) != StepReopened && !r.Drafted() {
		return r, fmt.Errorf("request %s is %s: only one that failed, was reopened, or has drafts is checked again", r.Slug, r.Status)
	}
	if err := t.alone(ctx, r); err != nil {
		return r, err
	}
	if err := t.moveRequest(ctx, r, StatusReview, StepQueued, ""); err != nil {
		return r, err
	}
	if err := t.moveRequestBlockers(ctx, r.ID, StatusReady, StatusReview); err != nil {
		return r, err
	}
	return t.Request(ctx, r.ID)
}

// Drafted reports whether a request is a draft whose changes wait for the user:
// one that only checks, with a proposal of at least one change. Apply the drafts carries them out (CarryOut), and
// Discard the drafts drops them (DiscardDrafts).
func (r Request) Drafted() bool { return r.Status == StatusOpen && deref(r.Step) == StepDraft }

// HoldsDrafts reports whether dropping a request loses changes drafted for the user: it's a draft, or one that only checks
// and has drafted some, but asks something before they can be applied. Reopening it clears them.
func (r Request) HoldsDrafts() bool {
	asking := r.Status == StatusReady || r.Status == StatusOpen && deref(r.Step) == StepQuestions
	return r.Drafted() || asking && r.CheckOnly && hasChanges(r.Proposal)
}

// hasChanges reports whether a proposal has at least one change.
func hasChanges(proposal json.RawMessage) bool {
	var p struct {
		Changes []json.RawMessage `json:"changes"`
	}
	return json.Unmarshal(proposal, &p) == nil && len(p.Changes) > 0
}

func doneStep(changes int) string {
	if changes == 0 {
		return StepUnchanged
	}
	return StepChanged
}

// DiscardDrafts drops a draft's proposal and the request with it: nothing changes.
func (t *Tx) DiscardDrafts(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if !r.Drafted() {
		return r, fmt.Errorf("request %s is %s, with no drafts to discard", r.Slug, r.Status)
	}
	done := sql.NullString{String: t.now, Valid: true}
	if _, err := t.q.SetRequestCheck(ctx, db.SetRequestCheckParams{
		Proposal: sql.NullString{}, CheckSession: nullStr(r.CheckSession), Status: StatusDropped, FinishedAt: done, UpdatedAt: t.now, ID: r.ID,
	}); err != nil {
		return r, err
	}
	err = t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
		ID: t.newID(), RequestID: nullID(r.ID), Kind: "step", Body: "The drafts were discarded: nothing changed", Actor: t.actor(),
		CreatedAt: t.now, UpdatedAt: t.now,
	})
	if err != nil {
		return r, err
	}
	return t.Request(ctx, r.ID)
}

// ProposedPriority is a change's priority, checked: with optional, "" is medium, as a new task's.
func ProposedPriority(s string, optional bool) (plan.Priority, error) {
	p := plan.Priority(strings.TrimSpace(s))
	if p == "" && optional {
		return plan.PriorityMedium, nil
	}
	if !p.Valid() {
		names := make([]string, len(plan.Priorities))
		for i, x := range plan.Priorities {
			names[i] = string(x)
		}
		return "", fmt.Errorf("a priority %q: want %s", s, strings.Join(names, ", "))
	}
	return p, nil
}

// addTask adds a task to a plan the request is about or made: its number is p.Slug, or the next in the plan's last
// phase. A phase that the number names and the plan hasn't is made.
func (c *carry) addTask(p Proposed) (string, error) {
	d, err := c.doc(p.Plan, true)
	if err != nil {
		return "", err
	}
	title := strings.TrimSpace(p.Title)
	if title == "" {
		return "", errors.New("a task needs a title")
	}
	slug := p.Slug
	if slug != "" && !plan.ValidTaskSlug(slug) {
		return "", fmt.Errorf("number %q doesn't look like 1.1 or 2B.3: give one, or leave it out", slug)
	}
	if slices.ContainsFunc(d.Tasks, func(t plan.Task) bool { return t.Slug == slug && slug != "" }) {
		return "", fmt.Errorf("%s has a task %s already", d.Plan.Slug, slug)
	}
	// A question or action that was in the Task List keeps its number.
	if slices.ContainsFunc(d.Blockers, func(b plan.Blocker) bool { return b.Kind.OnUser() && b.Slug == slug && slug != "" }) {
		return "", fmt.Errorf("%s has a question %s already", d.Plan.Slug, slug)
	}
	phase := "1"
	if slug != "" {
		phase, _, _ = strings.Cut(slug, ".")
	} else if n := len(d.Phases); n > 0 {
		phase = d.Phases[n-1].Slug
	}
	k := slices.IndexFunc(d.Phases, func(ph plan.Phase) bool { return ph.Slug == phase })
	if k < 0 {
		d.Phases = append(d.Phases, plan.Phase{ID: c.t.newID(), PlanID: d.Plan.ID, Slug: phase, Title: "Phase " + phase})
		k = len(d.Phases) - 1
	}
	if slug == "" {
		slug = plan.NextTaskSlug(*d, phase) // past the questions' numbers too
	}
	priority, err := ProposedPriority(p.Priority, true)
	if err != nil {
		return "", err
	}
	t := plan.Task{
		ID: c.t.newID(), PlanID: d.Plan.ID, PhaseID: plan.NullID(d.Phases[k].ID), Slug: slug, Title: title, Kind: plan.KindTask,
		Status: plan.StatusTodo, Priority: priority,
	}
	if b := strings.TrimSpace(p.Body); b != "" {
		t.Design = &b
	}
	d.Tasks = append(d.Tasks, t)
	return fmt.Sprintf("%s: added the task %s %s", d.Plan.Slug, slug, title), nil
}
