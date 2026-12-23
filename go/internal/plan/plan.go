// Package plan holds the plan document every gad command reads and writes, and the rules that
// make one valid. The JSON contract is schema/plan.v1.json.
package plan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"

	"gad/schema"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Document is the top-level JSON object. It's flat: the plan, its phases, tasks, notes, blockers,
// links and artifacts sit side by side, and each points to its parents by plan_id (and phase_id, task_id), as
// the database rows do. Array order is the display order.
type Document struct {
	Plan      Plan       `json:"plan"`
	Phases    []Phase    `json:"phases"`
	Tasks     []Task     `json:"tasks"`
	Notes     []Note     `json:"notes"`
	Blockers  []Blocker  `json:"blockers"`
	Waits     []Wait     `json:"waits"` // what waits on a blocker of the user, and what one waits on
	Links     []Link     `json:"links"`
	Artifacts []Artifact `json:"artifacts"`
}

// Plan is a plan's header.
type Plan struct {
	ID        string  `json:"id"`
	Slug      string  `json:"slug"`
	Title     string  `json:"title"`
	Objective *string `json:"objective"`
	CreatedAt *string `json:"created_at"` // YYYY-MM-DD
	// Status is where the plan is in its life. The markdown has no
	// line for it, so a document read from a file leaves it "": a save then keeps the stored
	// status, or makes a new plan active. Loaded plans always have it.
	Status PlanStatus `json:"status,omitempty"`
	// Tags are short labels agents give the plan, which the Plans page filters by: each
	// matches TagRule, sorted and each once (SortTags). A document left without them (nil) keeps the stored ones, as it
	// does the status: plans update, plans tag, and a markdown header's **Tags** line set them. Left out when none.
	Tags []string `json:"tags,omitempty"`
	// Priority is how much the plan matters beside the others, for the user and agents to
	// read: it doesn't change which plan an agent takes. A document left without it ("") keeps the stored one, as it
	// does the status, and a new plan is PriorityMedium: plans update, and a markdown header's **Priority** line, set
	// it. Loaded plans always have it.
	Priority Priority `json:"priority,omitempty"`
	// Review is when the user and an AI last reviewed the plan, with how many changes to its text came after each.
	// Read-only, like a list item's counts: a stored plan's list (gad plans list, the Plans page) fills it, a save ignores it, and gad plans review sets the
	// times. nil in a plan document.
	Review *Review `json:"review,omitempty"`
}

// Review is a plan's review times. A time is nil when that review never happened, and its count is then 0.
// Nothing waits on a review: it's shown only.
type Review struct {
	HumanAt      *string `json:"human_at"`            // when the user last marked the plan reviewed (RFC 3339, UTC)
	HumanChanges int     `json:"changes_since_human"` // changes to the plan's text since then
	AIAt         *string `json:"ai_at"`               // when an AI review last finished
	AIModel      *string `json:"ai_model"`            // that review's model, as gad names it ("opus_5.5")
	AIChanges    int     `json:"changes_since_ai"`    // changes to the plan's text since then
}

// ReviewFilters are plans list's --review values: never reviewed by the user, changed since their review, or not.
var ReviewFilters = []string{"none", "changed", "current"}

// Matches reports whether a plan with review r passes plans list's --review filter f.
func (r *Review) Matches(f string) bool {
	switch {
	case f == "":
		return true
	case r == nil || r.HumanAt == nil:
		return f == "none"
	case r.HumanChanges > 0:
		return f == "changed"
	default:
		return f == "current"
	}
}

// TagRule is what a tag may be: lower-case letters, digits and hyphens, 1 to 32 characters, starting with a letter
// or digit.
var TagRule = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// SortTags returns tags sorted, each once; nil when there are none.
func SortTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	out := slices.Clone(tags)
	slices.Sort(out)
	return slices.Compact(out)
}

// EditTags returns tags with add put on and remove taken off (remove wins over add), sorted, each once; nil when none
// are left.
func EditTags(tags, add, remove []string) []string {
	out := append(slices.Clone(tags), add...)
	return SortTags(slices.DeleteFunc(out, func(t string) bool { return slices.Contains(remove, t) }))
}

// TagProblem says what's wrong with a tag, or "" when it's a good one.
func TagProblem(tag string) string {
	if TagRule.MatchString(tag) {
		return ""
	}
	return fmt.Sprintf("tag %q isn't 1 to 32 lower-case letters, digits and hyphens, starting with a letter or digit", tag)
}

