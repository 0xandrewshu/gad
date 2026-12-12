package mdplan

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"
)

// What waits on the user, a question or something only they can do, in the markdown:
// an entry under the table of "## Blockers", written like a Task Breakdown entry.
//
//	### B1 — Merge the branch <!-- gad:blocker:… -->
//
//	**Kind**: user_action (or user_question)
//	**State**: open
//	**Priority**: High (left out when it's Medium)
//	**Holds up**: 3.1, 3.2
//	**Waits on**: 2.1, B2, plan-b:1.1
//
//	The steps to take, or the question with its options.
//
//	**Relevant files**: what to look at first
//
// Each wait is there once: one of a task under the blocker it waits on, and one of a blocker under that blocker. A
// task that waits on another plan's blocker has a row in the table, with "plan-b:B1" as what it waits on.

const filesLabel = plan.BlockerFilesLabel

var (
	numberedRe  = regexp.MustCompile(`^(?:(B[1-9][0-9]*|[0-9]+[A-Z]*\.[0-9]+[A-Z]*)(?:\s+[—–-]+\s+|:\s*))?(.+)$`)
	leadRe      = regexp.MustCompile(`^\*\*(Kind|State|Priority|Holds up|Waits on)\*\*:\s*(.*)$`)
	xplanWaitRe = regexp.MustCompile(`^([^\s:]+):([0-9]+[A-Z]*\.[0-9]+[A-Z]*|B[1-9][0-9]*)$`)
	listSepRe   = regexp.MustCompile(`\s*,\s*`)
)

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// blockerByID finds one of the document's blockers.
func blockerByID(d plan.Document, id string) (plan.Blocker, bool) {
	i := slices.IndexFunc(d.Blockers, func(b plan.Blocker) bool { return b.ID == id })
	if i < 0 {
		return plan.Blocker{}, false
	}
	return d.Blockers[i], true
}

// waitName is what a wait is on: a task's number, a blocker's, or "<plan-slug>:" and one of them.
func waitName(w plan.Wait, d plan.Document) string {
	if t, ok := taskByID(d, string(w.BlockingTaskID)); ok {
		return t.Slug
	}
	if b, ok := blockerByID(d, string(w.BlockingBlockerID)); ok {
		return b.Slug
	}
	if w.BlockingRef != nil {
		return *w.BlockingRef
	}
	return w.On()
}

// waitOpen reports whether what a wait is on still holds it up.
func waitOpen(w plan.Wait, d plan.Document) bool {
	if t, ok := taskByID(d, string(w.BlockingTaskID)); ok {
		return t.Status != plan.StatusCompleted && t.Status != plan.StatusSkipped
	}
	if b, ok := blockerByID(d, string(w.BlockingBlockerID)); ok {
		return b.ResolvedAt == nil
	}
	return w.BlockingOpen == nil || *w.BlockingOpen
}

// outside reports whether w is a task's wait on another plan's blocker, which is a row of the table.
func outside(w plan.Wait, d plan.Document) bool {
	if w.TaskID == "" {
		return false
	}
	_, here := blockerByID(d, string(w.BlockingBlockerID))
	return !here
}

// outsideRow is the table row of such a wait.
func outsideRow(w plan.Wait, d plan.Document) string {
	t, _ := taskByID(d, string(w.TaskID))
	st := "satisfied"
	if waitOpen(w, d) {
		st = "open"
	}
	return row(t.Slug, cell(waitName(w, d)), string(waitKind(w)), "", st+" "+idComment(idBlocker, w.ID))
}

// waitKind is the kind of the other plan's blocker that w is on.
func waitKind(w plan.Wait) plan.BlockerKind {
	if w.BlockingKind != nil {
		return *w.BlockingKind
	}
	if _, slug, ok := plan.SplitTaskRef(deref(w.BlockingRef)); ok && !plan.ValidBlockerNumber(slug) {
		return plan.BlockerQuestion // it was in that plan's Task List
	}
	return plan.BlockerAction
}

// waitRow is a row of the table for a task that waits on one of the entries: that's for the entry to say, under Holds
// up, but it's clear what is meant.
type waitRow struct {
	at             int
	id, task, name string
}

// userBlocker renders a blocker that waits on the user.
func userBlocker(b plan.Blocker, d plan.Document, today string) string {
	title := b.Title
	if b.Slug != "" {
		title = b.Slug + " — " + title
	}
	s := "### " + title
	if b.ID != "" {
		s += " " + idComment(idBlocker, b.ID)
	}
	s += "\n\n**Kind**: " + string(b.Kind) + "\n**State**: " + state(b, d, today)
	if b.Priority != "" && b.Priority != plan.PriorityMedium {
		s += "\n**Priority**: " + b.Priority.Label()
	}
	var holds, on []string
	for _, id := range d.Holds(b) {
		t, _ := taskByID(d, id)
		holds = append(holds, t.Slug)
	}
	for _, w := range d.Waits {
		if string(w.BlockerID) == b.ID {
			on = append(on, waitName(w, d))
		}
	}
	if len(holds) > 0 {
		s += "\n**Holds up**: " + strings.Join(holds, ", ")
	}
	if len(on) > 0 {
		s += "\n**Waits on**: " + strings.Join(on, ", ")
	}
	if b.Body != nil {
		s += "\n\n" + strings.Trim(*b.Body, "\n")
	}
	if b.RelevantFiles != nil {
		files := strings.Trim(*b.RelevantFiles, "\n")
		sep := " "
		if isListItem(firstLine(files)) {
			sep = "\n"
		}
		s += "\n\n" + filesLabel + sep + files
	}
	return s
}

