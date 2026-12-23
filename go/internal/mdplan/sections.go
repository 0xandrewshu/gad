package mdplan

import (
	"fmt"
	"regexp"
	"strings"

	"gad/internal/plan"
)

// knownSections maps a normalized H2 heading to the note kind its contents become, and back to
// the heading the renderer writes for a section the plan has no section note for.
var knownSections = map[string]plan.NoteKind{
	"task update workflow": plan.NoteWorkflow,
	"agent instructions":   plan.NoteInstructions,
	"task list":            plan.NoteTaskList,
	"project background":   plan.NoteBackground,
	"task breakdown":       plan.NoteBreakdown,
	"work log":             plan.NoteLog,
	"additional notes":     plan.NoteAdditional,
	"future to-dos":        plan.NoteTodos,
	"future todos":         plan.NoteTodos,
}

// sectionOrder is the template's order of the known sections, by the kind that holds their
// contents, with each one's heading.
var sectionOrder = []struct {
	kind    plan.NoteKind
	heading string
}{
	{plan.NoteWorkflow, "Task Update Workflow"},
	{plan.NoteInstructions, "Agent Instructions"},
	{plan.NoteTaskList, "Task List"},
	{plan.NoteBackground, "Project Background"},
	{plan.NoteBreakdown, "Task Breakdown"},
	{plan.NoteLog, "Work Log"},
	{plan.NoteAdditional, "Additional Notes"},
	{plan.NoteTodos, "Future to-dos"},
}

// NotesAreArtifacts says where a note goes now that a plan has no Additional Notes.
const NotesAreArtifacts = "a plan's notes are artifacts: make each one with gad artifacts create, with kind note and its text"

// IsInstructions reports whether a section note's title is the Agent Instructions heading. Text under that heading (the
// note's body) renders as part of the instructions, so it's theirs too.
func IsInstructions(title string) bool { return sectionKind(title) == plan.NoteInstructions }

// sectionKind returns the kind a section heading's contents become, or "" for a section gad
// doesn't know.
func sectionKind(title string) plan.NoteKind {
	return knownSections[strings.ToLower(strings.Join(strings.Fields(title), " "))]
}

var (
	// A Task Breakdown or Work Log H3 that names a task: "Task 1.1 — …", "Tasks 1.1–1.3".
	titleTaskRe = regexp.MustCompile(`^Tasks? ([0-9]+[A-Z]*\.[0-9]+[A-Z]*)`)
	// A flat Work Log bullet that leads with a task: "- **1.1 ✅** …", "- **3.1–3.5 ✅**".
	bulletTaskRe = plan.LogBulletTaskRe
)

// notesParser makes notes and to-dos from the plan's text, in document order.
type notesParser struct {
	p     *parser
	d     *plan.Document
	todos int
	seen  map[plan.NoteKind]bool // known sections already read; a repeat is kept verbatim
}

func (np *notesParser) id(fromMarkdown string) string {
	if fromMarkdown != "" {
		return fromMarkdown
	}
	return np.p.gen()
}

func (np *notesParser) note(kind plan.NoteKind, id, title, body string) {
	np.d.Notes = append(np.d.Notes, plan.Note{
		ID: np.id(id), PlanID: np.d.Plan.ID, // Parse derives the slug
		Title: title, Kind: kind, Body: body, TaskID: np.taskFor(kind, title, body),
	})
}

// taskFor links a Breakdown or Work Log note to the first task its heading (or, for a log
// bullet, its bold lead) names, if that task is in the plan.
func (np *notesParser) taskFor(kind plan.NoteKind, title, body string) plan.NullID {
	if kind != plan.NoteBreakdown && kind != plan.NoteLog {
		return ""
	}
	var m []string
	if title != "" {
		m = titleTaskRe.FindStringSubmatch(title)
	} else {
		m = bulletTaskRe.FindStringSubmatch(body)
	}
	if m == nil {
		return ""
	}
	for _, t := range np.d.Tasks {
		if t.Kind.InTaskList() && t.Slug == m[1] {
			return plan.NullID(t.ID)
		}
	}
	return ""
}

