package mdplan

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"gad/internal/plan"

	gast "github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
)

// The appendices: a plan's blockers and links are tables at its end, "## Blockers" and
// "## Links", and its artifacts one under the Task List, "## Artifacts" (artifacts.go), one row per row, each row's ID in a comment at the
// end of its last cell. They are the source. The Brief comments' blocker summary and short links,
// the ⏩ cells' "Moved to"/"Replaced by" and the header's **Origin** and **Related Plans** values
// are drawn from them by render, and skipped by parse. Both directions use the functions in this file, so they agree.

const (
	blockersHeading  = "Blockers"
	linksHeading     = "Links"
	artifactsHeading = "Artifacts"
)

var (
	blockerColumns  = []string{"Task", "Waits on", "Kind", "Note", "State"}
	linkColumns     = []string{"From", "Kind", "To", "Note"}
	artifactColumns = []string{"Artifact", "Title", "Tasks"}
	appendixColumns = map[string][]string{blockersHeading: blockerColumns, linksHeading: linkColumns, artifactsHeading: artifactColumns}
)

// appendixKind reports which appendix an H2 title names, or "".
func appendixKind(title string) string {
	switch strings.ToLower(strings.Join(strings.Fields(title), " ")) {
	case "blockers":
		return blockersHeading
	case "links":
		return linksHeading
	case "artifacts":
		return artifactsHeading
	}
	return ""
}

func tableHead(cols []string) string {
	var head, rule strings.Builder
	head.WriteString("|")
	rule.WriteString("|")
	for _, c := range cols {
		head.WriteString(" " + c + " |")
		rule.WriteString(strings.Repeat("-", len(c)+2) + "|")
	}
	return head.String() + "\n" + rule.String()
}

func taskByID(d plan.Document, id string) (plan.Task, bool) {
	for _, t := range d.Tasks {
		if t.ID == id {
			return t, true
		}
	}
	return plan.Task{}, false
}

// waitsOn is a blocker's Waits on cell: a task number, "<plan-slug>:1.1", "user", a date, or —.
func waitsOn(b plan.Blocker, d plan.Document) string {
	switch b.Kind {
	case plan.BlockerTask:
		if t, ok := taskByID(d, string(b.BlockingTaskID)); ok {
			return t.Slug
		}
		if b.BlockingTaskRef != nil {
			return *b.BlockingTaskRef
		}
		return string(b.BlockingTaskID)
	case plan.BlockerUser:
		return "user"
	case plan.BlockerDate:
		if b.NotBefore != nil {
			return *b.NotBefore
		}
	}
	return "—"
}

// state is a blocker's State cell. open and satisfied are worked out for people and not read
// back; only "cleared <date>: <outcome>" is data. A blocking task in another plan is judged by
// blocking_task_status, which gad fills on load; without it (a document made by convert), open.
func state(b plan.Blocker, d plan.Document, today string) string {
	if b.ClearedAt != nil {
		s := "cleared " + (*b.ClearedAt)[:min(10, len(*b.ClearedAt))]
		if b.Outcome != nil && *b.Outcome != "" {
			s += ": " + *b.Outcome
		}
		return s
	}
	switch b.Kind {
	case plan.BlockerTask:
		if t, ok := taskByID(d, string(b.BlockingTaskID)); ok && (t.Status == plan.StatusCompleted || t.Status == plan.StatusSkipped) {
			return "satisfied"
		}
		if s := b.BlockingTaskStatus; s != nil && (*s == plan.StatusCompleted || *s == plan.StatusSkipped) {
			return "satisfied"
		}
	case plan.BlockerDate:
		if b.NotBefore != nil && *b.NotBefore <= today {
			return "satisfied"
		}
	}
	return "open"
}

// linkTo is a link's To cell: a task number in this plan, "<plan-slug>" or "<plan-slug>:2.1" for
// a stored target elsewhere, or an orphan's text.
func linkTo(l plan.Link, d plan.Document) string {
	if !l.Orphan && string(l.ToPlanID) == d.Plan.ID {
		if t, ok := taskByID(d, string(l.ToTaskID)); ok {
			return t.Slug
		}
	}
	if l.ToRef != nil {
		return *l.ToRef // an orphan's text, as written, or a stored target's display ref
	}
	if l.ToTaskID != "" {
		return string(l.ToTaskID)
	}
	return string(l.ToPlanID)
}

