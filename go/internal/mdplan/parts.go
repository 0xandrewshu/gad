package mdplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
)

// One part of a plan as markdown: a task, a section or a note. An agent reads one, edits it and sends it back, without a
// file and without the rest of the plan. Its first line has the ID and the plan's version when it was read, so a save can
// tell what the agent changed from what others changed since:
//
//	### Task 2.1 — Cache the results <!-- gad:task:<id> <version> -->
//
// A task is a block of labelled lines (TaskPart). A section or a note is what the plan's file has for it, and is read
// back by putting it in the plan's markdown (RenderWith).

// The names of a task part's fields, besides those of plan.FieldNames. They're the keys of a task's JSON, except waits_on
// and entry.
const (
	FieldTitle    = "title"
	FieldSlug     = "slug"
	FieldStatus   = "status"
	FieldPriority = "priority"
	FieldComments = "comments"
	FieldWaitsOn  = "waits_on"
	FieldBlocks   = "blocks"
	FieldEntry    = "entry" // a Task Breakdown entry that is free text, not fields
)

// partLabels are the labels of a task part, in the order it's written in.
var partLabels = []struct{ label, field string }{
	{"Status", FieldStatus},
	{"Priority", FieldPriority},
	{"Waits on", FieldWaitsOn},
	{"Blocks", FieldBlocks},
	{"Brief comments", FieldComments},
	{"Design", "design"},
	{"Relevant files", "relevant_files"},
	{"Unknowns / risks", "unknowns"},
	{"Verification", "verification"},
	{"Entry", FieldEntry},
}

// PartLabel is the label of a task part's field, for messages.
func PartLabel(field string) string {
	for _, l := range partLabels {
		if l.field == field {
			return l.label
		}
	}
	return map[string]string{FieldTitle: "title", FieldSlug: "number"}[field]
}

var (
	partLabelRe = regexp.MustCompile(`^\*\*(Status|Priority|Waits on|Blocks|Brief comments|Design|Relevant files|Unknowns / risks|Unknowns / blockers|Verification|Entry)\*\*:(.*)$`)
	taskTitleRe = regexp.MustCompile(`^Task ([0-9]+[A-Z]*\.[0-9]+[A-Z]*|todo-[0-9]+)(?:\s*(?:—|–|-|:)\s*(.*))?$`)
)

// TaskPart is a task as it was sent: only the fields that it has. An empty one is cleared.
type TaskPart struct {
	ID      string // "" for a new task
	Version string
	Fields  map[string]string
}

// IsMarkdown reports whether a command's input is markdown: it isn't empty, and it isn't JSON or the start of it.
func IsMarkdown(src []byte) bool {
	t := bytes.TrimSpace(src)
	return len(t) > 0 && t[0] != '{' && t[0] != '[' && !json.Valid(t)
}

