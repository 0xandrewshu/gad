package mdplan

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"
)

// Render writes doc as a markdown plan: the inverse of Parse. Every plan, phase, task, to-do,
// note, blocker, link and artifact carries its ID in an HTML comment, so Parse of the result gets the
// same IDs back. "## Artifacts" follows the Task List, the "## Blockers" and "## Links" appendices come last, and the summaries drawn from
// them (Brief comments, the header's Origin and Related Plans) are filled in (appendix.go).
//
// Render is stable: Parse(Render(d)) renders to the same bytes. It isn't byte-equal to a
// hand-written plan the first time: whitespace between blocks is normalized (one blank line, and
// none between list items), table cells lose their padding, and wrapped to-do text is joined
// onto one line.
func Render(doc plan.Document) []byte { return RenderAt(doc, "") }

// RenderAt is Render for a stored plan's file: the title's comment also says which version of the plan
// this is, its updated_at (see Version).
func RenderAt(doc plan.Document, version string) []byte { return render(doc, version, true) }

// render is RenderAt, with the "## Artifacts" section or without it.
func render(doc plan.Document, version string, artifacts bool) []byte {
	return newRenderer(doc).document(version, artifacts)
}

func newRenderer(doc plan.Document) renderer {
	// A task with fields needs a Breakdown heading to render under; one the store didn't add
	// renders without an ID, and the next convert gives it one.
	doc.Notes = slices.Clone(doc.Notes)
	doc.AddBreakdownHeadings(func() string { return "" })
	doc.AddHeaderSlots(func() string { return "" })
	return renderer{doc: doc}
}

// document writes the whole plan.
func (r renderer) document(version string, artifacts bool) []byte {
	doc := r.doc
	parts := []string{"# " + doc.Plan.Title + " " + planComment(doc.Plan.ID, version)}
	if doc.Plan.Objective != nil && strings.TrimSpace(*doc.Plan.Objective) != "" {
		parts = append(parts, *doc.Plan.Objective)
	}
	if h := r.untitled(plan.NoteHeader); h != "" {
		parts = append(parts, withTags(fillHeader(h, doc), doc.Plan.Tags))
	} else if doc.Plan.CreatedAt != nil {
		parts = append(parts, withTags("- **Created**: "+*doc.Plan.CreatedAt, doc.Plan.Tags))
	} else if len(doc.Plan.Tags) > 0 {
		parts = append(parts, withTags("", doc.Plan.Tags))
	}
	parts = append(parts, r.sections(artifacts)...)
	parts = append(parts, renderAppendices(doc, today()))
	return []byte(strings.Join(parts, "\n\n") + "\n")
}

// Unedited reports whether src is doc at version as gad writes it, or as it wrote it before plans had
// an "## Artifacts" section, for a plan with no artifacts. Files from then aren't edited files.
func Unedited(src []byte, doc plan.Document, version string) bool {
	return bytes.Equal(src, RenderAt(doc, version)) ||
		len(doc.Artifacts) == 0 && bytes.Equal(src, render(doc, version, false))
}

type renderer struct {
	doc     plan.Document
	replace map[string]string // by note ID: text to write in place of the note, or of a section note's whole section
	add     map[string]string // by section note ID: text to write at the end of the section
}

// notes returns the notes of a kind, in document order.
func (r renderer) notes(kind plan.NoteKind) []plan.Note {
	var out []plan.Note
	for _, n := range r.doc.Notes {
		if n.Kind == kind {
			out = append(out, n)
		}
	}
	return out
}

// block is one rendered item and whether it's a list item, which joins its neighbor list items
// with a single newline (a tight list) instead of a blank line.
type block struct {
	text string
	list bool
}

func join(blocks []block) string {
	var b strings.Builder
	for i, bl := range blocks {
		if i > 0 {
			if blocks[i-1].list && bl.list {
				b.WriteString("\n")
			} else {
				b.WriteString("\n\n")
			}
		}
		b.WriteString(bl.text)
	}
	return b.String()
}

// block is noteBlock, or the text that takes the note's place.
func (r renderer) block(n plan.Note) block {
	if text, ok := r.replace[n.ID]; ok && n.ID != "" {
		return block{text: text, list: isListItem(firstLine(text))}
	}
	return noteBlock(n)
}

// withFields fills in the body of a task's Breakdown entry from its fields.
func (r renderer) withFields(n plan.Note) plan.Note {
	if n.Kind == plan.NoteBreakdown && n.Title != "" && n.TaskID != "" && strings.TrimSpace(n.Body) == "" {
		if t, ok := taskByID(r.doc, string(n.TaskID)); ok && t.HasFields() {
			n.Body = renderFields(t)
		}
	}
	return n
}