// summary is what the Task List's Brief comments cell shows in front of the task's own comments:
// its uncleared blockers (one or two named, "Waits on 2.1, user: approve the schema"; three or
// more counted, "3 blockers", naming other plans, "3 blockers, incl. plan-b"), then where its
// work went ("Moved to plan-b:3.2", "Replaced by 4.1"). Parts are joined with "; ".
func summary(t plan.Task, d plan.Document) string {
	var parts []string
	items, plans := blockerItems(t, d)
	switch {
	case len(items) == 0:
	case len(items) <= 2:
		parts = append(parts, "Waits on "+strings.Join(items, ", "))
	default:
		s := fmt.Sprintf("%d blockers", len(items))
		if len(plans) > 0 {
			s += ", incl. " + strings.Join(plans, ", ")
		}
		parts = append(parts, s)
	}
	for _, l := range d.Links {
		if string(l.FromTaskID) != t.ID || l.Kind != plan.LinkReplacedBy {
			continue
		}
		verb := "Replaced by "
		if l.Title == "moved" {
			verb = "Moved to "
		}
		parts = append(parts, verb+linkTo(l, d))
	}
	return strings.Join(parts, "; ")
}

// blockerItems lists a task's uncleared blockers as the summary names them ("2.1",
// "plan-b:1.1", "user: approve the schema"), in table order, and the other plans they name.
func blockerItems(t plan.Task, d plan.Document) (items, plans []string) {
	for _, b := range d.Blockers {
		if b.TaskID != t.ID || b.ClearedAt != nil {
			continue
		}
		var item string
		switch b.Kind {
		case plan.BlockerUser:
			item = "user: " + b.Title
		case plan.BlockerExternal:
			item = b.Title
		default:
			item = waitsOn(b, d)
		}
		items = append(items, item)
		if b.Kind == plan.BlockerTask && b.BlockingTaskRef != nil {
			if p, _, _ := plan.SplitTaskRef(*b.BlockingTaskRef); !slices.Contains(plans, p) {
				plans = append(plans, p)
			}
		}
	}
	return items, plans
}

// stripListed takes off the front of a Brief comments cell a "Waits on …" clause that lists
// exactly the task's open blockers, in any order: what the template tells agents to write. For
// three or more the summary is a count ("3 blockers"), so the list is the same data said in full,
// and render writes the count in its place. A list that differs is left for the caller to flag.
func stripListed(cell string, items []string) string {
	if len(items) == 0 {
		return cell
	}
	clause, rest, _ := strings.Cut(cell, "; ")
	listed, ok := strings.CutPrefix(clause, "Waits on ")
	if !ok {
		return cell
	}
	want := strings.Split(strings.Join(items, ", "), ", ")
	got := strings.Split(listed, ", ")
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		return cell
	}
	return rest
}

// withSummary is the Brief comments cell: the summary, the task's comments, then its short links.
func withSummary(t plan.Task, d plan.Document) string {
	return joinShortLinks(summaryAndComments(t, d), shortLinks(t, d))
}

func summaryAndComments(t plan.Task, d plan.Document) string {
	s := summary(t, d)
	c := ""
	if t.Comments != nil {
		c = *t.Comments
	}
	switch {
	case s == "":
		return c
	case c == "":
		return s
	case strings.ContainsAny(c[:1], ",.:"):
		return s + c // "Waits on 5.1, which is skipped"
	case c[0] == '(':
		return s + " " + c // "Waits on 8.3 (8.2 ✅)"
	}
	return s + "; " + c
}

// stripSummary takes the summary off the front of a Brief comments cell: the cell is the
// summary alone, or the summary followed by anything that doesn't continue its last word. A cell
// that doesn't start with it keeps all its text (render then puts the summary in front, and the
// next convert takes it off again).
func stripSummary(cell, s string) string {
	if s == "" || !strings.HasPrefix(cell, s) {
		return cell
	}
	rest := cell[len(s):]
	if rest != "" && !strings.ContainsAny(rest[:1], " ;,.:") {
		return cell // "Waits on 2.1" is not the start of "Waits on 2.10"
	}
	if r, ok := strings.CutPrefix(rest, "; "); ok {
		return r
	}
	return strings.TrimLeft(rest, " ") // keeps ", which is skipped" as withSummary joins it
}

var staleRe = func() *regexp.Regexp {
	item := `(?:[a-z0-9][a-z0-9._-]*:)?[0-9]+[A-Z]*\.[0-9]+[A-Z]*|[0-9]{4}-[0-9]{2}-[0-9]{2}`
	return regexp.MustCompile(`^(?:[0-9]+ blockers(?:, incl\. [a-z0-9._-]+(?:, [a-z0-9._-]+)*)?` +
		`|Waits on (?:` + item + `)(?:, (?:` + item + `))?` +
		`|(?:Moved to|Replaced by) (?:` + item + `))(?:; |$)`)
}()