// PlanStatus is a plan's status: active while it's worked, paused while it's set aside but still open, and completed
// or archived once /plan-complete has closed it. Ask Closed or Worked
// rather than comparing with PlanActive, so that each check says which of the two it means for a paused plan.
type PlanStatus string

const (
	PlanActive    PlanStatus = "active"
	PlanPaused    PlanStatus = "paused"
	PlanCompleted PlanStatus = "completed"
	PlanArchived  PlanStatus = "archived"
)

// PlanStatuses lists the plan statuses, for messages.
var PlanStatuses = []PlanStatus{PlanActive, PlanPaused, PlanCompleted, PlanArchived}

// Valid reports whether s is a plan status.
func (s PlanStatus) Valid() bool { return slices.Contains(PlanStatuses, s) }

// Closed reports whether the plan is done with: completed, or archived with tasks still open. A paused plan isn't: its
// questions still take answers, which go to agents as on an active plan, and its file still belongs in plans/.
func (s PlanStatus) Closed() bool { return s == PlanCompleted || s == PlanArchived }

// Worked reports whether agents work the plan now: active, or "" for a document read from a file, which has no status
// line and is active once saved. A paused plan isn't: it's left off the Blockers page and the lists of work, and no task of it
// starts. Its questions aren't held: what the user answers on it goes to agents as on an active plan.
func (s PlanStatus) Worked() bool { return s == PlanActive || s == "" }

// Phase is a phase row of the Task List.
type Phase struct {
	ID     string `json:"id"`
	PlanID string `json:"plan_id"`
	Slug   string `json:"slug"`
	Title  string `json:"title"`
}

// Task is a row of the Task List (kind task or decision), or an item of Future to-dos (kind todo),
// which has no phase.
type Task struct {
	ID       string   `json:"id"`
	PlanID   string   `json:"plan_id"`
	PhaseID  NullID   `json:"phase_id"`
	Slug     string   `json:"slug"`
	Title    string   `json:"title"`
	Kind     TaskKind `json:"kind"`
	Status   Status   `json:"status"`
	Priority Priority `json:"priority"`
	Comments *string  `json:"comments"`

	// The task's Task Breakdown fields, as markdown, when its entry is one task with only the
	// labelled fields. nil when the
	// label isn't there; never "". Left out of the JSON when nil. A todo has none.
	Design        *string `json:"design,omitempty"`
	RelevantFiles *string `json:"relevant_files,omitempty"`
	Unknowns      *string `json:"unknowns,omitempty"`
	Verification  *string `json:"verification,omitempty"`
}

// FieldNames are the Task Breakdown fields' JSON names, in the order they render.
var FieldNames = []string{"design", "relevant_files", "unknowns", "verification"}

// Fields returns the task's Task Breakdown fields in FieldNames order.
func (t Task) Fields() []*string {
	return []*string{t.Design, t.RelevantFiles, t.Unknowns, t.Verification}
}

// HasFields reports whether any Task Breakdown field is set.
func (t Task) HasFields() bool {
	for _, f := range t.Fields() {
		if f != nil {
			return true
		}
	}
	return false
}

// TaskKind says whether a task is work for an agent or a to-do.
type TaskKind string

const (
	KindTask TaskKind = "task" // a row of the Task List, under a phase
	KindTodo TaskKind = "todo" // an item of Future to-dos, under no phase
)

// Valid reports whether k is one of the TaskKind constants.
func (k TaskKind) Valid() bool { return k == KindTask || k == KindTodo }

// InTaskList reports whether k is a row of the Task List, under a phase: anything but a to-do.
func (k TaskKind) InTaskList() bool { return k != KindTodo }

// Or returns k, or task when k is empty: a Task built in Go without a kind is a Task List row.
func (k TaskKind) Or() TaskKind {
	if k == "" {
		return KindTask
	}
	return k
}

// MarshalJSON writes an empty kind as task.
func (k TaskKind) MarshalJSON() ([]byte, error) { return json.Marshal(string(k.Or())) }

// Note is a block of a plan's text: a section heading, a Task Breakdown entry, a Work Log entry,
// a paragraph of background. Its kind says which section it renders in, and it renders as its
// title (an H3 heading, or the H2 for a section note) followed by its body.
type Note struct {
	ID     string   `json:"id"`
	PlanID string   `json:"plan_id"`
	TaskID NullID   `json:"task_id"`
	Slug   string   `json:"slug"`
	Title  string   `json:"title"`
	Kind   NoteKind `json:"kind"`
	Body   string   `json:"body"`
}