func noteBlock(n plan.Note) block {
	if n.Title != "" {
		text := "### " + n.Title
		if n.ID != "" {
			text += " " + idComment(idNote, n.ID)
		}
		if body := strings.Trim(n.Body, "\n"); body != "" {
			text += "\n\n" + body
		}
		return block{text: text}
	}
	body := strings.Trim(n.Body, "\n")
	return block{text: withID(n.ID, body), list: isListItem(firstLine(body))}
}

// untitled renders the untitled notes of a kind: a section's text before its first H3.
func (r renderer) untitled(kind plan.NoteKind) string {
	var bs []block
	for _, n := range r.notes(kind) {
		if n.Title == "" {
			bs = append(bs, r.block(n))
		}
	}
	return join(bs)
}

// content renders a known section's contents. Untitled notes come first, since Parse reads
// whatever follows an H3 as part of it.
func (r renderer) content(kind plan.NoteKind) string {
	var bs []block
	var titled []block
	for _, n := range r.notes(kind) {
		if n.Title == "" {
			bs = append(bs, r.block(n))
			continue
		}
		titled = append(titled, r.block(r.withFields(n)))
	}
	switch kind {
	case plan.NoteTaskList:
		var intro []block
		for _, n := range r.notes(plan.NoteTaskIntro) {
			intro = append(intro, r.block(n))
		}
		bs = append(append(intro, block{text: r.table()}), bs...)
	case plan.NoteTodos:
		for _, t := range r.doc.Tasks {
			if t.Kind == plan.KindTodo {
				bs = append(bs, todoBlock(t))
			}
		}
	}
	return join(append(bs, titled...))
}

func todoBlock(t plan.Task) block {
	box := "[ ]"
	if t.Status == plan.StatusCompleted {
		box = "[x]"
	}
	text := "- " + box + " " + t.Title + " " + idComment(idTodo, t.ID)
	if t.Comments != nil {
		if c := strings.Trim(*t.Comments, "\n"); c != "" {
			sep := "\n"
			first := firstLine(c)
			if !isListItem(first) && !strings.HasPrefix(first, "```") && !strings.HasPrefix(first, "~~~") {
				sep = "\n\n" // a plain line right under the item would join its title
			}
			text += sep + indentLines(c, "  ")
		}
	}
	return block{text: text, list: true}
}

func indentLines(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = prefix + l
		}
	}
	return strings.Join(lines, "\n")
}

// section is one H2 to render: a section note, or a known section the plan has content for but
// no section note.
type section struct {
	note *plan.Note    // nil for a section with no section note
	kind plan.NoteKind // the kind its contents are; "" for a section gad doesn't know
}

// createdLineRe is the header's **Created** line, up to its date.
var createdLineRe = regexp.MustCompile(`(?m)^([-*+][ \t]+\*\*Created\*\*:)[ \t]*[^ \t<\n]*`)

// SetCreated sets the plan's Created date, and the **Created** line in its header notes that shows it, so the page and
// the field agree (gad plans update).
func SetCreated(doc *plan.Document, date string) {
	doc.Plan.CreatedAt = &date
	for i, n := range doc.Notes {
		if n.Kind == plan.NoteHeader && n.TaskID == "" {
			doc.Notes[i].Body = createdLineRe.ReplaceAllString(n.Body, "${1} "+date)
		}
	}
}

// EnsureSections adds a section note, with a new ID from gen, for each known section that has
// content but no heading of its own, where Render would put it, and a header note for the
// **Created** line Render would otherwise write without an ID. Then every H2 Render writes
// carries an ID, and converting the markdown back gives the same document. `sync push` runs it
// before saving.
func EnsureSections(doc *plan.Document, gen plan.IDGen) {
	if doc.Plan.CreatedAt != nil && len((renderer{doc: *doc}).notes(plan.NoteHeader)) == 0 {
		doc.Notes = append(doc.Notes, plan.Note{
			ID: gen(), PlanID: doc.Plan.ID, Kind: plan.NoteHeader,
			Body: "- **Created**: " + *doc.Plan.CreatedAt,
		})
	}
	r := renderer{doc: *doc}
	list := r.sectionList()
	var sections, rest []plan.Note
	added := false
	for _, s := range list {
		if s.note != nil {
			sections = append(sections, *s.note)
			continue
		}
		sections = append(sections, plan.Note{
			ID: gen(), PlanID: doc.Plan.ID,
			Title: headingFor(s.kind), Kind: plan.NoteSection,
		})
		added = true
	}
	if !added {
		doc.SortNotes()
		doc.DeriveSlugs()
		return
	}
	for _, n := range doc.Notes {
		if n.Kind != plan.NoteSection {
			rest = append(rest, n)
		}
	}
	doc.Notes = append(sections, rest...)
	doc.SortNotes()
	doc.DeriveSlugs()
}

