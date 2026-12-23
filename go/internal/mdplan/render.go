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
func RenderAt(doc plan.Document, version string) []byte {
	return render(doc, version, style{artifacts: true, workflow: true})
}

// RenderOwn is Render without the workflow section: only the text that is the plan's own, to look for words in.
func RenderOwn(doc plan.Document) []byte { return render(doc, "", style{artifacts: true}) }

// style is what to write besides the plan's own sections.
type style struct {
	artifacts bool // "## Artifacts"
	workflow  bool // gad's "## Task Update Workflow"
	stored    bool // the plan's own copy of that section, as gad wrote it before it had one for every plan
}

// render is RenderAt, with the "## Artifacts" section or without it.
func render(doc plan.Document, version string, st style) []byte {
	return newRenderer(doc).document(version, st)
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
func (r renderer) document(version string, st style) []byte {
	doc := r.doc
	parts := []string{"# " + doc.Plan.Title + " " + planComment(doc.Plan.ID, version)}
	if doc.Plan.Objective != nil && strings.TrimSpace(*doc.Plan.Objective) != "" {
		parts = append(parts, *doc.Plan.Objective)
	}
	if h := r.untitled(plan.NoteHeader); h != "" {
		parts = append(parts, withPlanItems(fillHeader(h, doc), doc.Plan))
	} else if doc.Plan.CreatedAt != nil {
		// gad's own header items, as the template has them: the store keeps no header of only these (IsGadText).
		parts = append(parts, withPlanItems(fillHeader("- **Created**: "+*doc.Plan.CreatedAt+"\n"+headerSlots, doc), doc.Plan))
	} else if items := withPlanItems("", doc.Plan); items != "" {
		parts = append(parts, items)
	}
	parts = append(parts, r.sections(st)...)
	parts = append(parts, renderAppendices(doc, today()))
	return []byte(strings.Join(parts, "\n\n") + "\n")
}

// Unedited reports whether src is doc at version as gad writes it, or as it wrote it before every plan had gad's workflow
// section, or before that, for a plan with no artifacts, an "## Artifacts" section. Files from then aren't edited files.
func Unedited(src []byte, doc plan.Document, version string) bool {
	return bytes.Equal(src, RenderAt(doc, version)) ||
		bytes.Equal(src, render(doc, version, style{artifacts: true, stored: true})) ||
		len(doc.Artifacts) == 0 && bytes.Equal(src, render(doc, version, style{stored: true}))
}

type renderer struct {
	doc     plan.Document
	replace map[string]string        // by note ID: text to write in place of the note, or of a section note's whole section
	add     map[string]string        // by section note ID or handle key: text to write at the end of the section
	version map[plan.NoteKind]string // the version on a section's handle, when it's written as a part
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

// noteType is the type of n's ID comment: log for a Work Log entry, else note.
func noteType(n plan.Note) string {
	if n.Kind == plan.NoteLog {
		return idLog
	}
	return idNote
}

func noteBlock(n plan.Note) block {
	if n.Title != "" {
		text := "### " + n.Title
		if n.ID != "" {
			text += " " + idComment(noteType(n), n.ID)
		}
		if body := strings.Trim(n.Body, "\n"); body != "" {
			text += "\n\n" + body
		}
		return block{text: text}
	}
	body := strings.Trim(n.Body, "\n")
	return block{text: withID(noteType(n), n.ID, body), list: isListItem(firstLine(body))}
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
	own := false // the section's own opening text, which takes the template intro's place
	for _, n := range r.notes(kind) {
		if n.Title == "" {
			bs = append(bs, r.block(n))
			own = own || isIntro(n)
			continue
		}
		titled = append(titled, r.block(r.withFields(n)))
	}
	if slices.Contains(introKinds, kind) && !own {
		var intro []block
		for _, body := range sectionIntros()[kind] {
			intro = append(intro, block{text: body, list: isListItem(firstLine(body))})
		}
		bs = append(intro, bs...)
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

// headerSlots are the header's Origin and Related Plans lines, which fillHeader fills from the plan's links.
const headerSlots = "- **Origin**:\n- **Related Plans**:"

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

// sections writes every H2 but Blockers and Links. The workflow comes first, so an agent has it before the tasks,
// then the plan's Agent Instructions, wherever they were added. Artifacts go right under the Task List, where they're
// seen: one that's for the whole plan shows in no task's row.
func (r renderer) sections(st style) []string {
	var out []string
	if st.workflow {
		out = append(out, renderWorkflow())
	}
	for _, s := range instructionsFirst(r.sectionList()) {
		if (s.kind == plan.NoteWorkflow || s.note != nil && isWorkflow(*s.note)) && !st.stored { // a second one has no kind
			continue
		}
		out = append(out, r.renderSection(s))
		if st.artifacts && s.kind == plan.NoteTaskList {
			out = append(out, renderArtifacts(r.doc))
		}
	}
	return out
}

// instructionsFirst moves the Agent Instructions section ahead of every other but an old plan's own Task Update
// Workflow, so it renders where an agent reads it first. The rest keep their order.
func instructionsFirst(list []section) []section {
	i := slices.IndexFunc(list, func(s section) bool { return s.kind == plan.NoteInstructions })
	if i < 0 {
		return list
	}
	s := list[i]
	list = slices.Delete(slices.Clone(list), i, i+1)
	at := slices.IndexFunc(list, func(s section) bool {
		return s.kind != plan.NoteWorkflow && (s.note == nil || !isWorkflow(*s.note))
	})
	if at < 0 {
		at = len(list)
	}
	return slices.Insert(list, at, s)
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

// keys are the names the renderer's replace and add maps know s by: its handle, and its section note's ID.
func (s section) keys() []string {
	var keys []string
	if name := handleOf(s.kind); name != "" {
		keys = append(keys, handleKey(name))
	}
	if s.note != nil {
		keys = append(keys, s.note.ID)
	}
	return keys
}

// renderSection writes one H2 and what's under it. A section with a handle has it on its heading, even when a section
// note from before handles is stored for it.
func (r renderer) renderSection(s section) string {
	for _, k := range s.keys() {
		if text, ok := r.replace[k]; ok {
			return text
		}
	}
	{
		var head, body string
		switch {
		case handleOf(s.kind) != "":
			head = "## " + headingFor(s.kind) + " " + sectionComment(s.kind, r.version[s.kind])
			if s.note != nil { // text a section note got under the heading before handles
				body = strings.Trim(s.note.Body, "\n")
			}
		case s.note == nil:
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
		for _, k := range s.keys() {
			if r.add[k] != "" {
				parts = append(parts, r.add[k])
			}
		}
		if len(parts) == 0 {
			return head
		}
		return head + "\n\n" + strings.Join(parts, "\n\n")
	}
}

// hasContent reports whether a known section is rendered. Every section of the template is, even empty, as a plan made
// from the template shows it; gad's workflow is written apart, and Additional Notes only when a plan still has them.
func (r renderer) hasContent(kind plan.NoteKind) bool {
	if rendersHeading(kind) {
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

// rendersHeading reports whether Render writes the heading of a known section whatever the plan has: every section of
// the template's but gad's workflow, which is written apart, and Additional Notes, which is gone.
func rendersHeading(kind plan.NoteKind) bool {
	return kind != "" && kind != plan.NoteWorkflow && kind != plan.NoteAdditional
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
				t.Priority.Label() + " | " + comments + idComment(idTask, t.ID) + " |")
		}
	}
	return b.String()
}

// cell escapes a table cell's pipes; Parse turns \| back into |.
func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }
