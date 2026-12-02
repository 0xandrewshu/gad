package plan

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Blocker is something that stops a task from starting: another task (in this plan or any other),
// the user, a date, or something outside gad. The task is blocked while any of its blockers is
// open. Fields are in the blockers table's column order.
type Blocker struct {
	ID             string      `json:"id"`
	PlanID         string      `json:"plan_id"`
	TaskID         string      `json:"task_id"`          // the blocked task, in this document
	BlockingTaskID NullID      `json:"blocking_task_id"` // kind task: the task it waits on, in any plan
	Slug           string      `json:"slug"`             // task_1.2_1.1, user_1.4_1: derived by gad at every save
	Title          string      `json:"title"`            // what it waits for; "" for a task blocker
	Kind           BlockerKind `json:"kind"`
	NotBefore      *string     `json:"not_before"` // kind date: YYYY-MM-DD, the day it opens by itself
	Outcome        *string     `json:"outcome"`    // how it was cleared; only with cleared_at
	ClearedAt      *string     `json:"cleared_at"` // when someone cleared it (RFC 3339, UTC)

	// BlockingTaskRef is "<plan-slug>:<task-slug>" for a blocking task in another plan. gad
	// fills it when it loads the plan, so render can name the task without the database, and
	// saving ignores it. A plan converted from markdown has it without blocking_task_id: then the
	// store looks the task up by it, and keeps the blocker as external if there's no such task.
	BlockingTaskRef *string `json:"blocking_task_ref,omitempty"`
	// BlockingTaskStatus is the status of a blocking task in another plan, filled with
	// BlockingTaskRef on load, so render can show the blocker satisfied once that task is done.
	// Saving ignores it.
	BlockingTaskStatus *Status `json:"blocking_task_status,omitempty"`
}

// BlockerKind says what a blocker waits on.
type BlockerKind string

const (
	BlockerTask     BlockerKind = "task"     // a task, until it's completed or skipped
	BlockerUser     BlockerKind = "user"     // a decision or action by the user, until cleared
	BlockerDate     BlockerKind = "date"     // a day, until it arrives (local time)
	BlockerExternal BlockerKind = "external" // anything else, until cleared
)

// BlockerKinds lists the blocker kinds.
var BlockerKinds = []BlockerKind{BlockerTask, BlockerUser, BlockerDate, BlockerExternal}

// Valid reports whether k is one of the BlockerKind constants.
func (k BlockerKind) Valid() bool { return slices.Contains(BlockerKinds, k) }

// Link is a record that never blocks: where a plan came from (origin), what it relates to
// (related), or where a plan's or task's work went (replaced_by). Its target is a stored plan or
// task (to_plan_id, and to_task_id for a task), or, for an orphan, only text in to_ref. Fields are
// in the links table's column order.
type Link struct {
	ID         string   `json:"id"`
	PlanID     string   `json:"plan_id"`
	FromTaskID NullID   `json:"from_task_id"` // the task on the "from" side, in this document; null for the plan
	ToPlanID   NullID   `json:"to_plan_id"`   // the target plan, or the target task's plan; null for an orphan
	ToTaskID   NullID   `json:"to_task_id"`   // the target task; null for a plan target or an orphan
	Slug       string   `json:"slug"`         // related_plan_plan-b: derived by gad at every save
	Title      string   `json:"title"`        // the wording written with it; "" if none
	Kind       LinkKind `json:"kind"`
	Orphan     bool     `json:"orphan"` // the target isn't stored: to_ref holds it as text

	// ToRef is an orphan's target as text ("PR #12"). For a stored target it's read-only, like
	// Blocker.BlockingTaskRef: filled on load for a target in another plan, ignored on save.
	ToRef *string `json:"to_ref"`
}

// LinkKind says what a link records.
type LinkKind string

const (
	LinkOrigin     LinkKind = "origin"      // where the plan or task came from
	LinkRelated    LinkKind = "related"     // a related plan or reference; read from both ends
	LinkReplacedBy LinkKind = "replaced_by" // where the work went (Moved to, Replaced by)
)

// LinkKinds lists the link kinds.
var LinkKinds = []LinkKind{LinkOrigin, LinkRelated, LinkReplacedBy}

// Valid reports whether k is one of the LinkKind constants.
func (k LinkKind) Valid() bool { return slices.Contains(LinkKinds, k) }