// sections reads everything after the H1 except the objective and the Task List table into
// notes and to-dos. objEnd is the line index just past the objective (or the H1).
func (p *parser) sections(lines []string, fence []bool, objEnd int, d *plan.Document) {
	np := &notesParser{p: p, d: d, seen: map[plan.NoteKind]bool{}}

	var h2 []int // line indexes of the H2s
	for i := range lines {
		if lv, _ := headingAt(lines, fence, i); lv == 2 {
			h2 = append(h2, i)
		}
	}
	end := len(lines)
	if len(h2) > 0 {
		end = h2[0]
	}
	// The header: whatever sits between the objective and the first H2, verbatim, except that
	// with the appendices present the Origin and Related Plans values are left out (render makes
	// them from ## Links).
	if objEnd < end {
		hl, id := blockID(trimBlank(lines[objEnd:end]))
		// The **Tags** item is the plan's tags, which render writes from them: the note keeps no line for it.
		hl, d.Plan.Tags = cutTags(hl)
		hl, d.Plan.Priority = cutPriority(hl) // and so is the **Priority** item its priority
		hl = trimBlank(hl)
		if p.slots {
			first := objEnd
			for first < end && isBlank(lines[first]) {
				first++
			}
			hl = slotHeader(hl, *d, func(i int, name, value string) {
				kind := map[string]string{"Origin": "origin", "Related Plans": "related"}[name]
				p.warn(p.offsetOf(first+i), "dropped %q after **%s**: it isn't what ## Links says; put it there as a row of kind %s", value, name, kind)
			})
		}
		if body := strings.Join(hl, "\n"); body != "" {
			np.note(plan.NoteHeader, id, "", body)
		}
	}
	for k, start := range h2 {
		stop := len(lines)
		if k+1 < len(h2) {
			stop = h2[k+1]
		}
		_, text := heading(lines[start])
		title, id := cutID(text)
		if appendixKind(title) != "" {
			// Read by appendices; anything but its table, and the entries under that of ## Blockers, isn't kept.
			for i, l := range lines[start+1 : stop] {
				if lv, _ := headingAt(lines, fence, start+1+i); lv == 3 && appendixKind(title) == blockersHeading {
					break
				}
				// Fenced lines too: a code block here isn't kept either.
				if !isBlank(l) && (fence[start+1+i] || !strings.HasPrefix(strings.TrimLeft(l, " "), "|")) {
					p.warn(p.offsetOf(start+1+i), "text in ## %s outside its table isn't kept", appendixKind(title))
					break
				}
			}
			continue
		}
		if sectionKind(title) == plan.NoteAdditional {
			// Gone: a plan's notes are artifacts. Text that's there is kept as a section of its own, so nothing's lost.
			body := strings.Join(trimBlank(lines[start+1:stop]), "\n")
			if strings.TrimSpace(body) == "" {
				p.warn(p.offsetOf(start), "## %s is gone, so this empty one isn't kept: %s", headingFor(plan.NoteAdditional), NotesAreArtifacts)
				continue
			}
			p.warn(p.offsetOf(start), "## %s is gone: this one is kept as a section of its own, but %s", headingFor(plan.NoteAdditional), NotesAreArtifacts)
			np.note(plan.NoteSection, id, title, body)
			continue
		}
		if sectionKind(title) == plan.NoteWorkflow {
			// gad's own text, which Render writes.
			body, _ := joinLines(blockID(trimBlank(lines[start+1 : stop])))
			if !ownWorkflow(strings.TrimSpace(body)) {
				p.warn(p.offsetOf(start), "## %s is gad's own text, the same in every plan, so what's written there isn't kept: put this plan's own rules in ## %s", headingFor(plan.NoteWorkflow), headingFor(plan.NoteInstructions))
			}
			continue
		}
		np.section(id, title, lines[start+1:stop], fence[start+1:stop])
	}
}

// joinLines joins lines with newlines, passing an ID through.
func joinLines(lines []string, id string) (string, string) { return strings.Join(lines, "\n"), id }

// section reads one H2 section. A known section becomes a section note (its heading) plus its
// contents as notes of the section's kind; any other section, or a known one seen before, is
// kept whole in its section note's body.
func (np *notesParser) section(id, title string, lines []string, fence []bool) {
	kind := sectionKind(title)
	if kind == "" || np.seen[kind] {
		np.note(plan.NoteSection, id, title, strings.Join(trimBlank(lines), "\n"))
		return
	}
	np.seen[kind] = true
	if handleOf(kind) == "" { // a section with a handle is known by its name: its heading is gad's, and isn't stored
		np.note(plan.NoteSection, id, title, "")
	}
	switch kind {
	case plan.NoteTaskList:
		np.taskListText(lines, fence)
	default:
		np.subsections(kind, lines, fence)
	}
}