// partLines splits a part into lines, and says which are in fenced code. It refuses a code block that isn't closed: the
// rest of the plan would be read as part of it.
func partLines(src []byte) (lines []string, fence []bool, err error) {
	lines = strings.Split(strings.Trim(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n"), "\n")
	open, at := "", 0
	for i, l := range lines {
		run := fenceRun(l)
		switch {
		case run == "":
		case open == "":
			open, at = run, i+1
		case run[0] == open[0] && len(run) >= len(open) && strings.TrimSpace(strings.TrimLeft(l, " ")[len(run):]) == "":
			open = ""
		}
	}
	if open != "" {
		return nil, nil, fmt.Errorf("line %d: the code block that starts here is never closed", at)
	}
	return lines, fences(lines), nil
}

// ParseTasks reads one or more tasks, each a "### Task 2.1 — <title>" heading and labelled lines.
func ParseTasks(src []byte) ([]TaskPart, error) {
	lines, fence, err := partLines(src)
	if err != nil {
		return nil, err
	}
	var heads []int
	for i := range lines {
		lv, _ := headingAt(lines, fence, i)
		switch {
		case lv == 3:
			heads = append(heads, i)
		case lv == 1 || lv == 2:
			return nil, fmt.Errorf("line %d: %q is a title or a section; a task starts with ### Task 2.1 — <title> "+
				"(Project Background and Agent Instructions are set with gad plans update, a whole plan with gad plans create)", i+1, clip(lines[i]))
		case len(heads) == 0 && !isBlank(lines[i]):
			return nil, fmt.Errorf("line %d: %q comes before the task's heading, ### Task 2.1 — <title>", i+1, clip(lines[i]))
		}
	}
	if len(heads) == 0 {
		return nil, errors.New("no task: it starts with a heading, ### Task 2.1 — <title>")
	}
	var out []TaskPart
	for k, at := range heads {
		end := len(lines)
		if k+1 < len(heads) {
			end = heads[k+1]
		}
		p, err := parseTask(lines[at:end], fence[at:end], at+1)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// parseTask reads the lines of one task, the first of which is line number first of the input.
func parseTask(lines []string, fence []bool, first int) (TaskPart, error) {
	p := TaskPart{Fields: map[string]string{}}
	_, text := heading(lines[0])
	m := idSuffixRe.FindStringSubmatch(text)
	if m != nil {
		if m[1] != idTask && m[1] != idTodo {
			return p, fmt.Errorf("line %d: this is a %s, not a task: set Project Background or Agent Instructions with gad plans update, and add to the Work Log with gad log create", first, m[1])
		}
		p.ID, p.Version = m[2], m[3]
	}
	title, _ := cutID(text)
	title = strings.TrimSpace(title)
	if m := taskTitleRe.FindStringSubmatch(title); m != nil {
		p.Fields[FieldSlug], title = m[1], strings.TrimSpace(m[2])
	}
	if title != "" {
		p.Fields[FieldTitle] = title
	}
	todo := plan.ValidTodoSlug(p.Fields[FieldSlug])

	type found struct {
		field, first string
		line         int
	}
	var fs []found
	for i := 1; i < len(lines); i++ {
		if fence[i] || len(fs) > 0 && (fs[len(fs)-1].field == FieldEntry || todo && fs[len(fs)-1].field == FieldComments) {
			continue // free text, up to the end
		}
		m := partLabelRe.FindStringSubmatch(lines[i])
		if m == nil {
			if len(fs) == 0 && !isBlank(lines[i]) {
				return p, fmt.Errorf("line %d: %q isn't under a label, so it wouldn't be kept; a task's text goes in **Design**, "+
					"**Relevant files**, **Unknowns / risks** or **Verification**", first+i, clip(lines[i]))
			}
			continue
		}
		field := "unknowns"
		for _, l := range partLabels {
			if l.label == m[1] {
				field = l.field
			}
		}
		if slices.ContainsFunc(fs, func(f found) bool { return f.field == field }) {
			return p, fmt.Errorf("line %d: a second **%s**", first+i, m[1])
		}
		fs = append(fs, found{field, strings.TrimPrefix(m[2], " "), i})
	}
	if len(fs) == 0 && len(trimBlank(lines[1:])) > 0 { // only fenced code
		return p, fmt.Errorf("line %d: text that isn't under a label wouldn't be kept", first+1)
	}
	for k, f := range fs {
		end := len(lines)
		if k+1 < len(fs) {
			end = fs[k+1].line
		}
		v := strings.Join(trimBlank(append([]string{f.first}, lines[f.line+1:end]...)), "\n")
		if strings.TrimSpace(v) == "" {
			v = ""
		}
		var err error
		switch f.field {
		case FieldStatus:
			v, err = partStatus(v)
		case FieldPriority:
			v = strings.ToLower(strings.TrimSpace(v))
			if !plan.Priority(v).Valid() {
				err = fmt.Errorf("unknown priority %q (want Highest, High, Medium, Low or Lowest)", v)
			}
		case FieldWaitsOn, FieldBlocks:
			_, err = WaitItems(v)
		}
		if err != nil {
			return p, fmt.Errorf("line %d: %w", first+f.line, err)
		}
		p.Fields[f.field] = v
	}
	return p, nil
}

// partStatus reads a status as the Task List writes it (⌛ In Progress), or as its JSON does (in_progress).
func partStatus(v string) (string, error) {
	if plan.Status(v).Valid() {
		return v, nil
	}
	emoji, words := splitEmoji(v)
	if s, ok := statusWords[strings.ToLower(strings.Join(strings.Fields(words), " "))]; ok {
		return string(s), nil
	}
	if s, ok := statusEmoji[emoji]; ok && words == "" {
		return string(s), nil
	}
	return "", fmt.Errorf("unknown status %q (want TODO, In Progress, Completed, Skipped, Paused or Blocked)", v)
}

var waitItemRe = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|[^\s,"]+`)

// WaitItems reads what a task waits on: "2.1, B1, plan-b:1.1, 2026-12-10, \"the vendor's reply\"". Items are separated by
// commas or "and". What's outside gad is in quotes.
func WaitItems(v string) ([]string, error) {
	if s := strings.TrimSpace(v); s == "" || s == "—" || s == "-" || s == "(none)" || strings.EqualFold(s, "none") {
		return nil, nil
	}
	var out []string
	for _, it := range waitItemRe.FindAllString(v, -1) {
		if it == "and" {
			continue
		}
		if !strings.HasPrefix(it, `"`) && !waitRefRe.MatchString(it) {
			return nil, fmt.Errorf("waits on %q: want a task (2.1), a question or an action (B1), either of them in another plan "+
				"(<plan-slug>:2.1), a day (2026-12-10), or what's outside gad, in quotes", it)
		}
		if !slices.Contains(out, it) {
			out = append(out, it)
		}
	}
	if rest := strings.Trim(waitItemRe.ReplaceAllString(v, ""), ", \t\n"); rest != "" {
		return nil, fmt.Errorf("waits on %q: a quote isn't closed", v)
	}
	return out, nil
}

var waitRefRe = regexp.MustCompile(`^(?:(?:[^\s:]+:)?(?:[0-9]+[A-Z]*\.[0-9]+[A-Z]*|B[1-9][0-9]*)|[0-9]{4}-[0-9]{2}-[0-9]{2})$`)

// WaitRow is one thing that a task waits on: as WaitItems reads it, and the ID of the blocker or the wait that says so.
type WaitRow struct{ Item, ID string }

// TaskWaits is what t waits on: what isn't resolved, in the order of the Blockers table.
func TaskWaits(t plan.Task, d plan.Document) []WaitRow {
	var out []WaitRow
	for _, b := range d.Blockers {
		if b.ResolvedAt != nil || string(b.TaskID) != t.ID {
			continue
		}
		item := waitsOn(b, d)
		if b.Kind == plan.BlockerExternal {
			item = strconv.Quote(b.Title)
		}
		out = append(out, WaitRow{item, b.ID})
	}
	for _, w := range d.Waits {
		if string(w.TaskID) != t.ID {
			continue
		}
		if waitOpen(w, d) {
			out = append(out, WaitRow{waitName(w, d), w.ID})
		}
	}
	return out
}

// Entry is the Task Breakdown entry of a task whose entry is free text instead of fields, or nil.
func Entry(t plan.Task, d *plan.Document) *plan.Note {
	var out *plan.Note
	for i := range d.Notes {
		if n := &d.Notes[i]; n.Kind == plan.NoteBreakdown && string(n.TaskID) == t.ID {
			if out != nil {
				return nil // several entries about it: each is changed as a note
			}
			out = n
		}
	}
	if out == nil || strings.TrimSpace(out.Body) == "" {
		return nil
	}
	return out
}

// SplitEntry reads a free text entry as fields, in plan.FieldNames order, if it's only their labels.
func SplitEntry(body string) ([4]*string, bool) {
	fields, why := splitFields(body)
	return fields, why == ""
}

// RenderTask writes a task of d as a part, read at version.
func RenderTask(t plan.Task, d plan.Document, version string) []byte {
	id := t.ID
	if version != "" {
		id += " " + version
	}
	typ := idTask
	if !t.Kind.InTaskList() {
		typ = idTodo
	}
	var b strings.Builder
	b.WriteString("### Task " + t.Slug + " — " + t.Title + " " + idComment(typ, id) + "\n")
	b.WriteString("\n**Status**: " + statusCell[t.Status] + "\n**Priority**: " + t.Priority.Label())
	if t.Kind.InTaskList() {
		var items []string
		for _, w := range TaskWaits(t, d) {
			items = append(items, w.Item)
		}
		b.WriteString("\n" + strings.TrimRight("**Waits on**: "+strings.Join(items, ", "), " "))
	}
	if t.Comments != nil && strings.TrimSpace(*t.Comments) != "" {
		sep := " "
		if blockLineRe.MatchString(firstLine(*t.Comments)) {
			sep = "\n"
		}
		b.WriteString("\n**Brief comments**:" + sep + *t.Comments)
	}
	if t.HasFields() {
		b.WriteString("\n\n" + renderFields(t))
	} else if n := Entry(t, &d); n != nil {
		b.WriteString("\n\n**Entry**:\n\n" + strings.Trim(n.Body, "\n"))
	}
	b.WriteString("\n")
	return []byte(b.String())
}

// NotePart is a section or a note as it was sent.
type NotePart struct {
	ID      string // "" for a new one
	Version string
	Title   string // a section's heading
	Section string // the section's handle, for one known by its name (Project Background, Agent Instructions)
	Text    string // the part without the version, or, for text to add to a section, what's under its heading
}

// ParseNote reads a section, "## <title>" and all that's under it, or one note of a section: an entry with a "### "
// heading, or a block of text under its ID comment. With add, it reads new text for a section: the section's heading,
// and the text.
func ParseNote(src []byte, add bool) (NotePart, error) {
	lines, fence, err := partLines(src)
	p := NotePart{}
	if err != nil {
		return p, err
	}
	level, text := headingAt(lines, fence, 0)
	if rest, name, version := cutHandle(text); name != "" && level == 2 {
		k, ok := sectionHandles[name]
		if title, _ := cutID(rest); !ok || sectionKind(title) != k {
			return p, fmt.Errorf("line 1: <!-- gad:section:%s --> isn't the handle of ## %s", name, clip(rest))
		}
		p.Section, p.Version = name, version
	} else if level == 0 {
		if text = lines[0]; !idSuffixRe.MatchString(text) {
			return p, fmt.Errorf("line 1: %q: want a section's heading (## Project Background), an entry's (### …), or a block's ID comment", clip(lines[0]))
		}
	}
	if m := idSuffixRe.FindStringSubmatch(text); m != nil {
		switch m[1] {
		case idNote, idLog:
		case idTask, idTodo:
			return p, errors.New("line 1: this is a task; change it with gad tasks update")
		default:
			return p, fmt.Errorf("line 1: this is a %s, not a section or a note", m[1])
		}
		p.ID, p.Version = m[2], m[3]
	}
	for i := range lines {
		lv, t := headingAt(lines, fence, i)
		if lv == 0 || i == 0 && lv != 1 {
			continue
		}
		if lv == 1 || lv == 2 || level == 0 && lv == 3 {
			return p, fmt.Errorf("line %d: the heading %q starts another part of the plan; send each section by itself", i+1, clip(t))
		}
	}
	if level == 2 {
		p.Title, _ = cutID(text)
		if k := appendixKind(p.Title); k != "" {
			return p, fmt.Errorf("## %s isn't a section of text: use gad %s create and update", k, strings.ToLower(k))
		}
		if sectionKind(p.Title) == plan.NoteAdditional {
			return p, fmt.Errorf("## %s is gone: %s", headingFor(plan.NoteAdditional), NotesAreArtifacts)
		}
		if sectionKind(p.Title) == plan.NoteWorkflow {
			return p, fmt.Errorf("## %s is gad's own text, the same in every plan, and can't be changed: put this plan's own rules in ## %s", headingFor(plan.NoteWorkflow), headingFor(plan.NoteInstructions))
		}
		if strings.TrimSpace(p.Title) == "" {
			return p, errors.New("line 1: the section has no title")
		}
	}
	if add {
		if level != 2 {
			return p, errors.New("line 1: new text starts with the heading of the section it goes in, such as ## Work Log")
		}
		if p.ID, p.Version = "", ""; len(trimBlank(lines[1:])) == 0 && sectionKind(p.Title) != "" {
			return p, fmt.Errorf("there's no text under ## %s", p.Title)
		}
		p.Text = strings.Join(trimBlank(lines[1:]), "\n")
		return p, nil
	}
	if p.Version != "" {
		lines[0] = strings.Replace(lines[0], " "+p.Version+" -->", " -->", 1)
	}
	p.Text = strings.Join(trimBlank(lines), "\n")
	return p, nil
}

// RenderNote writes a note of d as a part, read at version: a section note with all that's in its section.
func RenderNote(n plan.Note, d plan.Document, version string) []byte {
	r := newRenderer(d)
	text := ""
	if n.Kind == plan.NoteSection {
		for _, s := range r.sectionList() {
			if s.note != nil && s.note.ID == n.ID {
				text = r.renderSection(s)
			}
		}
	} else {
		text = noteBlock(r.withFields(n)).text
	}
	if version != "" {
		text = strings.Replace(text, idComment(noteType(n), n.ID), idComment(noteType(n), n.ID+" "+version), 1)
		if n.Kind == plan.NoteSection {
			if k := sectionKind(n.Title); handleOf(k) != "" {
				text = strings.Replace(text, sectionComment(k, ""), sectionComment(k, version), 1)
			}
		}
	}
	return []byte(text + "\n")
}

// RenderSection writes the section with the given title as a part, read at version. Blockers, Links and Artifacts, and gad's own workflow section, have no
// version, since they aren't changed as text. When there's no such section, it returns the titles of those there are.
func RenderSection(d plan.Document, title, version string) (text []byte, titles []string) {
	title = strings.TrimSpace(strings.TrimLeft(title, "#"))
	if sectionKind(title) == plan.NoteWorkflow {
		return []byte(renderWorkflow() + "\n"), nil
	}
	if k := sectionKind(title); handleOf(k) != "" {
		r := newRenderer(d)
		r.version = map[plan.NoteKind]string{k: version}
		for _, s := range r.sectionList() {
			if s.kind == k {
				return []byte(r.renderSection(s) + "\n"), nil
			}
		}
	}
	if id := sectionID(d, title); id != "" {
		for _, n := range d.Notes {
			if n.ID == id {
				return RenderNote(n, d, version), nil
			}
		}
	}
	if k := sectionKind(title); k != "" {
		// A standard section with no section note: Render writes its heading.
		if r := newRenderer(d); r.hasContent(k) {
			return []byte(r.renderSection(section{kind: k}) + "\n"), nil
		}
	}
	switch k := appendixKind(title); k {
	case "":
	case artifactsHeading:
		return []byte(renderArtifacts(d) + "\n"), nil
	default:
		blockers, links, _ := strings.Cut(renderAppendices(d, today()), "\n## "+linksHeading+"\n")
		if k == blockersHeading {
			return []byte(strings.TrimRight(blockers, "\n") + "\n"), nil
		}
		return []byte("## " + linksHeading + "\n" + links + "\n"), nil
	}
	titles = append(titles, headingFor(plan.NoteWorkflow))
	for _, s := range newRenderer(d).sectionList() {
		switch {
		case s.note == nil:
			titles = append(titles, headingFor(s.kind))
		case !isWorkflow(*s.note):
			titles = append(titles, s.note.Title)
		}
	}
	return nil, append(titles, artifactsHeading, blockersHeading, linksHeading)
}

// SectionKey names the section with the given handle to RenderWith, as a note's ID names its note.
func SectionKey(handle string) string { return handleKey(handle) }

// RenderWith writes doc as markdown with text in place of the note with the given ID, and with a section note's ID or a
// section's handle (SectionKey), in place of its whole section. It also returns the line that text starts on.
func RenderWith(doc plan.Document, id, text string) (src []byte, line int) {
	r := newRenderer(doc)
	r.replace = map[string]string{id: text}
	return withLine(r.document("", style{artifacts: true, workflow: true}), text)
}

// RenderAdding writes doc as markdown with text added at the end of the section with the given title. It adds the section
// if there's none: one that the template has goes in its place there, and any other goes last.
func RenderAdding(doc plan.Document, title, text string, gen plan.IDGen) (src []byte, line int) {
	doc.Notes = slices.Clone(doc.Notes)
	id := sectionID(doc, title)
	if name := handleOf(sectionKind(title)); name != "" {
		id = handleKey(name)
	} else if id == "" {
		id = gen()
		at, kind := len(doc.Notes), sectionKind(title)
		for i, n := range doc.Notes {
			if n.Kind == plan.NoteSection && kind != "" && sectionKind(n.Title) != "" && orderOf(sectionKind(n.Title)) > orderOf(kind) {
				at = i
				break
			}
		}
		doc.Notes = slices.Insert(doc.Notes, at, plan.Note{ID: id, PlanID: doc.Plan.ID, Kind: plan.NoteSection, Title: title})
		doc.SortNotes()
	}
	r := newRenderer(doc)
	r.add = map[string]string{id: text}
	return withLine(r.document("", style{artifacts: true, workflow: true}), text)
}

// sectionID is the ID of the section note with the given title, as sections are matched when a plan is read.
func sectionID(doc plan.Document, title string) string {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	for _, n := range doc.Notes {
		if n.Kind == plan.NoteSection && (norm(n.Title) == norm(title) || sectionKind(title) != "" && sectionKind(n.Title) == sectionKind(title)) {
			return n.ID
		}
	}
	return ""
}

func withLine(src []byte, text string) ([]byte, int) {
	return src, bytes.Count(src[:max(bytes.LastIndex(src, []byte(text)), 0)], []byte("\n")) + 1
}

var idCommentRe = regexp.MustCompile(`<!-- gad:[^>]*-->`)

// Replace puts text in the place of old in a plan's markdown, outside the ID comments. It returns the lines that old is on.
func Replace(src []byte, old, text string) (out []byte, lines []int) {
	var b bytes.Buffer
	at := 0
	piece := func(end int) {
		for {
			i := bytes.Index(src[at:end], []byte(old))
			if i < 0 {
				break
			}
			b.Write(src[at : at+i])
			lines = append(lines, bytes.Count(src[:at+i], []byte("\n"))+1)
			b.WriteString(text)
			at += i + len(old)
		}
		b.Write(src[at:end])
		at = end
	}
	for _, m := range idCommentRe.FindAllIndex(src, -1) {
		piece(m[0])
		b.Write(src[m[0]:m[1]])
		at = m[1]
	}
	piece(len(src))
	return b.Bytes(), lines
}

// ParseNew is Parse for a new plan that's sent as markdown. Each wait may be written once: "Waits on 1.1, B1" in Brief
// comments is enough, and the sections for what gad keeps in tables may be left out.
func ParseNew(src []byte, slug string, gen plan.IDGen) (plan.Document, []Warning, error) {
	src, err := WithDraft(src, slug)
	if err != nil {
		_, warnings, err := Parse(src, slug, gen) // with the warnings
		return plan.Document{}, warnings, err
	}
	return parseWith(&parser{src: src, gen: gen, readWaits: true}, slug, false)
}

// addWaits makes a blocker of each item of the "Waits on …" that starts a new plan's Brief comments, unless the Blockers
// section has it, and takes those words off. It leaves a list with anything else in it as it is.
func (p *parser) addWaits(t *plan.Task, d *plan.Document) {
	if t.Comments == nil {
		return
	}
	list, ok := strings.CutPrefix(*t.Comments, "Waits on ")
	if !ok {
		return
	}
	rest := ""
	if at := clauseSplitRe.FindStringIndex(list); at != nil {
		list, rest = list[:at[0]], list[at[1]:]
	}
	if m := listedRe.FindString(list); m != "" && !strings.HasPrefix(strings.TrimLeft(list[len(m):], ", "), `"`) {
		if more := strings.TrimLeft(list[len(m):], ", "); strings.Trim(more, ".") != "" { // "1.1, only for the size"
			if rest != "" {
				more += "; " + rest
			}
			list, rest = m, more
		}
	}
	items, err := WaitItems(strings.TrimSuffix(list, "."))
	if err != nil {
		return
	}
	var bs []plan.Blocker
	var ws []plan.Wait
	for _, it := range items {
		b := plan.Blocker{PlanID: d.Plan.ID, TaskID: plan.NullID(t.ID)}
		w := plan.Wait{PlanID: d.Plan.ID, TaskID: plan.NullID(t.ID)}
		if k := slices.IndexFunc(d.Tasks, func(x plan.Task) bool { return x.Slug == it && x.Kind.InTaskList() }); k >= 0 {
			b.Kind, b.BlockingTaskID = plan.BlockerTask, plan.NullID(d.Tasks[k].ID)
		} else if k := slices.IndexFunc(d.Blockers, func(x plan.Blocker) bool { return x.Kind.OnUser() && x.Slug == it }); k >= 0 {
			w.BlockingBlockerID = plan.NullID(d.Blockers[k].ID)
		} else if xplanTaskRe.MatchString(it) {
			b.Kind, b.BlockingTaskRef = plan.BlockerTask, &it
		} else if xplanWaitRe.MatchString(it) {
			w.BlockingRef = &it
		} else if dayRe.MatchString(it) { // a day is something outside gad now
			b.Kind, b.Title = plan.BlockerExternal, "Not before "+it
		} else if title, err := strconv.Unquote(it); err == nil && title != "" {
			b.Kind, b.Title = plan.BlockerExternal, title
		} else {
			return // no such task or question: parse says that it isn't read
		}
		if b.Kind != "" {
			if !slices.ContainsFunc(d.Blockers, func(x plan.Blocker) bool {
				return x.TaskID == b.TaskID && x.Kind == b.Kind && x.BlockingTaskID == b.BlockingTaskID &&
					deref(x.BlockingTaskRef) == deref(b.BlockingTaskRef) &&
					(b.Kind != plan.BlockerExternal || x.Title == b.Title) // a note on another kind says why, not what
			}) {
				b.ID = p.gen()
				bs = append(bs, b)
			}
			continue
		}
		if !slices.ContainsFunc(d.Waits, func(x plan.Wait) bool {
			return x.TaskID == w.TaskID && x.BlockingBlockerID == w.BlockingBlockerID && deref(x.BlockingRef) == deref(w.BlockingRef)
		}) {
			on := string(w.BlockingBlockerID)
			if on == "" {
				on = *w.BlockingRef
			}
			w.ID = plan.WaitID(t.ID, on)
			ws = append(ws, w)
		}
	}
	d.Blockers, d.Waits = append(d.Blockers, bs...), append(d.Waits, ws...)
	t.Comments = &rest
}