var timestampRe = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?Z$`)

// validDate reports whether s is a real day written YYYY-MM-DD.
func validDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil && dateRe.MatchString(s)
}

// refs checks the document's blockers and links. Targets in other plans (blocking_task_id,
// to_plan_id, to_task_id) are only checked to be IDs here; the store checks they exist.
func (d Document) refs(add func(string, ...any), checkID func(where, id string), tasks map[string]Task) {
	p := d.Plan
	oneLine := func(where, field string, s *string) {
		if s != nil && strings.Contains(*s, "\n") {
			add("%s: %s has a line break; it's one line", where, field)
		}
	}
	foreignID := func(where, field string, id NullID) {
		if id != "" && !ValidID(string(id)) {
			add("%s: %s %q is not a lowercase UUIDv7", where, field, id)
		}
	}

	// Blocker and link slugs aren't checked: the store derives them, and ignores the document's.
	for i, b := range d.Blockers {
		where := fmt.Sprintf("blocker %d (%q)", i, b.Slug)
		checkID(where, b.ID)
		if b.PlanID != p.ID {
			add("%s: plan_id %q is not the plan's id %q", where, b.PlanID, p.ID)
		}
		if _, ok := tasks[b.TaskID]; !ok {
			add("%s: task_id %q is not a task in this document", where, b.TaskID)
		}
		title := b.Title
		oneLine(where, "title", &title)
		oneLine(where, "outcome", b.Outcome)
		oneLine(where, "blocking_task_ref", b.BlockingTaskRef)
		foreignID(where, "blocking_task_id", b.BlockingTaskID)

		switch b.Kind {
		case BlockerTask:
			if _, _, ok := SplitTaskRef(deref(b.BlockingTaskRef)); b.BlockingTaskID == "" && !ok {
				add("%s: a task blocker needs blocking_task_id (the task it waits on), or blocking_task_ref (\"<plan-slug>:<task-slug>\")", where)
			} else if string(b.BlockingTaskID) == b.TaskID {
				add("%s: a task can't wait on itself", where)
			}
		case BlockerUser, BlockerExternal:
			if strings.TrimSpace(b.Title) == "" {
				add("%s: %s %s blocker needs a title (what it waits for)", where, map[BlockerKind]string{BlockerUser: "a", BlockerExternal: "an"}[b.Kind], b.Kind)
			}
		case BlockerDate:
			if b.NotBefore == nil {
				add("%s: a date blocker needs not_before (YYYY-MM-DD)", where)
			}
		default:
			add("%s: unknown kind %q (want task, user, date or external)", where, b.Kind)
		}
		if b.Kind != BlockerTask && b.BlockingTaskID != "" {
			add("%s: only a task blocker has blocking_task_id", where)
		}
		if b.Kind != BlockerTask && b.BlockingTaskRef != nil {
			add("%s: only a task blocker has blocking_task_ref", where)
		}
		if b.BlockingTaskStatus != nil && !b.BlockingTaskStatus.Valid() {
			add("%s: blocking_task_status: unknown status %q", where, *b.BlockingTaskStatus)
		}
		if b.NotBefore != nil {
			if b.Kind != BlockerDate {
				add("%s: only a date blocker has not_before", where)
			} else if !validDate(*b.NotBefore) {
				add("%s: not_before %q is not a day written YYYY-MM-DD", where, *b.NotBefore)
			}
		}
		if b.ClearedAt != nil && !validTimestamp(*b.ClearedAt) {
			add("%s: cleared_at %q is not an RFC 3339 UTC timestamp", where, *b.ClearedAt)
		}
		if b.Outcome != nil && b.ClearedAt == nil {
			add("%s: outcome is set but cleared_at isn't; an outcome says how it was cleared", where)
		}
	}
	if loop := d.blockerLoop(tasks); loop != "" {
		add("blockers: a blocker would close a loop: %s", loop)
	}

	for i, l := range d.Links {
		where := fmt.Sprintf("link %d (%q)", i, l.Slug)
		checkID(where, l.ID)
		if l.PlanID != p.ID {
			add("%s: plan_id %q is not the plan's id %q", where, l.PlanID, p.ID)
		}
		if l.FromTaskID != "" {
			if _, ok := tasks[string(l.FromTaskID)]; !ok {
				add("%s: from_task_id %q is not a task in this document", where, l.FromTaskID)
			}
		}
		if !l.Kind.Valid() {
			add("%s: unknown kind %q (want origin, related or replaced_by)", where, l.Kind)
		}
		title := l.Title
		oneLine(where, "title", &title)
		oneLine(where, "to_ref", l.ToRef)
		foreignID(where, "to_plan_id", l.ToPlanID)
		foreignID(where, "to_task_id", l.ToTaskID)

		if l.Orphan {
			if l.ToRef == nil || strings.TrimSpace(*l.ToRef) == "" {
				add("%s: an orphan link needs to_ref (its target as text)", where)
			}
			if l.ToPlanID != "" || l.ToTaskID != "" {
				add("%s: an orphan link has no to_plan_id or to_task_id; its target is to_ref", where)
			}
			continue
		}
		if l.ToPlanID == "" {
			add("%s: a link needs to_plan_id (for a task target, that task's plan), or orphan true and to_ref", where)
			continue
		}
		if t, ok := tasks[string(l.ToTaskID)]; ok && string(l.ToPlanID) != t.PlanID {
			add("%s: to_task_id %q is a task in this plan, but to_plan_id %q isn't this plan", where, l.ToTaskID, l.ToPlanID)
		}
		if string(l.ToPlanID) == p.ID && l.ToTaskID != "" {
			if _, ok := tasks[string(l.ToTaskID)]; !ok {
				add("%s: to_task_id %q is not a task in this document, but to_plan_id is this plan", where, l.ToTaskID)
			}
		}
		if string(l.ToPlanID) == p.ID && l.ToTaskID == "" && l.FromTaskID == "" {
			add("%s: a plan can't link to itself", where)
		}
		if l.ToTaskID != "" && l.ToTaskID == l.FromTaskID {
			add("%s: a task can't link to itself", where)
		}
	}
}

// blockerLoop finds a loop among the document's task blockers that aren't cleared, and returns it
// as "plan 2.1 → plan 2.2 → plan 2.1" (each task waits on the next), or "" when there's none.
// Blockers on tasks in other plans can only close a loop through the store, which checks those.
func (d Document) blockerLoop(tasks map[string]Task) string {
	waits := map[string][]string{} // task id -> the tasks in this document it waits on, in order
	for _, b := range d.Blockers {
		if b.Kind != BlockerTask || b.ClearedAt != nil {
			continue
		}
		if _, ok := tasks[string(b.BlockingTaskID)]; !ok {
			continue
		}
		waits[b.TaskID] = append(waits[b.TaskID], string(b.BlockingTaskID))
	}
	const (
		unseen = iota
		onPath
		done
	)
	state := map[string]int{}
	var path []string
	var visit func(id string) []string
	visit = func(id string) []string {
		state[id] = onPath
		path = append(path, id)
		for _, next := range waits[id] {
			switch state[next] {
			case onPath:
				start := slices.Index(path, next)
				return append(slices.Clone(path[start:]), next)
			case unseen:
				if loop := visit(next); loop != nil {
					return loop
				}
			}
		}
		path = path[:len(path)-1]
		state[id] = done
		return nil
	}
	for _, t := range d.Tasks { // in document order, so the same loop is reported the same way
		if state[t.ID] != unseen {
			continue
		}
		if loop := visit(t.ID); loop != nil {
			names := make([]string, len(loop))
			for i, id := range loop {
				names[i] = TaskRef(d.Plan.Slug, tasks[id].Slug)
			}
			return strings.Join(names, " → ")
		}
	}
	return ""
}

// validTimestamp reports that s is an RFC 3339 UTC timestamp ("…Z") naming a real moment: the
// shape alone lets 2026-02-30 through.
func validTimestamp(s string) bool {
	if !timestampRe.MatchString(s) {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil
}

// TaskRef names a task in another plan as text, "<plan-slug>:<task-slug>" (plan-b:1.1): the form
// of the Blockers and Links tables, the Brief comments and the JSON display refs.
func TaskRef(planSlug, taskSlug string) string { return planSlug + ":" + taskSlug }

// SplitTaskRef splits "plan-b:1.1" into the plan's slug and the task's; ok is false for anything
// else, such as the older "plan-b 1.1".
func SplitTaskRef(s string) (planSlug, taskSlug string, ok bool) {
	planSlug, taskSlug, ok = strings.Cut(s, ":")
	if !ok || planSlug == "" || taskSlug == "" || strings.ContainsAny(s, " \t\n") || strings.Contains(taskSlug, ":") {
		return "", "", false
	}
	return planSlug, taskSlug, true
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
