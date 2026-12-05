package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	Op      string `json:"op"`
	Plan    string `json:"plan"`
	Task    string `json:"task"`
	Status  string `json:"status"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Slug    string `json:"slug"`
	ToPlan  string `json:"to_plan"`
	Kind    string `json:"kind"`
	WaitsOn string `json:"waits_on"`
	Why     string `json:"why"`
}

// planStatusFor is the status that each kind of request may give the plans it's about.
var planStatusFor = map[string]plan.PlanStatus{RequestClose: plan.PlanCompleted, RequestArchive: plan.PlanArchived, RequestCombine: plan.PlanArchived}

// CarryOut makes the changes a request's last check proposed, once it has no open issue, and marks it done. Each change
// says what it did as a step comment, and the history names the request, so undoing it undoes them all. ErrPlansChanged
// when a plan changed since the check: nothing is changed. Any other error leaves nothing changed either.
func (t *Tx) CarryOut(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if r.Status != RequestChecking || r.Proposal == nil {
		return r, fmt.Errorf("request %s is %s, with nothing to carry out", r.Slug, r.Status)
	}
	issues, err := t.Issues(ctx, r.ID)
	if err != nil {
		return r, err
	}
	for _, x := range issues {
		if x.Answer == nil {
			return r, fmt.Errorf("request %s has an issue without an answer", r.Slug)
		}
	}
	about := map[string]bool{}
	for _, p := range r.Plans {
		if p.Role != "source" {
			continue
		}
		about[p.PlanID] = true
		now, err := t.PlanVersion(ctx, p.PlanID)
		if errors.Is(err, ErrNotFound) {
			return r, fmt.Errorf("plan %s was deleted since it was asked about", p.PlanSlug)
		}
		if err != nil {
			return r, err
		}
		if p.PlanVersion == nil || *p.PlanVersion != now {
			return r, ErrPlansChanged
		}
	}
	// A close or archive writes a section in the parent plan: one its plan came from, in the same repo. An origin link
	// alone doesn't let any other kind of request, nor one about another repo's plan, write there.
	parents := map[string]bool{}
	for id := range about {
		if r.Kind != RequestClose && r.Kind != RequestArchive {
			break
		}
		d, err := t.LoadByID(ctx, id)
		if err != nil {
			return r, err
		}
		child, err := t.q.GetPlanByID(ctx, id)
		if err != nil {
			return r, err
		}
		for _, l := range d.Links {
			if l.Kind != plan.LinkOrigin || l.FromTaskID != "" || l.ToPlanID == "" || l.ToTaskID != "" {
				continue
			}
			parent, err := t.q.GetPlanByID(ctx, string(l.ToPlanID))
			if err != nil {
				return r, err
			}
			if parent.Repo == child.Repo {
				parents[parent.ID] = true
			}
		}
	}
	var proposal struct {
		Changes []Proposed `json:"changes"`
	}
	if err := json.Unmarshal(r.Proposal, &proposal); err != nil {
		return r, fmt.Errorf("the proposal isn't one gad can read: %w", err)
	}
	c := carry{t: t, ctx: ctx, r: r, about: about, parents: parents, docs: map[string]*plan.Document{}, status: map[string]plan.PlanStatus{}}
	if r.Kind == RequestUndo { // the undo first, all of it, then what gives the later work its place
		i := slices.IndexFunc(proposal.Changes, func(p Proposed) bool { return p.Op == "undo" })
		if i < 0 {
			return r, errors.New("the proposal has no undo")
		}
		steps, err := c.undoNow(proposal.Changes[i])
		if err != nil {
			return r, fmt.Errorf("change %d (undo): %w", i+1, err)
		}
		c.steps = append(c.steps, steps...)
	}
	for _, op := range []string{"new_plan", "move_task"} { // saved at once, before the plans are loaded for the rest
		for i, p := range proposal.Changes {
			if p.Op != op {
				continue
			}
			step, err := c.reshape(p)
			if err != nil {
				return r, fmt.Errorf("change %d (%s): %w", i+1, p.Op, err)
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
			return r, err
		}
		c.steps = append(c.steps, steps...)
	}
	for i, p := range proposal.Changes {
		if p.Op == "new_plan" || p.Op == "move_task" {
			continue
		}
		if p.Op == "undo" {
			if r.Kind != RequestUndo {
				return r, fmt.Errorf("change %d (undo): only a request to undo undoes", i+1)
			}
			continue
		}
		step, err := c.make(p)
		if err != nil {
			return r, fmt.Errorf("change %d (%s): %w", i+1, p.Op, err)
		}
		if p.Why != "" {
			step += ". Why: " + p.Why
		}
		c.steps = append(c.steps, step)
	}
	for _, slug := range c.order {
		if _, err := t.Save(ctx, *c.docs[slug]); err != nil {
			return r, fmt.Errorf("saving %s: %w", slug, err)
		}
	}
	for _, slug := range c.order {
		if s, ok := c.status[c.docs[slug].Plan.ID]; ok {
			if _, err := t.SetPlanStatus(ctx, c.docs[slug].Plan.ID, s); err != nil {
				return r, err
			}
		}
	}
	if len(c.steps) == 0 {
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
	done := sql.NullString{String: t.now, Valid: true}
	if _, err := t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{Status: RequestDone, FinishedAt: done, UpdatedAt: t.now, ID: r.ID}); err != nil {
		return r, err
	}
	t.request = r.ID
	t.by.Command = CommandCarryOut
	return t.Request(ctx, r.ID)
}

// carry is one CarryOut: the plans it loaded, in the order they're first changed.
type carry struct {
	t       *Tx
	ctx     context.Context
	r       Request
	about   map[string]bool
	parents map[string]bool // plans that may get a note: the parents of those it's about
	docs    map[string]*plan.Document
	order   []string
	status  map[string]plan.PlanStatus // by plan ID
	steps   []string
	made    map[string]string // the plans it made, slug to ID: where tasks may move
}

// doc loads a plan by its slug, once. mine says it has to be one the request is about.
func (c *carry) doc(slug string, mine bool) (*plan.Document, error) {
	if d, ok := c.docs[slug]; ok {
		if mine && !c.about[d.Plan.ID] {
			return nil, fmt.Errorf("request %s isn't about plan %s", c.r.Slug, slug)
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
		return nil, fmt.Errorf("request %s isn't about plan %s", c.r.Slug, slug)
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
		want, ok := planStatusFor[c.r.Kind]
		if !ok || plan.PlanStatus(p.Status) != want {
			return "", fmt.Errorf("a %s request doesn't make a plan %s", c.r.Kind, p.Status)
		}
		c.status[d.Plan.ID] = want // after the save, which doesn't set it
		return fmt.Sprintf("%s: status %s → %s", d.Plan.Slug, d.Plan.Status, want), nil
	case "task_status":
		d, t, err := c.task(p.Task, true)
		if err != nil {
			return "", err
		}
		to := plan.Status(p.Status)
		if to != plan.StatusCompleted && to != plan.StatusSkipped {
			return "", fmt.Errorf("a task's status %q: want completed or skipped", p.Status)
		}
		was := t.Status
		t.Status = to
		return fmt.Sprintf("%s:%s %s: status %s → %s", d.Plan.Slug, t.Slug, t.Title, was, to), nil
	case "note":
		d, err := c.doc(p.Plan, false)
		if err != nil {
			return "", err
		}
		if !c.about[d.Plan.ID] && !c.parents[d.Plan.ID] {
			return "", fmt.Errorf("request %s isn't about plan %s, nor about a plan that it's the parent of", c.r.Slug, p.Plan)
		}
		if strings.TrimSpace(p.Title) == "" || strings.TrimSpace(p.Body) == "" {
			return "", errors.New("a note needs a title and a body")
		}
		d.Notes = append(d.Notes, plan.Note{ID: c.t.newID(), PlanID: d.Plan.ID, Title: p.Title, Kind: plan.NoteSection, Body: strings.TrimSpace(p.Body) + "\n"})
		return fmt.Sprintf("%s: added the section %s", d.Plan.Slug, p.Title), nil
	case "todo":
		d, err := c.doc(p.Plan, true)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(p.Title) == "" {
			return "", errors.New("a to-do needs a title")
		}
		t := plan.Task{ID: c.t.newID(), PlanID: d.Plan.ID, Slug: nextTodo(*d), Title: p.Title, Kind: plan.KindTodo, Status: plan.StatusTodo, Priority: plan.PriorityMedium}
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

// reshape makes a new plan, or moves a task into one, for a request that combines or spins off. Each is saved at once, in the request's transaction, so the changes after it see it.
func (c *carry) reshape(p Proposed) (string, error) {
	if c.r.Kind != RequestCombine && c.r.Kind != RequestSpinOff {
		return "", fmt.Errorf("a %s request doesn't make plans or move tasks", c.r.Kind)
	}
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
		return "", fmt.Errorf("request %s isn't about plan %s", c.r.Slug, slug)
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
	if c.r.Kind == RequestSpinOff && !slices.ContainsFunc(c.r.Tasks, func(x RequestTask) bool { return x.TaskID == t.ID }) {
		return "", fmt.Errorf("the user didn't pick %s to spin off: ask them", p.Task)
	}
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

// RequeueRequest queues a request for another check, as when its plans changed since the last.
func (t *Tx) RequeueRequest(ctx context.Context, ref string) error {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return err
	}
	_, err = t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{Status: RequestQueued, UpdatedAt: t.now, ID: r.ID})
	return err
}

// UndoneBy is the number of the request whose undo took back what this one changed, or "".
func (t *Tx) UndoneBy(ctx context.Context, id string) (string, error) {
	slug, err := t.q.RequestUndoneBy(ctx, nullID(id))
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return slug, err
}

// RetryRequest queues a request that failed for another check: "Try again".
func (t *Tx) RetryRequest(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if r.Status != RequestFailed {
		return r, fmt.Errorf("request %s is %s: only one that failed is tried again", r.Slug, r.Status)
	}
	for _, p := range r.Plans {
		open, err := t.q.OpenRequestOfPlan(ctx, p.PlanID)
		if err != nil {
			return r, err
		}
		if len(open) > 0 {
			return r, fmt.Errorf("plan %s has another open request, number %s: wait for it, or cancel it", p.PlanSlug, open[0])
		}
	}
	if _, err := t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{Status: RequestQueued, UpdatedAt: t.now, ID: r.ID}); err != nil {
		return r, err
	}
	return t.Request(ctx, r.ID)
}
