package activity

import (
	"cmp"
	"slices"

	"gad/internal/store"
)

// Subject is one kind of thing that an entry changed, and how, for the Activity page's Subject and Change columns
// : "Task" and "Update", and how many such rows.
type Subject struct {
	Subject string `json:"subject"`
	Change  string `json:"change"`
	Count   int    `json:"count"`
}

// The subjects, most telling first: an entry that added a plan and its tasks is about the plan.
var subjectOrder = []string{
	"Plan", "Phase", "Task", "To-do", "Question", "Action", "Dependency", "Blocker", "File", "Comment", "Work log", "Section", "Note",
}

// The changes, most telling first.
var changeOrder = []string{"Create", "Delete", "Update", "Link", "Unlink", "Undo", "Recorded"}

// Subjects says what rows amount to, as subjects and changes with how many rows of each, most telling first. A row
// that ties two things together (a link, a task's file, what waits on a blocker) is a Link or an Unlink of the thing
// it's from, and comes after what changed the things themselves: gad rewrites a plan's links on many a save.
func Subjects(rows []store.ActivityRow) []Subject {
	var out []Subject
	for _, r := range rows {
		subject, change := subjectOf(r)
		if subject == "" {
			continue
		}
		if i := slices.IndexFunc(out, func(s Subject) bool { return s.Subject == subject && s.Change == change }); i >= 0 {
			out[i].Count++
		} else {
			out = append(out, Subject{subject, change, 1})
		}
	}
	rank := func(of []string, s string) int {
		if i := slices.Index(of, s); i >= 0 {
			return i
		}
		return len(of)
	}
	slices.SortStableFunc(out, func(a, b Subject) int {
		tie := func(s Subject) bool { return s.Change == "Link" || s.Change == "Unlink" }
		return cmp.Or(compareBool(tie(a), tie(b)), cmp.Compare(rank(subjectOrder, a.Subject), rank(subjectOrder, b.Subject)),
			cmp.Compare(rank(changeOrder, a.Change), rank(changeOrder, b.Change)))
	})
	return out
}

// subjectOf names what a row is and what happened to it; "" for a row that came and went within the entry.
func subjectOf(r store.ActivityRow) (subject, change string) {
	row := r.After
	switch {
	case r.Before == nil && r.After == nil:
		return "", ""
	case r.Before == nil:
		change = "Create"
	case r.After == nil:
		change, row = "Delete", r.Before
	default:
		change = "Update"
	}
	tie := func(of string) (string, string) {
		switch change {
		case "Create":
			return of, "Link"
		case "Delete":
			return of, "Unlink"
		}
		return of, change
	}
	switch r.Entity {
	case "plans":
		return "Plan", change
	case "phases":
		return "Phase", change
	case "tasks":
		if str(row, "kind") == "todo" {
			return "To-do", change
		}
		return "Task", change
	case "blockers", "questions":
		switch str(row, "kind") {
		case "user_action":
			return "Action", change
		case "task":
			return "Dependency", change
		case "external":
			return "Blocker", change
		}
		return "Question", change
	case "blocker_waits":
		return tie("Dependency")
	case "links":
		if row["from_task_id"] != nil {
			return tie("Task")
		}
		return tie("Plan")
	case "artifacts":
		return "File", change
	case "artifact_tasks":
		return tie("File")
	case "comments":
		return "Comment", change
	case "notes":
		switch str(row, "kind") { // a note before the release that gave each its own table
		case "log":
			return "Work log", change
		case "background", "instructions":
			return "Section", change
		}
		return "Note", change
	case "work_log":
		return "Work log", change
	case "plan_sections": // Project Background or Agent Instructions
		return "Section", change
	}
	return r.Entity, change
}

// As is the subjects with each change said as change, such as Undo for an entry that undid others.
func As(subjects []Subject, change string) []Subject {
	out := make([]Subject, 0, len(subjects))
	for _, s := range subjects {
		if i := slices.IndexFunc(out, func(o Subject) bool { return o.Subject == s.Subject }); i >= 0 {
			out[i].Count += s.Count
			continue
		}
		out = append(out, Subject{s.Subject, change, s.Count})
	}
	return out
}

// compareBool sorts false before true.
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}