// taskListText keeps the Task List's text other than the table: blocks before it as
// task_list_intro notes, blocks after it as task_list notes. The table itself is read by
// taskList.
func (np *notesParser) taskListText(lines []string, fence []bool) {
	start, stop := -1, len(lines)
	for i, l := range lines {
		if fence[i] {
			continue
		}
		isRow := strings.HasPrefix(strings.TrimLeft(l, " "), "|")
		if start < 0 && isRow {
			start = i
		} else if start >= 0 && !isRow {
			stop = i
			break
		}
	}
	if start < 0 {
		np.blocks(plan.NoteTaskList, lines, fence)
		return
	}
	np.blocks(plan.NoteTaskIntro, lines[:start], fence[:start])
	np.blocks(plan.NoteTaskList, lines[stop:], fence[stop:])
}

// subsections reads a section that splits at H3s: the blocks before the first H3 become one
// note each (to-dos, in Future to-dos), and each H3 becomes a note titled with the heading,
// holding everything up to the next H3.
func (np *notesParser) subsections(kind plan.NoteKind, lines []string, fence []bool) {
	first := len(lines)
	for i := range lines {
		if lv, _ := headingAt(lines, fence, i); lv == 3 {
			first = i
			break
		}
	}
	np.blocks(kind, lines[:first], fence[:first])
	for i := first; i < len(lines); {
		j := i + 1
		for j < len(lines) {
			if lv, _ := headingAt(lines, fence, j); lv == 3 {
				break
			}
			j++
		}
		_, text := heading(lines[i])
		title, id := cutID(text)
		np.note(kind, id, title, strings.Join(trimBlank(lines[i+1:j]), "\n"))
		i = j
	}
}

// blocks makes one untitled note per top-level block. In Future to-dos, a checklist item
// becomes a to-do instead.
func (np *notesParser) blocks(kind plan.NoteKind, lines []string, fence []bool) {
	for _, b := range splitBlocks(lines, fence) {
		b, id := blockID(b)
		if len(b) == 0 {
			continue
		}
		if kind == plan.NoteTodos {
			if t, ok := np.todo(id, b); ok {
				np.d.Tasks = append(np.d.Tasks, t)
				continue
			}
		}
		np.note(kind, id, "", strings.Join(b, "\n"))
	}
}

// todo reads a checklist item: its first paragraph, joined onto one line, is the title, and
// whatever is nested under it (dedented by the item's two-space indent) is the comments.
func (np *notesParser) todo(id string, b []string) (plan.Task, bool) {
	m := todoRe.FindStringSubmatch(b[0])
	if m == nil || strings.TrimSpace(m[2]) == "" {
		return plan.Task{}, false
	}
	parts := []string{strings.TrimSpace(m[2])}
	i := 1
	for ; i < len(b); i++ {
		d := dedent(b[i])
		if isBlank(d) || isListItem(d) || isHeadingLine(d) || strings.HasPrefix(d, "```") || strings.HasPrefix(d, "~~~") {
			break
		}
		parts = append(parts, strings.TrimSpace(d))
	}
	var comments *string
	if rest := trimBlank(b[i:]); len(rest) > 0 {
		out := make([]string, len(rest))
		for k, l := range rest {
			out[k] = dedent(l)
		}
		c := strings.Join(out, "\n")
		comments = &c
	}
	status := plan.StatusTodo
	if m[1] != " " {
		status = plan.StatusCompleted
	}
	np.todos++
	return plan.Task{
		ID: np.id(id), PlanID: np.d.Plan.ID, Slug: fmt.Sprintf("todo-%d", np.todos),
		Title: strings.Join(parts, " "), Kind: plan.KindTodo, Status: status,
		Priority: plan.PriorityMedium, Comments: comments,
	}, true
}

// dedent removes up to two leading spaces: a list item's content indent.
func dedent(l string) string {
	for k := 0; k < 2 && strings.HasPrefix(l, " "); k++ {
		l = l[1:]
	}
	return l
}
