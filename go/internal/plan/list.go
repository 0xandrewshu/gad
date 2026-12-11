package plan

import (
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// List is the document `gad plans list` prints: plan headers only, no phases or tasks. Its JSON
// contract is schema/plans.v1.json.
type List struct {
	Plans []StoredPlan `json:"plans"`
}

// StoredPlan is a plan header as `gad plans list` prints it (plan.v1.json#/$defs/storedPlan): its
// fields, then four read-only ones. UpdatedAt is when the plan or any of its rows last changed
// (RFC 3339, UTC); Counts counts its Task List rows by status; OpenBlockers
// counts what its tasks wait on now, as `gad blockers list <plan> --open` lists; Stale says UpdatedAt is at least
// plans.stale_after_days (or --stale-days) old. `plans update` accepts and ignores them all, so
// an item still goes back in as a header.
type StoredPlan struct {
	Plan
	Repo         *string    `json:"repo"` // the git repo it was first stored from, with its branch and checkout
	Branch       *string    `json:"branch"`
	Worktree     *string    `json:"worktree"`
	UpdatedAt    string     `json:"updated_at"`
	Counts       TaskCounts `json:"counts"`
	OpenBlockers int        `json:"open_blockers"`
	Stale        bool       `json:"stale"`
	CopyOf       *string    `json:"copy_of,omitempty"` // the slug of the plan it's a copy of (gad plans copy)
}

// MarkStale sets each plan's Stale: whether its UpdatedAt is at least days × 24 hours before now.
// That's elapsed time, so the time zone doesn't matter.
func MarkStale(plans []StoredPlan, now time.Time, days int) error {
	for i, p := range plans {
		t, err := time.Parse(time.RFC3339Nano, p.UpdatedAt)
		if err != nil {
			return fmt.Errorf("plan %s: updated_at %q: %w", p.Slug, p.UpdatedAt, err)
		}
		// Compare whole days: days as a Duration overflows above about 106,000.
		age := now.Sub(t)
		plans[i].Stale = age >= 0 && int(age/(24*time.Hour)) >= days
	}
	return nil
}

// TaskCounts counts a plan's tasks of kind task (Future to-dos aren't counted) by status. Done is
// Completed plus Skipped, as /plans-clean counts progress; Total is every task.
type TaskCounts struct {
	Todo       int `json:"todo"`
	InProgress int `json:"in_progress"`
	Completed  int `json:"completed"`
	Skipped    int `json:"skipped"`
	Paused     int `json:"paused"`
	Blocked    int `json:"blocked"`
	Total      int `json:"total"`
	Done       int `json:"done"`
}

// Add counts n tasks with status s. An unknown status counts toward Total only.
func (c *TaskCounts) Add(s Status, n int) {
	switch s {
	case StatusTodo:
		c.Todo += n
	case StatusInProgress:
		c.InProgress += n
	case StatusCompleted:
		c.Completed += n
	case StatusSkipped:
		c.Skipped += n
	case StatusPaused:
		c.Paused += n
	case StatusBlocked:
		c.Blocked += n
	}
	c.Total += n
	c.Done = c.Completed + c.Skipped
}

// StoredTask is a task as stored: its fields, then its row's timestamps (RFC 3339, UTC). Its JSON
// contract is plan.v1.json#/$defs/storedTask. Plan documents hold plain Tasks, without them.
type StoredTask struct {
	Task
	CreatedAt string    `json:"created_at"`
	UpdatedAt string    `json:"updated_at"`
	WorkedIn  *WorkedIn `json:"worked_in,omitempty"` // a finished task's or one in progress's; nil for the others
}

// WorkedIn is where a task was finished, or for one in progress where it was started: the change that gave it that status,
// or where someone recorded it was worked (Recorded). A task finished before gad kept workspaces has no branch, and one
// finished before it kept commits none either; nor has one stored already finished, by an import or a copy.
type WorkedIn struct {
	At        string   `json:"at"`                // when
	Session   string   `json:"session"`           // who; "" when not known
	Host      string   `json:"host"`              // the machine; "" when not known
	Directory string   `json:"directory"`         // the checkout, home written as ~; "" when not known
	Branch    *string  `json:"branch"`            // null on a detached HEAD, outside a git repo, or when not known
	Commit    *string  `json:"commit"`            // the commit that has the work; null when not known or with --no-code
	Machine   *Machine `json:"machine,omitempty"` // the machine it was done on; left out when not known
	// Recorded says someone recorded it with gad tasks update, for work gad didn't see: it has no session or commit,
	// and At is when the work was done ("" when not known). Left out when false.
	Recorded bool `json:"recorded,omitempty"`
}

// Machine names a machine that runs gad: its ID, and its name now.
type Machine struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TaskList is the document `gad tasks list` prints: tasks in plan order, or in the order a bulk
// command was given them. Its JSON contract is schema/tasks.v1.json.
type TaskList struct {
	Tasks []StoredTask `json:"tasks"`
}

// TaskDocument is the document `gad tasks get`, `create` and `update` print: one task. Its JSON
// contract is schema/task.v1.json.
type TaskDocument struct {
	Task StoredTask `json:"task"`
}

// EncodeList writes l like Encode does: indented, trailing newline, HTML characters as-is.
func EncodeList(w io.Writer, l List) error {
	if l.Plans == nil {
		l.Plans = []StoredPlan{}
	}
	return encodeJSON(w, l)
}

// EncodeTaskList writes l like Encode does.
func EncodeTaskList(w io.Writer, l TaskList) error {
	if l.Tasks == nil {
		l.Tasks = []StoredTask{}
	}
	return encodeJSON(w, l)
}

// EncodeTask writes d like Encode does.
func EncodeTask(w io.Writer, d TaskDocument) error {
	return encodeJSON(w, d)
}

func encodeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// StoredPhase is a phase as stored: its fields, then its row's timestamps (RFC 3339, UTC). Its
// JSON contract is plan.v1.json#/$defs/storedPhase.
type StoredPhase struct {
	Phase
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// PhaseList is the document `gad phases list` prints (schema/phases.v1.json).
type PhaseList struct {
	Phases []StoredPhase `json:"phases"`
	// Tasks is set only by `gad phases delete --force`: the tasks deleted with their phases.
	Tasks []StoredTask `json:"tasks,omitempty"`
}

// PhaseDocument is the document `gad phases get`, `create` and `update` print: one phase
// (schema/phase.v1.json).
type PhaseDocument struct {
	Phase StoredPhase `json:"phase"`
}

// EncodePhaseList writes l like Encode does.
func EncodePhaseList(w io.Writer, l PhaseList) error {
	if l.Phases == nil {
		l.Phases = []StoredPhase{}
	}
	return encodeJSON(w, l)
}

// EncodePhase writes d like Encode does.
func EncodePhase(w io.Writer, d PhaseDocument) error {
	return encodeJSON(w, d)
}

// StoredNote is a note as stored: its fields, then its row's timestamps (RFC 3339, UTC). Its JSON
// contract is plan.v1.json#/$defs/storedNote.
type StoredNote struct {
	Note
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// NoteList is the document `gad notes list` prints (schema/notes.v1.json).
type NoteList struct {
	Notes []StoredNote `json:"notes"`
}

// NoteDocument is the document `gad notes get`, `create` and `update` print: one note
// (schema/note.v1.json).
type NoteDocument struct {
	Note StoredNote `json:"note"`
}

// EncodeNoteList writes l like Encode does.
func EncodeNoteList(w io.Writer, l NoteList) error {
	if l.Notes == nil {
		l.Notes = []StoredNote{}
	}
	return encodeJSON(w, l)
}

// EncodeNote writes d like Encode does.
func EncodeNote(w io.Writer, d NoteDocument) error {
	return encodeJSON(w, d)
}

// StoredBlocker is a blocker as stored (schema/blocker.v1.json): its fields, its row's
// timestamps, and two read-only fields: open (by the rule of the open_blockers view) and task_ref,
// "<plan-slug>:<task-slug>" of the blocked task, so a list across plans names it. For a user kind that's the blocker's
// own name, "<plan-slug>:B1".
type StoredBlocker struct {
	Blocker
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	Status    string `json:"status"` // not_ready, open, ready, review, done or dropped: whose turn it is
	Step      string `json:"step"`   // open: failed; ready and review: clarify or changes for a send-back; else ""
	Open      bool   `json:"open"`
	TaskRef   string `json:"task_ref"`
	// The user kinds, as IDs: the tasks that the blocker holds up, in any plan, and the tasks and blockers it waits on.
	Holds   []string `json:"holds,omitempty"`
	WaitsOn []string `json:"waits_on,omitempty"`
}

// BlockerList is the document `gad blockers list` prints (schema/blockers.v1.json).
type BlockerList struct {
	Blockers []StoredBlocker `json:"blockers"`
}

// BlockerDocument is one blocker, as `gad blockers get`, `create` and `update` print it.
type BlockerDocument struct {
	Blocker StoredBlocker `json:"blocker"`
}

// StoredLink is a link as stored (schema/link.v1.json): its fields, its row's timestamps, and
// from_ref, read-only: "<plan-slug>" or "<plan-slug>:<task-slug>" of where it starts, so a
// link listed from its target names its source.
type StoredLink struct {
	Link
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	FromRef   string `json:"from_ref"`
}

// LinkList is the document `gad links list` prints (schema/links.v1.json).
type LinkList struct {
	Links []StoredLink `json:"links"`
}

// LinkDocument is one link, as `gad links get`, `create` and `update` print it.
type LinkDocument struct {
	Link StoredLink `json:"link"`
}

// EncodeBlockers writes one blocker as a BlockerDocument, or several (or list) as a BlockerList.
func EncodeBlockers(w io.Writer, bs []StoredBlocker, list bool) error {
	if !list && len(bs) == 1 {
		return encodeJSON(w, BlockerDocument{bs[0]})
	}
	if bs == nil {
		bs = []StoredBlocker{}
	}
	return encodeJSON(w, BlockerList{bs})
}

// EncodeLinks writes one link as a LinkDocument, or several (or list) as a LinkList.
func EncodeLinks(w io.Writer, ls []StoredLink, list bool) error {
	if !list && len(ls) == 1 {
		return encodeJSON(w, LinkDocument{ls[0]})
	}
	if ls == nil {
		ls = []StoredLink{}
	}
	return encodeJSON(w, LinkList{ls})
}

// NextTask is the document `gad tasks next` prints (schema/next.v1.json): the task to work on
// next under the plan's rule, or null when none is ready, and the open tasks it passed over. When there's a
// reply of the user's to review first, that's in Question and Task is null.
type NextTask struct {
	Task     *StoredTask    `json:"task"`
	Question *StoredBlocker `json:"question"`
	Skipped  []SkippedTask  `json:"skipped"`
}

// SkippedTask is a task `tasks next` passed over: reason "paused" (⏸️), "blocked" (🚫, or an
// open blocker) or "started" (⌛ by another session), with its open blockers.
type SkippedTask struct {
	Task     StoredTask      `json:"task"`
	Reason   string          `json:"reason"`
	Blockers []StoredBlocker `json:"blockers"`
	Run      *OthersRun      `json:"run,omitempty"`
}

// OthersRun is another session's start on a task that isn't finished. What isn't known is left out.
type OthersRun struct {
	Session     string `json:"session"`
	Directory   string `json:"directory,omitempty"`
	Branch      string `json:"branch,omitempty"`
	StartedAt   string `json:"started_at"`
	LastWriteAt string `json:"last_write_at,omitempty"` // when that session last wrote to the plan
}

// NextAll is the document `gad tasks next` prints with no plan ID (schema/next-all.v1.json): one
// NextTask per plan, in `plans list` order.
type NextAll struct {
	Plans []PlanNext `json:"plans"`
}

// PlanNext is one plan's pick: the plan's ID and slug, then its NextTask's fields.
type PlanNext struct {
	PlanID string `json:"plan_id"`
	Slug   string `json:"slug"`
	NextTask
}

// EncodeNextAll writes a like Encode does.
func EncodeNextAll(w io.Writer, a NextAll) error {
	if a.Plans == nil {
		a.Plans = []PlanNext{}
	}
	for i := range a.Plans {
		if a.Plans[i].Skipped == nil {
			a.Plans[i].Skipped = []SkippedTask{}
		}
		for j := range a.Plans[i].Skipped {
			if a.Plans[i].Skipped[j].Blockers == nil {
				a.Plans[i].Skipped[j].Blockers = []StoredBlocker{}
			}
		}
	}
	return encodeJSON(w, a)
}

// EncodeNextTask writes n like Encode does.
func EncodeNextTask(w io.Writer, n NextTask) error {
	if n.Skipped == nil {
		n.Skipped = []SkippedTask{}
	}
	for i := range n.Skipped {
		if n.Skipped[i].Blockers == nil {
			n.Skipped[i].Blockers = []StoredBlocker{}
		}
	}
	return encodeJSON(w, n)
}

// StoredArtifact is an artifact as stored (schema/artifact.v1.json): its fields, its row's
// timestamps, and its label, which is read-only.
type StoredArtifact struct {
	Artifact
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	LabelText string `json:"label"` // Label: "Note 1"
}

// ArtifactList is the document `gad artifacts list` prints (schema/artifacts.v1.json).
type ArtifactList struct {
	Artifacts []StoredArtifact `json:"artifacts"`
}

// ArtifactDocument is one artifact, as `gad artifacts get`, `create` and `update` print it.
type ArtifactDocument struct {
	Artifact StoredArtifact `json:"artifact"`
}

// EncodeArtifacts writes one artifact as an ArtifactDocument, or several (or list) as an ArtifactList.
func EncodeArtifacts(w io.Writer, as []StoredArtifact, list bool) error {
	if !list && len(as) == 1 {
		return encodeJSON(w, ArtifactDocument{as[0]})
	}
	if as == nil {
		as = []StoredArtifact{}
	}
	return encodeJSON(w, ArtifactList{as})
}