// NoteKind says which section of the markdown a note renders in.
type NoteKind string

const (
	NoteSection      NoteKind = "section"         // an H2 heading; for a section gad doesn't know, its whole body too
	NoteHeader       NoteKind = "header"          // text between the objective and the first H2 (the **Created** list)
	NoteWorkflow     NoteKind = "workflow"        // ## Task Update Workflow, from before gad wrote its own in every plan; no longer shown
	NoteInstructions NoteKind = "instructions"    // ## Agent Instructions: the plan's own rules for agents, shown first
	NoteTaskIntro    NoteKind = "task_list_intro" // text in ## Task List before the table
	NoteTaskList     NoteKind = "task_list"       // text in ## Task List after the table
	NoteBackground   NoteKind = "background"      // ## Project Background
	NoteBreakdown    NoteKind = "breakdown"       // ## Task Breakdown
	NoteLog          NoteKind = "log"             // ## Work Log
	NoteAdditional   NoteKind = "additional"      // ## Additional Notes, from before a plan's notes were artifacts; no longer written
	NoteTodos        NoteKind = "todos"           // ## Future to-dos text that isn't a checklist item
)

// NoteKinds lists the note kinds in the order their sections render by default.
var NoteKinds = []NoteKind{
	NoteSection, NoteHeader, NoteWorkflow, NoteInstructions, NoteTaskIntro, NoteTaskList, NoteBackground, NoteBreakdown,
	NoteLog, NoteAdditional, NoteTodos,
}

// KeptNoteKinds are the kinds of note a plan keeps as text: Agent Instructions, Project Background and the Work Log.
// The other kinds are what a markdown file has that gad writes itself (headings, intros) or that belongs in a note
// artifact; a save refuses them.
var KeptNoteKinds = []NoteKind{NoteInstructions, NoteBackground, NoteLog}

// Kept reports whether a plan keeps notes of kind k (KeptNoteKinds).
func (k NoteKind) Kept() bool { return slices.Contains(KeptNoteKinds, k) }

// Valid reports whether k is one of the NoteKind constants.
func (k NoteKind) Valid() bool { return slices.Contains(NoteKinds, k) }

// NullID is an optional reference to another row's ID: "" when there's none, written as null in
// JSON.
type NullID string

// MarshalJSON writes "" as null.
func (n NullID) MarshalJSON() ([]byte, error) {
	if n == "" {
		return []byte("null"), nil
	}
	return json.Marshal(string(n))
}

// UnmarshalJSON reads null as "".
func (n *NullID) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*n = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*n = NullID(s)
	return nil
}

// Status is a task's status.
type Status string

const (
	StatusTodo       Status = "todo"
	StatusInProgress Status = "in_progress"
	StatusCompleted  Status = "completed"
	StatusSkipped    Status = "skipped"
	StatusPaused     Status = "paused"
	StatusBlocked    Status = "blocked"
)

// Valid reports whether s is one of the Status constants.
func (s Status) Valid() bool {
	switch s {
	case StatusTodo, StatusInProgress, StatusCompleted, StatusSkipped, StatusPaused, StatusBlocked:
		return true
	}
	return false
}

// Done reports whether nothing waits on a task with status s: it's completed or skipped.
func (s Status) Done() bool { return s == StatusCompleted || s == StatusSkipped }

// Symbol returns the status's emoji, as the Task List shows it: ⬜ ⌛ ✅ ⏩ ⏸️ 🚫.
func (s Status) Symbol() string {
	switch s {
	case StatusTodo:
		return "⬜"
	case StatusInProgress:
		return "⌛"
	case StatusCompleted:
		return "✅"
	case StatusSkipped:
		return "⏩"
	case StatusPaused:
		return "⏸️"
	case StatusBlocked:
		return "🚫"
	}
	return string(s)
}

// Priority says how much something matters: a task, a plan, a blocker or a request. Each is PriorityMedium until
// someone changes it.
type Priority string

const (
	PriorityHighest Priority = "highest"
	PriorityHigh    Priority = "high"
	PriorityMedium  Priority = "medium"
	PriorityLow     Priority = "low"
	PriorityLowest  Priority = "lowest"
)

// Priorities are the Priority constants, highest first.
var Priorities = []Priority{PriorityHighest, PriorityHigh, PriorityMedium, PriorityLow, PriorityLowest}

// PriorityNames lists them for an error: "want " + PriorityNames.
const PriorityNames = "highest, high, medium, low or lowest"