// sections renders every H2.
// sections writes every H2 but Blockers and Links. Artifacts go right under the Task List, where they're
// seen: one that's for the whole plan shows in no task's row.
func (r renderer) sections(artifacts bool) []string {
	var out []string
	for _, s := range r.sectionList() {
		out = append(out, r.renderSection(s))
		if artifacts && s.kind == plan.NoteTaskList {
			out = append(out, renderArtifacts(r.doc))
		}
	}
	return out
}

// sectionList lists every H2 to render. Section notes come in document order; a known section
// that has content but no section note goes where the template puts it relative to the others.
func (r renderer) sectionList() []section {
	var list []section
	seen := map[plan.NoteKind]bool{}
	for i := range r.doc.Notes {
		n := &r.doc.Notes[i]
		if n.Kind != plan.NoteSection {
			continue
		}
		k := sectionKind(n.Title)
		if seen[k] {
			k = ""
		}
		if k != "" {
			seen[k] = true
		}
		list = append(list, section{note: n, kind: k})
	}
	for idx, so := range sectionOrder {
		if seen[so.kind] || !r.hasContent(so.kind) {
			continue
		}
		at := len(list)
		for i, s := range list {
			if s.kind != "" && orderOf(s.kind) > idx {
				at = i
				break
			}
		}
		list = append(list[:at], append([]section{{kind: so.kind}}, list[at:]...)...)
	}
	return list
}

// renderSection writes one H2 and what's under it.
func (r renderer) renderSection(s section) string {
	if s.note != nil {
		if text, ok := r.replace[s.note.ID]; ok {
			return text
		}
	}
	{
		var head, body string
		switch s.note {
		case nil:
			head = "## " + headingFor(s.kind)
		default:
			head = "## " + s.note.Title + " " + idComment(idNote, s.note.ID)
			body = strings.Trim(s.note.Body, "\n")
		}
		var parts []string
		if body != "" {
			parts = append(parts, body)
		}
		if s.kind != "" {
			if c := r.content(s.kind); c != "" {
				parts = append(parts, c)
			}
		}
		if s.note != nil && r.add[s.note.ID] != "" {
			parts = append(parts, r.add[s.note.ID])
		}
		if len(parts) == 0 {
			return head
		}
		return head + "\n\n" + strings.Join(parts, "\n\n")
	}
}

// hasContent reports whether a known section has anything to render. The Task List always does.
func (r renderer) hasContent(kind plan.NoteKind) bool {
	if kind == plan.NoteTaskList {
		return true
	}
	if len(r.notes(kind)) > 0 {
		return true
	}
	if kind == plan.NoteTodos {
		for _, t := range r.doc.Tasks {
			if t.Kind == plan.KindTodo {
				return true
			}
		}
	}
	return false
}

func orderOf(kind plan.NoteKind) int {
	for i, so := range sectionOrder {
		if so.kind == kind {
			return i
		}
	}
	return len(sectionOrder)
}

func headingFor(kind plan.NoteKind) string { return sectionOrder[orderOf(kind)].heading }

// statusCell is what the Task List shows for a status.
var statusCell = map[plan.Status]string{
	plan.StatusTodo:       "⬜ TODO",
	plan.StatusInProgress: "⌛ In Progress",
	plan.StatusCompleted:  "✅ Completed",
	plan.StatusSkipped:    "⏩ Skipped",
	plan.StatusPaused:     "⏸️ Paused",
	plan.StatusBlocked:    "🚫 Blocked",
}

var priorityCell = map[plan.Priority]string{
	plan.PriorityHigh:   "High",
	plan.PriorityMedium: "Medium",
	plan.PriorityLow:    "Low",
}

// table renders the Task List table: each phase row, then its tasks.
func (r renderer) table() string {
	var b strings.Builder
	b.WriteString("| # | Task | Status | Priority | Brief comments |\n")
	b.WriteString("|---|------|--------|----------|----------|")
	for _, ph := range r.doc.Phases {
		b.WriteString("\n|| **Phase " + ph.Slug + ": " + cell(ph.Title) + "** " + idComment(idPhase, ph.ID) + " ||||")
		for _, t := range r.doc.Tasks {
			if !t.Kind.InTaskList() || string(t.PhaseID) != ph.ID {
				continue
			}
			comments := ""
			if c := withSummary(t, r.doc); c != "" {
				comments = cell(c) + " "
			}
			b.WriteString("\n| " + t.Slug + " | " + cell(t.Title) + " | " + statusCell[t.Status] + " | " +
				priorityCell[t.Priority] + " | " + comments + idComment(idTask, t.ID) + " |")
		}
	}
	return b.String()
}

// cell escapes a table cell's pipes; Parse turns \| back into |.
func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }
