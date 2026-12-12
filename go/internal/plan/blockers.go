package plan

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Blocker is something that stops a task from starting: another task (in this plan or any other),
// the user, or something outside gad. The task is blocked while any of its blockers is
// open. What only the user can do is a blocker of its own, with a number; the document's waits say
// which tasks it holds up. Fields are in the blockers table's column order.
type Blocker struct {
	ID             string      `json:"id"`
	PlanID         string      `json:"plan_id"`
	TaskID         NullID      `json:"task_id"`          // the blocked task, in this document; null for the user kinds
	BlockingTaskID NullID      `json:"blocking_task_id"` // kind task: the task it waits on, in any plan
	Slug           string      `json:"slug"`             // task_1.2_1.1: derived by gad at every save. For the user kinds its number, B1, or 1.2 for a question that was in the Task List: "" when new, then it never changes
	Title          string      `json:"title"`            // what it waits for; "" for a task blocker
	Kind           BlockerKind `json:"kind"`
	Body           *string     `json:"body,omitempty"`           // the user kinds: the question with its options, or the steps to take, as markdown
	RelevantFiles  *string     `json:"relevant_files,omitempty"` // the user kinds: what to look at first, as markdown
	Outcome        *string     `json:"outcome"`                  // how it was resolved: a question's answer. On an open question or action, the user's reply, until a review closes it
	ResolvedAt     *string     `json:"resolved_at"`              // when someone resolved it (RFC 3339, UTC)

	// Priority is how much the blocker matters, whatever the tasks it holds up have, so that the user can rank what
	// waits on them. A document left without it ("") keeps the stored one, and a new
	// blocker is PriorityMedium. Everything in a plan that waits on one task shares that task's blocker, and so its
	// priority. Loaded blockers always have it.
	Priority Priority `json:"priority,omitempty"`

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
	BlockerTask     BlockerKind = "task"          // a task, until it's completed or skipped
	BlockerQuestion BlockerKind = "user_question" // an answer that only the user can give, until resolved
	BlockerAction   BlockerKind = "user_action"   // something only the user can do, until resolved
	BlockerExternal BlockerKind = "external"      // anything else, until resolved
)

// BlockerKinds lists the blocker kinds.
var BlockerKinds = []BlockerKind{BlockerTask, BlockerQuestion, BlockerAction, BlockerExternal}

// Valid reports whether k is one of the BlockerKind constants.
func (k BlockerKind) Valid() bool { return slices.Contains(BlockerKinds, k) }

// OnUser reports whether k waits on the user: a blocker with a number, whose tasks are in the document's waits.
func (k BlockerKind) OnUser() bool { return k == BlockerQuestion || k == BlockerAction }

// What starts the outcome of an open question that the user sent back instead of answering. The rest of the
// line is what they wrote. It stays open, and is an agent's to work on until its outcome is empty again.
const (
	MarkClarify = "Clarify:"         // the question isn't clear: rewrite it
	MarkChanges = "Request changes:" // not approved: make the changes, then ask again
	// MarkOther is "Something else instead": don't decide this, do what the note says, such as drop it because
	// another question covers it. Also on an action, the only mark one takes.
	MarkOther = "Other:"
)

// MarkDropped starts the outcome of a question or an action that's resolved because nobody needs it anymore.
const MarkDropped = "Dropped:"

// SentBack reports whether b is a question or action that the user sent back.
func (b Blocker) SentBack() bool {
	return b.ResolvedAt == nil && b.Outcome != nil && SendsBack(b.Kind, *b.Outcome)
}

// IsSendBack reports whether an outcome sends a question back. It's the one place that reads the marks.
func IsSendBack(outcome string) bool {
	return strings.HasPrefix(outcome, MarkClarify) || strings.HasPrefix(outcome, MarkChanges) || IsOther(outcome)
}

// IsOther reports whether an outcome is "Something else instead" (MarkOther).
func IsOther(outcome string) bool { return strings.HasPrefix(outcome, MarkOther) }

// SendsBack reports whether an outcome sends a blocker of this kind back: any mark on a question, and only MarkOther on
// an action, which has nothing to clarify or change.
func SendsBack(kind BlockerKind, outcome string) bool {
	switch kind {
	case BlockerQuestion:
		return IsSendBack(outcome)
	case BlockerAction:
		return IsOther(outcome)
	}
	return false
}