// Valid reports whether p is one of the Priority constants.
func (p Priority) Valid() bool { return slices.Contains(Priorities, p) }

// Rank orders priorities: 0 for the highest. One that isn't valid comes after the lowest.
func (p Priority) Rank() int {
	if i := slices.Index(Priorities, p); i >= 0 {
		return i
	}
	return len(Priorities)
}

// Label is p as a plan's markdown writes it: "Highest".
func (p Priority) Label() string {
	if p == "" {
		return ""
	}
	return strings.ToUpper(string(p[:1])) + string(p[1:])
}

var (
	uuidV7Re    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	phaseSlugRe = regexp.MustCompile(`^[0-9]+[A-Z]*$`)
	taskSlugRe  = regexp.MustCompile(`^[0-9]+[A-Z]*\.[0-9]+[A-Z]*$`)
	todoSlugRe  = regexp.MustCompile(`^todo-[0-9]+$`)
	// A note's, blocker's or link's slug: natural (log_task_1.2, task_1.2_plan-b:1.1,
	// related_plan_pr-12), or a placeholder before the store sets it (log-3, blocker-2).
	derivedSlugRe = regexp.MustCompile(`^[a-z][a-z_]*(_[A-Za-z0-9._:-]+|-[0-9]+)$`)
	dateRe        = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

// ValidTaskSlug reports whether slug looks like a task number: 1.1, 3.1B, 2B.3.
func ValidTaskSlug(slug string) bool { return taskSlugRe.MatchString(slug) }

// ValidPhaseSlug reports whether slug is a phase label: "1", "2B".
func ValidPhaseSlug(slug string) bool { return phaseSlugRe.MatchString(slug) }

// ValidTodoSlug reports whether slug looks like a to-do's: todo-1.
func ValidTodoSlug(slug string) bool { return todoSlugRe.MatchString(slug) }

// ValidDerivedSlug reports whether slug looks like a note's, blocker's or link's: log_task_1.2,
// log_1, task_1.2_1.1, related_plan_plan-b; or a placeholder, log-3. gad derives these
// slugs at every save (DeriveSlugs), so Validate doesn't check them; this is for references.
func ValidDerivedSlug(slug string) bool { return derivedSlugRe.MatchString(slug) }

// ValidNoteSlug reports whether slug looks like a note's: a derived slug, or the name of a section kept as one text,
// background or instructions.
func ValidNoteSlug(slug string) bool {
	return ValidDerivedSlug(slug) || slug == string(NoteBackground) || slug == string(NoteInstructions)
}

// ValidID reports whether id is a lowercase, hyphenated UUIDv7.
func ValidID(id string) bool { return uuidV7Re.MatchString(id) }

// ValidationError lists every problem Validate found.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "invalid plan document:\n  " + strings.Join(e.Problems, "\n  ")
}

// kindList is the note kinds for error messages: "section, header, …".
func kindList() string {
	parts := make([]string, len(NoteKinds))
	for i, k := range NoteKinds {
		parts[i] = string(k)
	}
	return strings.Join(parts, ", ")
}

// Validate checks the rules of schema/plan.v1.json plus the ones JSON Schema can't express: every
// plan_id is the plan's id, every task's phase_id names a phase in this document (and a todo has
// none), every note's task_id names a task in it, slugs are unique, and no ID appears twice. For
// blockers and links it checks which fields each kind uses, that the task they belong to is in
// this document, and that task blockers form no loop within it (see refs).
func (d Document) Validate() error {
	var probs []string
	add := func(format string, a ...any) { probs = append(probs, fmt.Sprintf(format, a...)) }

	seen := map[string]string{} // id -> where it was first used
	checkID := func(where, id string) {
		if !ValidID(id) {
			add("%s: id %q is not a lowercase UUIDv7", where, id)
			return
		}
		if first, ok := seen[id]; ok {
			add("%s: id %s is already used by %s", where, id, first)
			return
		}
		seen[id] = where
	}

	p := d.Plan
	checkID("plan", p.ID)
	if p.Slug == "" {
		add("plan: slug is empty")
	} else if strings.ContainsAny(p.Slug, ": \t\n\r") {
		// <plan-slug>:<slug> references split at the first colon.
		add("plan: slug %q can't contain a colon or whitespace", p.Slug)
	}
	if p.Title == "" {
		add("plan: title is empty")
	}
	if p.Status != "" && !p.Status.Valid() {
		add("plan: status %q isn't one of active, completed, archived", p.Status)
	}
	if p.CreatedAt != nil && !dateRe.MatchString(*p.CreatedAt) {
		add("plan: created_at %q is not YYYY-MM-DD", *p.CreatedAt)
	}
	if p.Priority != "" && !p.Priority.Valid() {
		add("plan: priority %q isn't one of %s", p.Priority, PriorityNames)
	}
	for _, tag := range p.Tags {
		if msg := TagProblem(tag); msg != "" {
			add("plan: %s", msg)
		}
	}

	phaseIDs := map[string]bool{}
	phaseSlugs := map[string]bool{}
	for i, ph := range d.Phases {
		where := fmt.Sprintf("phase %d (%q)", i, ph.Slug)
		checkID(where, ph.ID)
		phaseIDs[ph.ID] = true
		if ph.PlanID != p.ID {
			add("%s: plan_id %q is not the plan's id %q", where, ph.PlanID, p.ID)
		}
		if !phaseSlugRe.MatchString(ph.Slug) {
			add("%s: slug %q doesn't look like 1 or 2B", where, ph.Slug)
		}
		if phaseSlugs[ph.Slug] {
			add("%s: duplicate phase slug %q", where, ph.Slug)
		}
		phaseSlugs[ph.Slug] = true
		if ph.Title == "" {
			add("%s: title is empty", where)
		}
	}

	taskSlugs := map[string]bool{}
	taskIDs := map[string]Task{}
	for i, t := range d.Tasks {
		where := fmt.Sprintf("task %d (%q)", i, t.Slug)
		checkID(where, t.ID)
		taskIDs[t.ID] = t
		switch t.Kind.Or() {
		case KindTask:
			if !taskSlugRe.MatchString(t.Slug) {
				add("%s: slug %q doesn't look like 1.1 or 2B.3", where, t.Slug)
			}
			if !phaseIDs[string(t.PhaseID)] {
				add("%s: phase_id %q is not a phase in this document", where, t.PhaseID)
			}
		case KindTodo:
			if !todoSlugRe.MatchString(t.Slug) {
				add("%s: a todo's slug %q doesn't look like todo-1", where, t.Slug)
			}
			if t.PhaseID != "" {
				add("%s: a todo has no phase, so phase_id must be null", where)
			}
		case KindDecision:
			add("%s: %s", where, NoDecisions)
		default:
			add("%s: unknown kind %q (want task or todo)", where, t.Kind)
		}
		if taskSlugs[t.Slug] {
			add("%s: duplicate task slug %q", where, t.Slug)
		}
		taskSlugs[t.Slug] = true
		if t.PlanID != p.ID {
			add("%s: plan_id %q is not the plan's id %q", where, t.PlanID, p.ID)
		}
		if t.Title == "" {
			add("%s: title is empty", where)
		}
		if strings.Contains(t.Title, "\n") {
			add("%s: title has a line break; a title is one line (put the rest in comments)", where)
		}
		if t.Kind.InTaskList() && t.Comments != nil && strings.Contains(*t.Comments, "\n") {
			add("%s: comments has a line break; a Task List cell is one line", where)
		}
		if strings.HasPrefix(t.Title, DecisionLabel) {
			add("%s: title starts with %s; %s", where, DecisionLabel, NoDecisions)
		}
		if !t.Status.Valid() {
			add("%s: unknown status %q", where, t.Status)
		}
		if !t.Priority.Valid() {
			add("%s: unknown priority %q", where, t.Priority)
		}
		for j, f := range t.Fields() {
			if f != nil && strings.TrimSpace(*f) == "" {
				add("%s: %s is empty; use null for a field the task doesn't have", where, FieldNames[j])
			}
		}
		if t.Kind.Or() == KindTodo && t.HasFields() {
			add("%s: a todo has no Task Breakdown fields (design, relevant_files, unknowns, verification)", where)
		}
	}

	// A note's slug isn't checked: the store derives it, and ignores the document's.
	for i, n := range d.Notes {
		where := fmt.Sprintf("note %d (%q)", i, n.Slug)
		checkID(where, n.ID)
		if n.PlanID != p.ID {
			add("%s: plan_id %q is not the plan's id %q", where, n.PlanID, p.ID)
		}
		if _, ok := taskIDs[string(n.TaskID)]; n.TaskID != "" && !ok {
			add("%s: task_id %q is not a task in this document", where, n.TaskID)
		}
		if !n.Kind.Valid() {
			add("%s: unknown kind %q (want %s)", where, n.Kind, kindList())
		}
		if strings.Contains(n.Title, "\n") {
			add("%s: title has a line break; a title is one heading line", where)
		}
		if n.Kind == NoteSection && n.Title == "" {
			add("%s: a section note needs a title (its ## heading)", where)
		}
		if n.Title == "" && strings.TrimSpace(n.Body) == "" {
			add("%s: title and body are both empty", where)
		}
		// A task's Breakdown is its fields or a note's text, never both: render would write
		// both under one heading, and parse would read it all back as text.
		if t, ok := taskIDs[string(n.TaskID)]; ok && n.Kind == NoteBreakdown && t.HasFields() && strings.TrimSpace(n.Body) != "" {
			add("%s: task %q has Task Breakdown fields and this Breakdown note has text; move the text into the fields, or the fields into the note", where, t.Slug)
		}
	}

	d.refs(add, checkID, taskIDs)
	d.artifacts(add, checkID, taskIDs)

	if len(probs) > 0 {
		return &ValidationError{Problems: probs}
	}
	return nil
}

var (
	compiledOnce sync.Once
	compiled     *jsonschema.Schema
	compileErr   error
)

func planSchema() (*jsonschema.Schema, error) {
	compiledOnce.Do(func() { compiled, compileErr = schema.Compile("plan.v1.json") })
	return compiled, compileErr
}

// ErrNotJSON is returned (wrapped) by Decode when the input isn't JSON at all.
var ErrNotJSON = errors.New("input is not JSON")

var oldResolvedAt = regexp.MustCompile(`"cleared_at"(\s*:)`)

// RenameOldFields gives fields of a document's JSON the names they have now. The sync files beside each plan
// were written by the gad before this one. (A quote inside a string is escaped, so only a key matches.)
func RenameOldFields(data []byte) []byte {
	// oldDates goes before oldDecisions, which reads the document strictly and so gives up on a not_before field.
	return oldDecisions(oldDates(oldUserBlockers(oldResolvedAt.ReplaceAll(data, []byte(`"resolved_at"$1`)))))
}

var oldNotBefore = regexp.MustCompile(`"not_before"\s*:`)

// oldDates reads a document written by an earlier gad, whose blockers each had not_before (null but for kind
// date): it drops the field, and turns a date blocker into an external one titled "Not before <date>", as the migration
// does. Data it can't read is returned as it is, for the caller to report.
func oldDates(data []byte) []byte {
	if !oldNotBefore.Match(data) {
		return data
	}
	var doc map[string]json.RawMessage
	var blockers []map[string]any
	if json.Unmarshal(data, &doc) != nil || json.Unmarshal(doc["blockers"], &blockers) != nil {
		return data
	}
	for _, b := range blockers {
		if date, ok := b["not_before"].(string); ok && b["kind"] == "date" {
			b["kind"], b["title"] = string(BlockerExternal), "Not before "+date
		}
		delete(b, "not_before")
	}
	var err error
	if doc["blockers"], err = json.Marshal(blockers); err != nil {
		return data
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return data
	}
	return out
}

var oldUserKind = regexp.MustCompile(`"kind"\s*:\s*"user"`)

// oldUserBlockers turns blockers of the old kind user, a line of text on one task, into actions that the task waits on.
// Data it can't read is returned as it is, for the caller to report.
func oldUserBlockers(data []byte) []byte {
	if !oldUserKind.Match(data) {
		return data
	}
	var doc map[string]json.RawMessage
	var blockers, waits []map[string]any
	if json.Unmarshal(data, &doc) != nil || json.Unmarshal(doc["blockers"], &blockers) != nil {
		return data
	}
	if w, ok := doc["waits"]; ok && json.Unmarshal(w, &waits) != nil {
		return data
	}
	found := false
	for _, b := range blockers {
		id, _ := b["id"].(string)
		if b["kind"] != "user" || !ValidID(id) {
			continue
		}
		found = true
		waits = append(waits, map[string]any{
			"id": OldWaitID(id), "plan_id": b["plan_id"], "task_id": b["task_id"], "blocker_id": nil,
			"blocking_task_id": nil, "blocking_blocker_id": id,
		})
		b["kind"], b["task_id"], b["slug"] = string(BlockerAction), nil, ""
	}
	if !found {
		return data
	}
	var err1, err2 error
	doc["blockers"], err1 = json.Marshal(blockers)
	doc["waits"], err2 = json.Marshal(waits)
	out, err := json.Marshal(doc)
	if errors.Join(err1, err2, err) != nil {
		return data
	}
	return out
}