// stripStale takes off the front of a Brief comments cell the parts that have a summary's exact
// shape ("3 blockers", "Waits on 2.1, plan-b:1.1", "Moved to 4.1"): render writes the summary
// again from the tables. It returns the parts that aren't in the current summary s: they were
// rendered before the appendices changed. Free text ("Waits on the vendor") is never taken.
func stripStale(cell, s string) (string, []string) {
	current := strings.Split(s, "; ")
	var stale []string
	for {
		m := staleRe.FindString(cell)
		if m == "" {
			return cell, stale
		}
		if part := strings.TrimSuffix(m, "; "); !slices.Contains(current, part) {
			stale = append(stale, part)
		}
		cell = cell[len(m):]
	}
}

// headerSlotRe matches the header's **Origin** and **Related Plans** items. With the appendices
// present, parse keeps only "- **Origin**:" (the slot) and render writes the value from links.
var headerSlotRe = regexp.MustCompile(`^([-*+] \*\*(Origin|Related Plans)\*\*:)(.*)$`)

// slotHeader cuts the values of the **Origin** and **Related Plans** items (with their
// continuation lines) from the header's lines. For each value that isn't what d's links render
// there, it calls stale with the line's index in lines, the item's name and the value.
func slotHeader(lines []string, d plan.Document, stale func(i int, name, value string)) []string {
	var out []string
	for i := 0; i < len(lines); i++ {
		m := headerSlotRe.FindStringSubmatch(lines[i])
		if m == nil {
			out = append(out, lines[i])
			continue
		}
		out = append(out, m[1])
		at, value := i, []string{m[3]}
		for i+1 < len(lines) && !isBlank(lines[i+1]) && indent(lines[i+1]) > 0 {
			i++
			value = append(value, lines[i])
		}
		v, _ := cutID(strings.Join(strings.Fields(strings.Join(value, " ")), " "))
		if v != "" && v != slotValue(m[2], d) {
			stale(at, m[2], v)
		}
	}
	return out
}

// slotValue is what render writes after **Origin** or **Related Plans** (name): each link of
// that kind from the plan, its target then its title in parentheses, or (none).
func slotValue(name string, d plan.Document) string {
	return slotRefs(name, d, func(l plan.Link) string { return linkTo(l, d) })
}

// slotRefs is slotValue with each target written by ref.
func slotRefs(name string, d plan.Document, ref func(plan.Link) string) string {
	kind := plan.LinkOrigin
	if name == "Related Plans" {
		kind = plan.LinkRelated
	}
	var refs []string
	for _, ln := range d.Links {
		if ln.Kind != kind || ln.FromTaskID != "" {
			continue
		}
		r := ref(ln)
		if ln.Title != "" {
			r += " (" + ln.Title + ")"
		}
		refs = append(refs, r)
	}
	if len(refs) == 0 {
		return "(none)"
	}
	return strings.Join(refs, ", ")
}

// fillHeader writes the links into the header's slots: each target, then its title in
// parentheses, or (none).
func fillHeader(body string, d plan.Document) string {
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		l, id := cutID(l)
		m := headerSlotRe.FindStringSubmatch(l)
		if m == nil || m[3] != "" {
			continue
		}
		lines[i] = m[1] + " " + slotValue(m[2], d)
		if id != "" {
			lines[i] += " " + idComment(idNote, id)
		}
	}
	return strings.Join(lines, "\n")
}

// renderAppendices writes the two tables at the end, every row with its ID. A plan with none keeps the
// header row alone.
func renderAppendices(d plan.Document, today string) string {
	var b strings.Builder
	b.WriteString("## " + blockersHeading + "\n\n" + tableHead(blockerColumns))
	for _, bl := range d.Blockers {
		t, _ := taskByID(d, bl.TaskID)
		b.WriteString(row(t.Slug, cell(waitsOn(bl, d)), string(bl.Kind), cell(bl.Title), cell(state(bl, d, today))+" "+idComment(idBlocker, bl.ID)))
	}
	b.WriteString("\n\n## " + linksHeading + "\n\n" + tableHead(linkColumns))
	for _, l := range d.Links {
		from := "plan"
		if t, ok := taskByID(d, string(l.FromTaskID)); ok {
			from = t.Slug
		}
		b.WriteString(row(from, string(l.Kind), cell(linkTo(l, d)), strings.TrimLeft(cell(l.Title)+" "+idComment(idLink, l.ID), " ")))
	}
	return b.String()
}

// row is a table row, starting a new line: "| a | b |", or "| a | |" for an empty cell.
func row(cells ...string) string {
	var b strings.Builder
	b.WriteString("\n|")
	for _, c := range cells {
		if c == "" {
			b.WriteString(" |")
		} else {
			b.WriteString(" " + c + " |")
		}
	}
	return b.String()
}

