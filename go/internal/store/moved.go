package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"gad/internal/plan"
)

// What a change stands on: an agent works for minutes, and the plan moves
// meanwhile. A change it lists can't be made when a task, question or section that it changes or relied on isn't as the
// agent read it. Anything else in the plan may have moved, such as its Work Log.

// Moved names what c changes, or says it relied on, that isn't in now as it was in was: plans by the slug they had
// when the agent read them. A plan that isn't in was isn't one the agent may change, which is for the caller to refuse.
func Moved(was, now map[string]plan.Document, c Proposed) []string {
	var out []string
	add := func(slug, name string) {
		if len(was) > 1 {
			name += " of " + slug
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	// plans are the two versions of one, when the agent read it and it can be compared further.
	plans := func(slug string) (a, b plan.Document, ok bool) {
		a, read := was[slug]
		if !read {
			return a, b, false
		}
		b, there := now[slug]
		if !there {
			add(slug, "The plan")
			return a, b, false
		}
		if a.Plan.Status != b.Plan.Status {
			add(slug, "The plan's status")
		}
		return a, b, true
	}
	row := func(ref string) {
		slug, number, _ := strings.Cut(ref, ":")
		a, b, ok := plans(slug)
		if !ok {
			return
		}
		x, nameX := rowOf(a, number)
		y, nameY := rowOf(b, number)
		if !reflect.DeepEqual(x, y) {
			if nameX == "" {
				nameX = nameY // it wasn't there
			}
			add(slug, nameX)
		}
	}
	for _, ref := range []string{c.Task, c.WaitsOn, c.Question, c.Answer} {
		if ref != "" {
			row(ref)
		}
	}
	for _, slug := range []string{c.Plan, c.ToPlan} {
		if slug != "" {
			plans(slug)
		}
	}
	for _, ref := range c.ReliesOn {
		ref = strings.TrimSpace(ref)
		if slug, _, ok := strings.Cut(ref, ":"); ok && was[slug].Plan.ID != "" || was[ref].Plan.ID != "" {
			row(ref)
		} else if len(was) == 1 && ref != "" { // the number or title alone
			for slug := range was {
				row(slug + ":" + ref)
			}
		}
	}
	switch {
	case c.Op == "task" && c.Slug != "": // the number may have been taken
		row(c.Plan + ":" + c.Slug)
	case c.Op == "plan_status": // it's about all of the plan's work
		if a, b, ok := plans(c.Plan); ok && !reflect.DeepEqual(work(a), work(b)) {
			add(c.Plan, "The plan's tasks or questions")
		}
	case c.Op == "edit" && c.Task == "":
		a, b, ok := plans(c.Plan)
		if !ok {
			break
		}
		// The fields that have the text, then and now: one that changed around it counts, and so does one that has it
		// only now.
		holds := func(d plan.Document) map[string][]string {
			out := map[string][]string{}
			for _, f := range planFields(&d) {
				if v := f.get(); c.Old != "" && strings.Contains(v, c.Old) {
					out[f.name] = append(out[f.name], v)
				}
			}
			return out
		}
		x, y := holds(a), holds(b)
		for _, f := range planFields(&a) {
			if !reflect.DeepEqual(x[f.name], y[f.name]) {
				add(c.Plan, strings.ToUpper(f.name[:1])+f.name[1:])
			}
		}
		if len(out) == 0 && !reflect.DeepEqual(x, y) {
			add(c.Plan, "The text to edit")
		}
	}
	return out
}

// taskState and questionState are what a change to a task or a question stands on. Priorities aren't: the user ranks
// the plan while agents work, and no change sets one.
type taskState struct {
	task  plan.Task
	waits []string // the IDs of what it waits on
	notes []string // its Task Breakdown entry, when that has more than the fields
}

type questionState struct {
	ID, Title            string
	Body, Files, Outcome string
	Kind                 plan.BlockerKind
	resolved, hasOutcome bool
}

// rowOf is the state of what number is in d, and what to call it: a task, a question or action, a section by its
// title, or the plan's title and objective when number is empty. It's nil for what isn't there.
func rowOf(d plan.Document, number string) (any, string) {
	if number == "" {
		return [2]string{d.Plan.Title, text(d.Plan.Objective)}, "The plan's title or objective"
	}
	for _, t := range d.Tasks {
		if t.Slug == number {
			return stateOf(d, t), fmt.Sprintf("Task %s (%s)", t.Slug, t.Title)
		}
	}
	for _, b := range d.Blockers {
		if b.Slug == number && b.Kind.OnUser() {
			what := "Question"
			if b.Kind == plan.BlockerAction {
				what = "Action"
			}
			return questionOf(b), fmt.Sprintf("%s %s (%s)", what, b.Slug, b.Title)
		}
	}
	var bodies []string
	name := ""
	for _, n := range d.Notes {
		if title := sectionTitle(n); n.TaskID == "" && title != "" && strings.EqualFold(title, number) {
			bodies, name = append(bodies, n.Body), "The section "+title
		}
	}
	if name == "" {
		return nil, ""
	}
	return bodies, name
}

func stateOf(d plan.Document, t plan.Task) taskState {
	s := taskState{task: t}
	s.task.Priority = ""
	for _, b := range d.Blockers {
		if string(b.TaskID) == t.ID {
			s.waits = append(s.waits, b.ID)
		}
	}
	for _, w := range d.Waits {
		if string(w.TaskID) == t.ID {
			s.waits = append(s.waits, w.ID)
		}
	}
	slices.Sort(s.waits)
	for _, n := range d.Notes {
		if string(n.TaskID) == t.ID {
			s.notes = append(s.notes, n.Body)
		}
	}
	return s
}

func questionOf(b plan.Blocker) questionState {
	return questionState{
		ID: b.ID, Title: b.Title, Body: text(b.Body), Files: text(b.RelevantFiles), Outcome: text(b.Outcome), Kind: b.Kind,
		resolved: b.ResolvedAt != nil, hasOutcome: b.Outcome != nil,
	}
}

// work is the state of all of a plan's tasks and questions, by ID.
func work(d plan.Document) map[string]any {
	out := map[string]any{}
	for _, t := range d.Tasks {
		out[t.ID] = stateOf(d, t)
	}
	for _, b := range d.Blockers {
		if b.Kind.OnUser() {
			out[b.ID] = questionOf(b)
		}
	}
	return out
}

// sectionTitle is what a section's heading says: gad's own sections have no title stored.
func sectionTitle(n plan.Note) string {
	if n.Title != "" {
		return n.Title
	}
	return map[plan.NoteKind]string{
		plan.NoteWorkflow: "Task Update Workflow", plan.NoteInstructions: "Agent Instructions", plan.NoteTaskIntro: "Task List", plan.NoteTaskList: "Task List", plan.NoteBackground: "Project Background",
		plan.NoteBreakdown: "Task Breakdown", plan.NoteLog: "Work Log", plan.NoteAdditional: "Additional Notes", plan.NoteTodos: "Future to-dos",
	}[n.Kind]
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// PlanAtTime is a plan as it was at a time (RFC 3339), from its history, for an agent whose prompt this process didn't
// write or no longer has. It's ErrNotFound when the history doesn't go back that far.
func (t *Tx) PlanAtTime(ctx context.Context, planID, at string) (plan.Document, error) {
	when, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return plan.Document{}, err
	}
	changes, err := t.q.ListChangesByPlan(ctx, planID)
	if err != nil {
		return plan.Document{}, err
	}
	last := ""
	for _, c := range changes {
		made, err := time.Parse(time.RFC3339Nano, c.CreatedAt)
		if err != nil {
			return plan.Document{}, err
		}
		if !made.After(when) {
			last = c.ID
		}
	}
	if last == "" {
		return plan.Document{}, notFound{"plan at", at}
	}
	return t.PlanAsOf(ctx, planID, last)
}

// PlansNow loads the plans an agent read, by the slugs they had then. One that was deleted is left out.
func (t *Tx) PlansNow(ctx context.Context, was map[string]plan.Document) (map[string]plan.Document, error) {
	now := map[string]plan.Document{}
	for slug, d := range was {
		doc, err := t.LoadByID(ctx, d.Plan.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		now[slug] = doc
	}
	return now, nil
}