// Decode reads one document, checks it against schema/plan.v1.json (which catches missing and
// misspelled fields), decodes it, and runs Validate.
func Decode(r io.Reader) (Document, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return Document{}, err
	}
	if !json.Valid(data) {
		return Document{}, ErrNotJSON
	}
	data = RenameOldFields(data)
	s, err := planSchema()
	if err != nil {
		return Document{}, fmt.Errorf("compile schema: %w", err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return Document{}, err
	}
	if err := s.Validate(inst); err != nil {
		return Document{}, fmt.Errorf("does not match schema/plan.v1.json: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var d Document
	if err := dec.Decode(&d); err != nil {
		return Document{}, err
	}
	d.defaults()
	if err := d.Validate(); err != nil {
		return Document{}, err
	}
	return d, nil
}

// Encode writes d as indented JSON with a trailing newline. The output is the same for the same
// document every time. HTML characters (<, >, &) are written as-is, since cells hold markdown.
func Encode(w io.Writer, d Document) error {
	if d.Phases == nil {
		d.Phases = []Phase{}
	}
	if d.Tasks == nil {
		d.Tasks = []Task{}
	}
	if d.Notes == nil {
		d.Notes = []Note{}
	}
	if d.Blockers == nil {
		d.Blockers = []Blocker{}
	}
	if d.Waits == nil {
		d.Waits = []Wait{}
	}
	if d.Links == nil {
		d.Links = []Link{}
	}
	d.Artifacts = withTaskIDs(d.Artifacts)
	return encodeJSON(w, d)
}

// defaults fills what input may leave out: a task's kind is task, and notes, blockers, links and
// artifacts are none.
func (d *Document) defaults() {
	for i := range d.Tasks {
		if d.Tasks[i].Kind == "" {
			d.Tasks[i].Kind = KindTask
		}
	}
	if d.Notes == nil {
		d.Notes = []Note{}
	}
	if d.Blockers == nil {
		d.Blockers = []Blocker{}
	}
	if d.Waits == nil {
		d.Waits = []Wait{}
	}
	if d.Links == nil {
		d.Links = []Link{}
	}
	d.Artifacts = withTaskIDs(d.Artifacts)
}

// withTaskIDs returns a copy of as with every nil list empty, so JSON has [] and never null.
func withTaskIDs(as []Artifact) []Artifact {
	out := append([]Artifact{}, as...)
	for i := range out {
		if out[i].TaskIDs == nil {
			out[i].TaskIDs = []string{}
		}
	}
	return out
}

// LogBulletTaskRe matches a Work Log bullet that names its task in a bold lead, "- **1.1**: …";
// the parser links such a bullet to the task without a heading.
var LogBulletTaskRe = regexp.MustCompile(`^[-*+] \*\*([0-9]+[A-Z]*\.[0-9]+[A-Z]*)`)

// TitleLogEntries gives each Work Log note that belongs to a task but has no heading, and whose
// body doesn't name that same task in a bold lead (a lead naming another task would relink it on
// the next parse), the title "Task <slug>", so it renders under a
// "### Task 1.1" heading as a parsed entry does. Notes made by `gad notes create` are the ones
// this changes: a parsed untitled entry with a task always has the bold lead. The store runs it
// on every save.
func (d *Document) TitleLogEntries() {
	slugOf := map[string]string{}
	for _, t := range d.Tasks {
		slugOf[t.ID] = t.Slug
	}
	for i := range d.Notes {
		n := &d.Notes[i]
		if n.Kind != NoteLog || n.TaskID == "" || n.Title != "" {
			continue
		}
		s, ok := slugOf[string(n.TaskID)]
		if m := LogBulletTaskRe.FindStringSubmatch(n.Body); !ok || (m != nil && m[1] == s) {
			continue // the bold lead names its own task, which is how parse links it back
		}
		n.Title = "Task " + s
	}
}

// headerSlotLineRe matches a header line that is an **Origin** or **Related Plans** slot, and
// createdLineRe the **Created** line.
var (
	headerSlotLineRe = regexp.MustCompile(`^[-*+] \*\*(Origin|Related Plans)\*\*:`)
	createdLineRe    = regexp.MustCompile(`^[-*+] \*\*Created\*\*:`)
)

// AddHeaderSlots gives a plan that has an origin or related link (from the plan, not from a task)
// the header's **Origin** and **Related Plans** slots, when no header note has either: the two
// bare lines "- **Origin**:" and "- **Related Plans**:", after the **Created** line (or at the
// end of the first header note), in a new header note if there is none. Render fills the slots
// from the links, and Parse cuts the values off again, so the stored body keeps the bare lines.
// A plan with no such links is left alone. The store runs it on every save; Render runs it with
// IDs left empty.
func (d *Document) AddHeaderSlots(newID IDGen) {
	linked := false
	for _, l := range d.Links {
		if l.FromTaskID == "" && (l.Kind == LinkOrigin || l.Kind == LinkRelated) {
			linked = true
		}
	}
	if !linked {
		return
	}
	first, headers := -1, 0
	for i, n := range d.Notes {
		if n.Kind != NoteHeader {
			continue
		}
		headers++
		for _, l := range strings.Split(n.Body, "\n") {
			if headerSlotLineRe.MatchString(l) {
				return
			}
		}
		if first < 0 && n.Title == "" {
			first = i
		}
	}
	slots := []string{"- **Origin**:", "- **Related Plans**:"}
	if first < 0 {
		body := slots
		if d.Plan.CreatedAt != nil {
			body = append([]string{"- **Created**: " + *d.Plan.CreatedAt}, slots...)
		}
		d.Notes = append(d.Notes, Note{
			ID: newID(), PlanID: d.Plan.ID, Slug: fmt.Sprintf("header-%d", headers+1), Kind: NoteHeader,
			Body: strings.Join(body, "\n"),
		})
		return
	}
	lines := strings.Split(d.Notes[first].Body, "\n")
	at := len(lines)
	for i, l := range lines {
		if createdLineRe.MatchString(l) {
			at = i + 1
			for at < len(lines) && strings.HasPrefix(lines[at], " ") { // the item's continuation lines
				at++
			}
			break
		}
	}
	lines = append(lines[:at], append(slots, lines[at:]...)...)
	d.Notes[first].Body = strings.Join(lines, "\n")
}

// RenameHeading gives the Task Breakdown heading of a task its new title, if it had the old one. One that's different on
// purpose stays.
func (d *Document) RenameHeading(t Task, old string) {
	for i := range d.Notes {
		n := &d.Notes[i]
		if n.Kind != NoteBreakdown || string(n.TaskID) != t.ID {
			continue
		}
		if head, ok := strings.CutSuffix(n.Title, " — "+old); ok && strings.HasPrefix(head, "Task ") && !strings.Contains(head, "—") {
			n.Title = head + " — " + t.Title
		}
	}
}

// AddBreakdownHeadings gives each task that has Task Breakdown fields but no Breakdown note a
// note to carry its entry's heading, "Task 1.1 — <title>", with an empty body. The section's opening text (untitled notes with no task) stays first. The store runs it on every save; Render runs it with IDs left empty, so a document that
// never went through the store still renders its fields. It goes after the Breakdown note of the nearest earlier task that has one, or first among
// the Breakdown notes, since a section's notes keep document order. Once saved, the heading has
// an ID, so the next convert of the rendered markdown matches it instead of making a new note.
func (d *Document) AddBreakdownHeadings(newID IDGen) {
	has := map[string]bool{}
	for _, n := range d.Notes {
		if n.Kind == NoteBreakdown && n.TaskID != "" {
			has[string(n.TaskID)] = true
		}
	}
	slugOf := map[string]string{}
	for _, t := range d.Tasks {
		slugOf[t.ID] = t.Slug
	}
	for _, t := range d.Tasks {
		if !t.Kind.InTaskList() || !t.HasFields() || has[t.ID] {
			continue
		}
		n := Note{
			ID: newID(), PlanID: d.Plan.ID, TaskID: NullID(t.ID), Kind: NoteBreakdown,
			Title: "Task " + t.Slug + " — " + t.Title,
		}
		at := -1 // index of the first Breakdown note, or of the note to go after
		after := ""
		for i, o := range d.Notes {
			if o.Kind != NoteBreakdown {
				continue
			}
			if o.Title == "" && o.TaskID == "" && (at < 0 || at == i) {
				at = i + 1 // after the section's own opening text
				continue
			}
			if at < 0 {
				at = i
			}
			s, ok := slugOf[string(o.TaskID)]
			if ok && CompareSlugs(s, t.Slug) < 0 && (after == "" || CompareSlugs(s, after) >= 0) {
				at, after = i+1, s
			}
		}
		if at < 0 {
			at = len(d.Notes)
		}
		d.Notes = slices.Insert(d.Notes, at, n)
		has[t.ID] = true
	}
}

// Stamp is when a stored row was created and last updated.
type Stamp struct{ CreatedAt, UpdatedAt, Status, Step string } // Status and Step are a blocker's