// Dropped reports whether b was resolved because nobody needs it anymore.
func (b Blocker) Dropped() bool {
	return b.ResolvedAt != nil && b.Outcome != nil && strings.HasPrefix(*b.Outcome, MarkDropped)
}

// UserWrote reports whether b is a question or action whose outcome is the user's words: an answer, how an action
// went, or why they sent it back.
func (b Blocker) UserWrote() bool {
	return b.Kind.OnUser() && b.Outcome != nil && !b.Dropped()
}

// Replied reports whether b is a question or action that has the user's reply, and still waits for its review.
func (b Blocker) Replied() bool {
	return b.Kind.OnUser() && b.ResolvedAt == nil && b.Outcome != nil
}

// Wait says that a task or a blocker waits on another one, where at least one of the two is a blocker of a user
// kind. (A task that waits on a task is a Blocker of kind task.) What waits is in this document, and what it waits on
// in this plan or any other. Fields are in the blocker_waits table's column order.
type Wait struct {
	ID                string `json:"id"`
	PlanID            string `json:"plan_id"`
	TaskID            NullID `json:"task_id"`             // what waits, when it's a task
	BlockerID         NullID `json:"blocker_id"`          // what waits, when it's a blocker: it isn't the user's turn yet
	BlockingTaskID    NullID `json:"blocking_task_id"`    // what it waits on, when that's a task
	BlockingBlockerID NullID `json:"blocking_blocker_id"` // what it waits on, when that's a blocker

	// BlockingRef is "<plan-slug>:<slug>" for what it waits on in another plan, and BlockingOpen whether that still
	// holds it up. Like Blocker.BlockingTaskRef, gad fills them on load, and the store looks the target up by the ref
	// when a document from markdown has no ID for it.
	BlockingRef  *string `json:"blocking_ref,omitempty"`
	BlockingOpen *bool   `json:"blocking_open,omitempty"`
	// BlockingKind is the kind of a blocker in another plan, for a question that the markdown and the page name.
	BlockingKind *BlockerKind `json:"blocking_kind,omitempty"`
}

// WaitID is the ID of a new wait, made from its two ends (an ID, or the "<plan-slug>:<slug>" of what it waits on in
// another plan). The markdown has no ID for a wait, so reading it twice has to give the same one.
func WaitID(waiting, on string) string {
	sum := sha256.Sum256([]byte(waiting + " " + on))
	h := hex.EncodeToString(sum[:])
	return waiting[:13] + "-7" + h[:3] + "-8" + h[3:6] + "-" + h[6:18]
}

// OldWaitID is the ID of the wait that a blocker of the old kind user became (migration 00009): the blocker's, with
// its last digit one higher.
func OldWaitID(blockerID string) string {
	const digits = "0123456789abcdef"
	n := len(blockerID) - 1
	i := strings.IndexByte(digits, blockerID[n])
	return blockerID[:n] + string(digits[(i+1)%16])
}

// Waiting is the ID of what waits, and On of what it waits on ("" when only BlockingRef names it).
func (w Wait) Waiting() string { return string(w.TaskID + w.BlockerID) }

// On is the ID of what w waits on.
func (w Wait) On() string { return string(w.BlockingTaskID + w.BlockingBlockerID) }

// BlockerFilesLabel starts a user blocker's relevant files in the markdown.
const BlockerFilesLabel = "**Relevant files**:"

// unfit says why text can't be the body of a user blocker, whose markdown entry ends at the next heading, or "".
func unfit(text string) string {
	fence := ""
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case fence != "":
			// A closing fence is only fence characters, at least as many as opened it (CommonMark).
			if strings.HasPrefix(t, fence) && strings.Trim(t, fence[:1]) == "" {
				fence = ""
			}
		case strings.HasPrefix(t, "```"), strings.HasPrefix(t, "~~~"):
			fence = t[:len(t)-len(strings.TrimLeft(t, t[:1]))]
		case shallowHeadingRe.MatchString(l):
			return "has a heading; use bold text, or a heading of level 4 or more"
		case strings.HasPrefix(l, BlockerFilesLabel):
			return "has a line that starts with " + BlockerFilesLabel + "; put that in relevant_files"
		}
	}
	if fence != "" { // it would run on to the end of the plan, and take what follows with it
		return "has a code block that isn't closed; close it with a matching fence"
	}
	return ""
}