func today() string { return time.Now().Format("2006-01-02") }

var (
	// xplanTaskRe is a task in another plan, plan-b:1.1; oldXplanRe the form before it,
	// plan-b 1.1, which is an error naming the new form.
	xplanTaskRe = regexp.MustCompile(`^([^\s:]+):([0-9]+[A-Z]*\.[0-9]+[A-Z]*)$`)
	oldXplanRe  = regexp.MustCompile(`^([^\s:]+) ([0-9]+[A-Z]*\.[0-9]+[A-Z]*)$`)
	clearedRe   = regexp.MustCompile(`^cleared ([0-9]{4}-[0-9]{2}-[0-9]{2})(?:: (.*))?$`)
)

// appendices reads the "## Blockers", "## Links" and "## Artifacts" tables into d, strictly: each
// cell is checked, and a bad row fails the conversion, naming the row. It reports which were found.
func (p *parser) appendices(root gast.Node, d *plan.Document) (found map[string]bool) {
	found = map[string]bool{}
	taskBySlug := map[string]plan.Task{}
	for _, t := range d.Tasks {
		if t.Kind.InTaskList() {
			taskBySlug[t.Slug] = t
		}
	}
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		h, ok := n.(*gast.Heading)
		if !ok || h.Level != 2 {
			continue
		}
		kind := appendixKind(stripID(p.text(h)))
		if kind == "" {
			continue
		}
		hStart, _, _ := p.blockSource(h)
		if found[kind] {
			p.fail(hStart, "a second ## %s section; a plan has one", kind)
			continue
		}
		var table *east.Table
		for m := h.NextSibling(); m != nil; m = m.NextSibling() {
			if mh, ok := m.(*gast.Heading); ok && mh.Level <= 2 {
				break
			}
			if t, ok := m.(*east.Table); ok {
				table = t
				break
			}
		}
		// A second table would be skipped, its rows lost: refuse it.
		if table != nil {
			for m := table.NextSibling(); m != nil; m = m.NextSibling() {
				if mh, ok := m.(*gast.Heading); ok && mh.Level <= 2 {
					break
				}
				if _, ok := m.(*east.Table); ok {
					p.fail(hStart, "a second table in the ## %s section; put every row in one table", kind)
					break
				}
			}
		}
		if table == nil && kind == artifactsHeading {
			p.fail(hStart, "the ## Artifacts section has no table: gad keeps a plan's files and web pages there. If it's a section of your own, rename it; gad adds its own on push")
			continue
		}
		if table == nil {
			p.fail(hStart, "the ## %s section has no table; a plan with none keeps the header row alone", kind)
			continue
		}
		cols := appendixColumns[kind]
		found[kind] = true
		for r := table.FirstChild(); r != nil; r = r.NextSibling() {
			if hdr, ok := r.(*east.TableHeader); ok {
				var got []string
				for c := hdr.FirstChild(); c != nil; c = c.NextSibling() {
					s := ""
					if lines := c.Lines(); lines != nil && lines.Len() > 0 {
						s = strings.TrimSpace(string(p.src[lines.At(0).Start:lines.At(0).Stop]))
					}
					got = append(got, s)
				}
				if !slices.EqualFunc(got, cols, strings.EqualFold) {
					p.fail(hStart, "## %s has columns %s, want %s", kind, strings.Join(got, " | "), strings.Join(cols, " | "))
					break
				}
				continue
			}
			row := r.(*east.TableRow)
			start := row.Pos()
			if got := p.rawCellCount(start); got != len(cols) {
				p.fail(start, "## %s row has %d cells, want %d", kind, got, len(cols))
				continue
			}
			cells := p.cells(row)
			switch kind {
			case blockersHeading:
				p.blockerRow(start, cells, d, taskBySlug)
			case linksHeading:
				p.linkRow(start, cells, d, taskBySlug)
			default:
				p.artifactRow(start, cells, d, taskBySlug)
			}
		}
	}
	return found
}