// entry is a blocker that waits on the user, as read: its waits are by name until every entry has been read.
type entry struct {
	at        int // its heading's offset
	id        string
	holds, on []string
}

// userBlockers reads the entries in lines[start:end], the "## Blockers" section after its table.
func (p *parser) userBlockers(lines []string, fence []bool, start, end int, d *plan.Document, taskBySlug map[string]plan.Task) {
	var entries []entry
	for i := start; i < end; {
		if lv, _ := headingAt(lines, fence, i); lv != 3 {
			i++
			continue
		}
		next := i + 1
		for next < end {
			if lv, _ := headingAt(lines, fence, next); lv == 3 {
				break
			}
			next++
		}
		if e, ok := p.userBlocker(lines, fence, i, next, d); ok {
			entries = append(entries, e)
		}
		i = next
	}
	bySlug := map[string]string{}
	for _, b := range d.Blockers {
		if b.Kind.OnUser() && b.Slug != "" {
			bySlug[b.Slug] = b.ID
		}
	}
	for _, r := range p.rows {
		on, ok := bySlug[r.name]
		if !ok {
			p.fail(r.at, "## Blockers: Waits on %q is not a task in the Task List, or an entry under the table", r.name)
			continue
		}
		if !slices.ContainsFunc(entries, func(e entry) bool {
			return e.id == on && slices.ContainsFunc(e.holds, func(n string) bool { return taskBySlug[n].ID == r.task })
		}) {
			d.Waits = append(d.Waits, plan.Wait{ID: r.id, PlanID: d.Plan.ID, TaskID: plan.NullID(r.task), BlockingBlockerID: plan.NullID(on)})
		}
	}
	for _, e := range entries {
		for _, name := range e.holds {
			t, ok := taskBySlug[name]
			if !ok {
				p.fail(e.at, "## Blockers: Holds up %q is not a task in the Task List", name)
				continue
			}
			d.Waits = append(d.Waits, plan.Wait{ID: plan.WaitID(t.ID, e.id), PlanID: d.Plan.ID, TaskID: plan.NullID(t.ID), BlockingBlockerID: plan.NullID(e.id)})
		}
		for _, name := range e.on {
			w := plan.Wait{PlanID: d.Plan.ID, BlockerID: plan.NullID(e.id)}
			if t, ok := taskBySlug[name]; ok {
				w.BlockingTaskID = plan.NullID(t.ID)
			} else if id, ok := bySlug[name]; ok {
				w.BlockingBlockerID = plan.NullID(id)
			} else if xplanWaitRe.MatchString(name) {
				w.BlockingRef = &name
			} else {
				p.fail(e.at, "## Blockers: Waits on %q is not a task or a blocker of this plan (2.1, B2), or of another (<plan-slug>:2.1)", name)
				continue
			}
			w.ID = plan.WaitID(e.id, cmp.Or(w.On(), name))
			d.Waits = append(d.Waits, w)
		}
	}
}

// userBlocker reads the entry in lines[i:end], whose first line is its heading.
func (p *parser) userBlocker(lines []string, fence []bool, i, end int, d *plan.Document) (entry, bool) {
	at := p.offsetOf(i)
	_, text := heading(lines[i])
	title, id := cutID(text)
	if id == "" {
		id = p.gen()
	}
	e := entry{at: at, id: id}
	m := numberedRe.FindStringSubmatch(strings.TrimSpace(title))
	if m == nil {
		p.fail(at, "## Blockers: an entry needs a title: ### B1 — Merge the branch")
		return e, false
	}
	b := plan.Blocker{ID: id, PlanID: d.Plan.ID, Slug: m[1], Title: m[2]}
	for i++; i < end && isBlank(lines[i]); i++ {
	}
	st := "open"
	for ; i < end && !isBlank(lines[i]); i++ {
		m := leadRe.FindStringSubmatch(strings.TrimRight(lines[i], " "))
		if m == nil {
			break
		}
		value := strings.TrimSpace(m[2])
		switch m[1] {
		case "Kind":
			b.Kind = plan.BlockerKind(strings.ToLower(value))
		case "State":
			st = value
		case "Priority": // without the line it keeps the one it has
			if b.Priority = plan.Priority(strings.ToLower(value)); !b.Priority.Valid() {
				p.fail(at, "## Blockers: %q has the priority %q: want %s", b.Title, value, plan.PriorityNames)
				return e, false
			}
		default:
			var names []string
			if value != "" && value != "—" {
				names = listSepRe.Split(value, -1)
			}
			if m[1] == "Holds up" {
				e.holds = names
			} else {
				e.on = names
			}
		}
	}
	if !b.Kind.OnUser() {
		p.fail(at, "## Blockers: %q needs a line **Kind**: user_question or user_action under its heading; other kinds are rows of the table", b.Title)
		return e, false
	}
	if !p.blockerState(at, st, &b) {
		return e, false
	}
	files := end
	for j := i; j < end; j++ {
		if !fence[j] && strings.HasPrefix(lines[j], filesLabel) {
			files = j
			break
		}
	}
	if body := strings.Trim(strings.Join(lines[i:files], "\n"), "\n"); strings.TrimSpace(body) != "" {
		b.Body = &body
	}
	if files < end {
		s := strings.TrimPrefix(strings.Join(lines[files:end], "\n"), filesLabel)
		if s = strings.TrimSpace(s); s != "" {
			b.RelevantFiles = &s
		}
	}
	d.Blockers = append(d.Blockers, b)
	return e, true
}
