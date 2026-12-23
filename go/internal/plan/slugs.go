package plan

import (
	"fmt"
	"strconv"
	"strings"
)

// Natural slugs for notes, blockers and links. A slug says what a row is, not where it sits:
// log_task_1.2, task_1.2_1.1, related_plan_plan-b. The store sets every one of a plan's slugs at
// the end of each save, and the markdown parser sets them the same way, so a converted file is the
// stored plan; any other incoming slug is a placeholder. DeriveSlugs works from the document
// alone: a target in another plan is named by its display ref (blocking_task_ref, to_ref).
//
// Slugs by position (log-3) clashed with stored ones when a row was inserted mid-section. The ID is
// a row's identity and the slug only a label, so a renumbered task or a retargeted blocker renames
// its slugs. One that names another plan's task stays stale after that task is renumbered, until
// its own plan is saved again.

// slugNote is what a note's slug is made from.
type slugNote struct {
	id   string
	kind string
	task string // the slug of the task it's about; "" for none
}

// slugBlocker is what a blocker's slug is made from.
type slugBlocker struct {
	id      string
	kind    string
	task    string // the blocked task's slug
	waitsOn string // kind task: the blocking task, "1.1" in this plan or "plan-b:1.1" in another
}

// slugLink is what a link's slug is made from.
type slugLink struct {
	id     string
	kind   string
	from   string // "plan", or the slug of the task it's from
	to     string // the target: "plan-b", "1.1", "plan-b:3.1"
	orphan bool   // to is free text (an orphan's to_ref), made slug-safe
}

// slugSet hands out slugs unique within one table of a plan. The first row to ask for a slug gets
// it; a later one gets <slug>_2, <slug>_3, and so on.
type slugSet map[string]bool

func (s slugSet) take(base string) string {
	slug := base
	for n := 2; s[slug]; n++ {
		slug = fmt.Sprintf("%s_%d", base, n)
	}
	s[slug] = true
	return slug
}

// noteSlugs returns each note's slug by ID. notes are in section order: each kind's notes by
// rank. A note about a task is <kind>_task_<task>; Project Background and Agent Instructions are
// background and instructions (stored as one text each, so a later note of either is only in a
// document read from markdown: background_2); any other is <kind>_<n>, counting that kind's
// notes without a task.
func noteSlugs(notes []slugNote) map[string]string {
	out, set, n := map[string]string{}, slugSet{}, map[string]int{}
	for _, x := range notes {
		var base string
		switch {
		case x.task != "":
			base = x.kind + "_task_" + x.task
		case NoteKind(x.kind) == NoteBackground || NoteKind(x.kind) == NoteInstructions:
			base = x.kind // one text: plan:background, plan:instructions
		default:
			n[x.kind]++
			base = fmt.Sprintf("%s_%d", x.kind, n[x.kind])
		}
		out[x.id] = set.take(base)
	}
	return out
}

// blockerSlugs returns each blocker's slug by ID. blockers are oldest first. Kind task is
// task_<task>_<waits-on>; kind external, and a task blocker missing its target, are <kind>_<task>_<n>, counting per task and kind.
func blockerSlugs(blockers []slugBlocker) map[string]string {
	out, set, n := map[string]string{}, slugSet{}, map[string]int{}
	for _, b := range blockers {
		var base string
		switch {
		case b.kind == "task" && b.waitsOn != "":
			base = fmt.Sprintf("task_%s_%s", b.task, b.waitsOn)
		default:
			k := b.kind + "_" + b.task
			n[k]++
			base = fmt.Sprintf("%s_%d", k, n[k])
		}
		out[b.id] = set.take(base)
	}
	return out
}

// linkSlugs returns each link's slug by ID: <kind>_<from>_<to>. links are oldest first.
func linkSlugs(links []slugLink) map[string]string {
	out, set := map[string]string{}, slugSet{}
	for _, l := range links {
		to := l.to
		if l.orphan || to == "" {
			to = slugSafe(to)
		}
		out[l.id] = set.take(fmt.Sprintf("%s_%s_%s", l.kind, l.from, to))
	}
	return out
}

// maxSafe is the longest slug-safe text.
const maxSafe = 60