func (p *parser) blockerRow(start int, cells []string, d *plan.Document, taskBySlug map[string]plan.Task) {
	st, id := cutID(cells[4])
	if id == "" {
		id = p.gen()
	}
	b := plan.Blocker{ID: id, PlanID: d.Plan.ID, Title: cells[3]} // Parse derives the slug
	t, ok := taskBySlug[cells[0]]
	if !ok {
		p.fail(start, "## Blockers: Task %q is not a task in the Task List", cells[0])
		return
	}
	b.TaskID = t.ID
	waits := cells[1]
	switch b.Kind = plan.BlockerKind(strings.ToLower(cells[2])); b.Kind {
	case plan.BlockerTask:
		if on, ok := taskBySlug[waits]; ok {
			b.BlockingTaskID = plan.NullID(on.ID)
		} else if m := xplanTaskRe.FindStringSubmatch(waits); m != nil {
			ref := plan.TaskRef(m[1], m[2])
			b.BlockingTaskRef = &ref
		} else if m := oldXplanRe.FindStringSubmatch(waits); m != nil {
			p.fail(start, "## Blockers: Waits on %q: write a task in another plan as %s", waits, plan.TaskRef(m[1], m[2]))
			return
		} else if taskSlugRe.MatchString(waits) {
			p.fail(start, "## Blockers: Waits on %q is not a task in the Task List", waits)
			return
		} else {
			p.fail(start, "## Blockers: Waits on %q: a task blocker waits on a task number (2.1) or <plan-slug>:2.1", waits)
			return
		}
	case plan.BlockerUser:
		if !strings.EqualFold(waits, "user") {
			p.fail(start, "## Blockers: Waits on %q: a user blocker's Waits on is user", waits)
			return
		}
		if b.Title == "" {
			p.fail(start, "## Blockers: a user blocker needs a Note (what it waits for)")
			return
		}
	case plan.BlockerDate:
		if _, err := time.Parse("2006-01-02", waits); err != nil {
			p.fail(start, "## Blockers: Waits on %q: a date blocker's Waits on is a day, YYYY-MM-DD", waits)
			return
		}
		b.NotBefore = &waits
	case plan.BlockerExternal:
		if waits != "—" && waits != "-" && waits != "" {
			p.fail(start, "## Blockers: Waits on %q: an external blocker's Waits on is —; put what it waits for in Note", waits)
			return
		}
		if b.Title == "" {
			p.fail(start, "## Blockers: an external blocker needs a Note (what it waits for)")
			return
		}
	default:
		p.fail(start, "## Blockers: unknown Kind %q (want task, user, date or external)", cells[2])
		return
	}
	switch s := strings.ToLower(strings.TrimSpace(st)); {
	case s == "open" || s == "satisfied":
	case clearedRe.MatchString(st):
		m := clearedRe.FindStringSubmatch(st)
		if _, err := time.Parse("2006-01-02", m[1]); err != nil {
			p.fail(start, "## Blockers: State %q: %s is not a real date", st, m[1])
			return
		}
		at := m[1] + "T00:00:00Z" // markdown carries the day; the store keeps a stored time on that day
		b.ClearedAt = &at
		if m[2] != "" {
			b.Outcome = &m[2]
		}
	default:
		p.fail(start, "## Blockers: State %q: want open, satisfied, or cleared YYYY-MM-DD: <outcome>", st)
		return
	}
	d.Blockers = append(d.Blockers, b)
}

func (p *parser) linkRow(start int, cells []string, d *plan.Document, taskBySlug map[string]plan.Task) {
	note, id := cutID(cells[3])
	if id == "" {
		id = p.gen()
	}
	kind := plan.LinkKind(strings.ToLower(cells[1]))
	if !kind.Valid() {
		p.fail(start, "## Links: unknown Kind %q (want origin, related or replaced_by)", cells[1])
		return
	}
	l := plan.Link{ID: id, PlanID: d.Plan.ID, Title: note, Kind: kind} // Parse derives the slug
	switch from := cells[0]; {
	case strings.EqualFold(from, "plan"):
	default:
		t, ok := taskBySlug[from]
		if !ok {
			p.fail(start, "## Links: From %q: want plan or a task number in the Task List", from)
			return
		}
		l.FromTaskID = plan.NullID(t.ID)
	}
	to := cells[2]
	switch t, ok := taskBySlug[to]; {
	case to == "":
		p.fail(start, "## Links: To is empty")
		return
	case ok:
		l.ToPlanID, l.ToTaskID = plan.NullID(d.Plan.ID), plan.NullID(t.ID)
	case taskSlugRe.MatchString(to):
		p.fail(start, "## Links: To %q is not a task in the Task List", to)
		return
	case oldXplanRe.MatchString(to):
		m := oldXplanRe.FindStringSubmatch(to)
		p.fail(start, "## Links: To %q: write a task in another plan as %s", to, plan.TaskRef(m[1], m[2]))
		return
	default:
		// Anything else is text: the store links it when it names a stored plan ("plan-b",
		// "plan-b:2.1"), and keeps it as an orphan otherwise.
		l.Orphan, l.ToRef = true, &to
	}
	d.Links = append(d.Links, l)
}