// shallowHeadingRe matches a heading of level 1 to 3, which would end a user blocker's markdown entry.
var shallowHeadingRe = regexp.MustCompile(`^#{1,3}[ \t]`)

var blockerNumberRe = regexp.MustCompile(`^B[1-9][0-9]*$`)

// ValidBlockerNumber reports whether slug is the number of a blocker that waits on the user: B1.
func ValidBlockerNumber(slug string) bool { return blockerNumberRe.MatchString(slug) }

// ValidUserSlug reports whether slug can be the number of a blocker that waits on the user: B1, or the task number of
// one that was in the Task List, 1.2.
func ValidUserSlug(slug string) bool { return ValidBlockerNumber(slug) || taskSlugRe.MatchString(slug) }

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

	// Blocker and link slugs aren't checked, but for the numbers of the user kinds: the store derives the others, and
	// ignores the document's.
	numbers := map[string]bool{}
	blockers := map[string]Blocker{}
	for _, b := range d.Blockers {
		blockers[b.ID] = b
	}
	for i, b := range d.Blockers {
		where := fmt.Sprintf("blocker %d (%q)", i, b.Slug)
		checkID(where, b.ID)
		if b.PlanID != p.ID {
			add("%s: plan_id %q is not the plan's id %q", where, b.PlanID, p.ID)
		}
		if b.Kind.OnUser() {
			if b.TaskID != "" {
				add("%s: a %s blocker has no task_id; what it holds up is in waits", where, b.Kind)
			}
			if b.Slug != "" && !ValidUserSlug(b.Slug) {
				add("%s: slug %q doesn't look like B1", where, b.Slug)
			}
			for _, t := range tasks {
				if b.Slug != "" && t.Slug == b.Slug {
					add("%s: number %s is taken by task %q", where, b.Slug, t.Title)
				}
			}
			if b.Slug != "" && numbers[b.Slug] {
				add("%s: duplicate blocker number %q", where, b.Slug)
			}
			numbers[b.Slug] = true
			for _, f := range []struct {
				name string
				text *string
			}{{"body", b.Body}, {"relevant_files", b.RelevantFiles}} {
				if f.text != nil && strings.TrimSpace(*f.text) == "" {
					add("%s: %s is empty; use null when there's none", where, f.name)
				} else if f.text != nil && unfit(*f.text) != "" {
					add("%s: %s %s", where, f.name, unfit(*f.text))
				}
			}
		} else if b.Body != nil || b.RelevantFiles != nil {
			add("%s: only a blocker that waits on the user has body and relevant_files", where)
		} else if _, ok := tasks[string(b.TaskID)]; !ok {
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
			} else if b.BlockingTaskID == b.TaskID {
				add("%s: a task can't wait on itself", where)
			}
		case BlockerQuestion, BlockerAction, BlockerExternal:
			if strings.TrimSpace(b.Title) == "" {
				add("%s: %s %s blocker needs a title (what it waits for)", where, map[bool]string{true: "a", false: "an"}[b.Kind.OnUser()], b.Kind)
			}
		default:
			add("%s: unknown kind %q (want task, user_question, user_action or external)", where, b.Kind)
		}
		if b.Priority != "" && !b.Priority.Valid() {
			add("%s: unknown priority %q (want %s)", where, b.Priority, PriorityNames)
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
		if b.ResolvedAt != nil && !validTimestamp(*b.ResolvedAt) {
			add("%s: resolved_at %q is not an RFC 3339 UTC timestamp", where, *b.ResolvedAt)
		}
		if b.Kind == BlockerQuestion && b.ResolvedAt != nil && strings.TrimSpace(deref(b.Outcome)) == "" {
			add("%s: a resolved question needs its answer in outcome", where)
		}
		if b.Outcome != nil && b.ResolvedAt == nil && !b.Kind.OnUser() {
			add("%s: outcome is set but resolved_at isn't; an outcome says how it was resolved", where)
		}
	}
	d.checkWaits(add, checkID, tasks, blockers)
	if loop := d.blockerLoop(tasks, blockers); loop != "" {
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

// checkWaits checks the document's waits. What one waits on in another plan is only checked to be an ID here; the
// store checks that it exists.
func (d Document) checkWaits(add func(string, ...any), checkID func(where, id string), tasks map[string]Task, blockers map[string]Blocker) {
	once := map[[2]string]bool{}
	for i, w := range d.Waits {
		where := fmt.Sprintf("wait %d", i)
		checkID(where, w.ID)
		if w.PlanID != d.Plan.ID {
			add("%s: plan_id %q is not the plan's id %q", where, w.PlanID, d.Plan.ID)
		}
		if (w.TaskID == "") == (w.BlockerID == "") {
			add("%s: set task_id or blocker_id (what waits), and not both", where)
			continue
		}
		if _, ok := tasks[string(w.TaskID)]; w.TaskID != "" && !ok {
			add("%s: task_id %q is not a task in this document", where, w.TaskID)
		}
		if b, ok := blockers[string(w.BlockerID)]; w.BlockerID != "" && (!ok || !b.Kind.OnUser()) {
			add("%s: blocker_id %q is not a blocker in this document that waits on the user", where, w.BlockerID)
		}
		switch {
		case w.BlockingTaskID != "" && w.BlockingBlockerID != "":
			add("%s: set blocking_task_id or blocking_blocker_id (what it waits on), and not both", where)
		case w.On() == "":
			if _, _, ok := SplitTaskRef(deref(w.BlockingRef)); !ok {
				add("%s: needs blocking_task_id or blocking_blocker_id (what it waits on), or blocking_ref (\"<plan-slug>:<slug>\")", where)
			}
			continue
		case !ValidID(w.On()):
			add("%s: what it waits on, %q, is not a lowercase UUIDv7", where, w.On())
		case w.On() == w.Waiting():
			add("%s: a blocker can't wait on itself", where)
		}
		if w.TaskID != "" && w.BlockingTaskID != "" {
			add("%s: a task that waits on a task is a blocker of kind task, not a wait", where)
		}
		if b, ok := blockers[string(w.BlockingBlockerID)]; ok && !b.Kind.OnUser() {
			add("%s: blocking_blocker_id %q is a %s blocker; only one that waits on the user can be waited on", where, w.BlockingBlockerID, b.Kind)
		}
		ends := [2]string{w.Waiting(), w.On()}
		if once[ends] {
			add("%s: the same wait is there twice", where)
		}
		once[ends] = true
	}
}

// Holds returns the IDs of the document's tasks that blocker b holds up, or would if it were open, in document order.
func (d Document) Holds(b Blocker) []string {
	if !b.Kind.OnUser() {
		return []string{string(b.TaskID)}
	}
	held := map[string]bool{}
	for _, w := range d.Waits {
		if string(w.BlockingBlockerID) == b.ID && w.TaskID != "" {
			held[string(w.TaskID)] = true
		}
	}
	var out []string
	for _, t := range d.Tasks {
		if held[t.ID] {
			out = append(out, t.ID)
		}
	}
	return out
}

// blockerLoop finds a loop among what the document's tasks and blockers wait on, leaving out blockers
// that are resolved, and returns it as "plan:2.1 → plan:B1 → plan:2.1" (each waits on the next), or ""
// when there's none. What's in other plans can only close a loop through the store, which checks those.
func (d Document) blockerLoop(tasks map[string]Task, blockers map[string]Blocker) string {
	waits := map[string][]string{} // task or blocker id -> what it waits on in this document, in order
	known := func(id string) bool {
		_, isTask := tasks[id]
		b, isBlocker := blockers[id]
		return isTask || isBlocker && b.ResolvedAt == nil
	}
	for _, b := range d.Blockers {
		if b.Kind == BlockerTask && b.ResolvedAt == nil && known(string(b.BlockingTaskID)) {
			waits[string(b.TaskID)] = append(waits[string(b.TaskID)], string(b.BlockingTaskID))
		}
	}
	for _, w := range d.Waits {
		if known(w.Waiting()) && known(w.On()) {
			waits[w.Waiting()] = append(waits[w.Waiting()], w.On())
		}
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
	var ids []string // in document order, so the same loop is reported the same way
	for _, t := range d.Tasks {
		ids = append(ids, t.ID)
	}
	for _, b := range d.Blockers {
		ids = append(ids, b.ID)
	}
	for _, id := range ids {
		if state[id] != unseen {
			continue
		}
		if loop := visit(id); loop != nil {
			names := make([]string, len(loop))
			for i, id := range loop {
				slug := tasks[id].Slug
				if b, ok := blockers[id]; ok {
					slug = cmp.Or(b.Slug, b.Title) // a new one has no number yet
				}
				names[i] = TaskRef(d.Plan.Slug, slug)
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