// slugSafe makes free text fit in a slug: lowercase, each run of characters other than a-z, 0-9,
// '.', ':' and '-' as one '-', trimmed of '-', at most 60 characters; "ref" when nothing is left.
// "PR #12" → "pr-12".
func slugSafe(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == ':' || r == '-' {
			if r == '-' {
				if dash {
					continue
				}
				dash = true
			} else {
				dash = false
			}
			b.WriteRune(r)
			continue
		}
		if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > maxSafe {
		out = strings.TrimRight(out[:maxSafe], "-")
	}
	if out == "" {
		return "ref"
	}
	return out
}

// DeriveSlugs sets the slug of each of d's notes, blockers and links. Notes are taken in d's
// order (each kind's notes in section order); blockers and links in d's order, oldest first as
// stored. A target in this document is named by its slug ("1.1", the plan's own slug); one in
// another plan by its display ref ("plan-b:1.1", "plan-b"), as the store fills it.
func (d *Document) DeriveSlugs() {
	task := map[string]string{}
	for _, t := range d.Tasks {
		task[t.ID] = t.Slug
	}
	sn := make([]slugNote, len(d.Notes))
	for i, n := range d.Notes {
		sn[i] = slugNote{id: n.ID, kind: string(n.Kind), task: task[string(n.TaskID)]}
	}
	notes := noteSlugs(sn)
	for i := range d.Notes {
		d.Notes[i].Slug = notes[d.Notes[i].ID]
	}

	// A blocker that waits on the user has a number, which the store gives it once.
	sb := make([]slugBlocker, 0, len(d.Blockers))
	for _, b := range d.Blockers {
		if b.Kind.OnUser() {
			continue
		}
		x := slugBlocker{id: b.ID, kind: string(b.Kind), task: task[string(b.TaskID)]}
		if s, ok := task[string(b.BlockingTaskID)]; ok && b.BlockingTaskID != "" {
			x.waitsOn = s
		} else if b.BlockingTaskRef != nil {
			x.waitsOn = *b.BlockingTaskRef
		}
		sb = append(sb, x)
	}
	blockers := blockerSlugs(sb)
	for i := range d.Blockers {
		if s, ok := blockers[d.Blockers[i].ID]; ok {
			d.Blockers[i].Slug = s
		}
	}

	sl := make([]slugLink, len(d.Links))
	for i, l := range d.Links {
		sl[i] = slugLink{id: l.ID, kind: string(l.Kind), from: "plan"}
		if l.FromTaskID != "" {
			sl[i].from = task[string(l.FromTaskID)]
		}
		s, inDoc := task[string(l.ToTaskID)]
		switch {
		case l.Orphan:
			sl[i].orphan = true
			if l.ToRef != nil {
				sl[i].to = *l.ToRef
			}
		case l.ToTaskID != "" && inDoc:
			sl[i].to = s
		case l.ToTaskID == "" && string(l.ToPlanID) == d.Plan.ID:
			sl[i].to = d.Plan.Slug
		case l.ToRef != nil:
			sl[i].to = *l.ToRef
		}
	}
	links := linkSlugs(sl)
	for i := range d.Links {
		d.Links[i].Slug = links[d.Links[i].ID]
	}
}

// NextTaskSlug returns <phase>.<n+1>, where n is the highest task number after "<phase>." in the
// plan (ignoring letter suffixes: 1.2B counts as 2).
func NextTaskSlug(doc Document, phase string) string {
	max := 0
	var slugs []string
	for _, t := range doc.Tasks {
		slugs = append(slugs, t.Slug)
	}
	for _, b := range doc.Blockers {
		if b.Kind.OnUser() { // one that was in the Task List keeps its number
			slugs = append(slugs, b.Slug)
		}
	}
	for _, slug := range slugs {
		rest, ok := strings.CutPrefix(slug, phase+".")
		if !ok {
			continue
		}
		end := 0
		for end < len(rest) && '0' <= rest[end] && rest[end] <= '9' {
			end++
		}
		if n, err := strconv.Atoi(rest[:end]); err == nil && n > max {
			max = n
		}
	}
	return fmt.Sprintf("%s.%d", phase, max+1)
}

// KebabCase lowercases s, keeps ASCII letters and digits, and turns every other run of characters
// into one "-", trimmed at both ends: "Plan authoring, part 2!" is "plan-authoring-part-2".
func KebabCase(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	return b.String()
}
