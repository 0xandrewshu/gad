// Package mdplan converts between a markdown plan (the plan-create template) and a
// plan.Document, both ways. Parse reads the header (title, objective, Created) and the Task List
// into the plan, phases and tasks, and every other line into notes and to-dos, so no text is
// lost but that of the Task Update Workflow, which is gad's own (workflow.go). Render writes a document back as markdown. Each item's ID rides in an HTML comment
// (<!-- gad:<type>:<id> -->), so markdown -> JSON -> markdown keeps every ID.
package mdplan

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"gad/internal/plan"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// Warning is a problem that doesn't stop the conversion.
type Warning struct {
	Line    int
	Message string
}

func (w Warning) String() string { return fmt.Sprintf("%d: %s", w.Line, w.Message) }

// Error lists every problem that stopped the conversion, each with its line.
type Error struct {
	Problems []Warning
}

func (e *Error) Error() string {
	parts := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		parts[i] = p.String()
	}
	return strings.Join(parts, "\n")
}

var md = goldmark.New(goldmark.WithExtensions(extension.Table))

// parser holds one Parse call's state.
type parser struct {
	src       []byte
	gen       plan.IDGen
	warnings  []Warning
	errors    []Warning
	objEnd    int            // byte offset just past the objective, or the H1 when there's none
	slots     bool           // both appendices are present: the header's Origin and Related values are summaries
	rowAt     map[string]int // task ID -> offset of its Task List row
	readWaits bool           // "Waits on …" in Brief comments adds what the Blockers section doesn't have (ParseNew)
	rows      []waitRow      // rows of the Blockers table that wait on an entry under it
	keepGad   bool           // keep gad's own text that came without an ID (IsGadText), as sectionIntros needs
}

func (p *parser) line(offset int) int { return bytes.Count(p.src[:offset], []byte("\n")) + 1 }

// offsetOf returns the byte offset where line index i (0-based) starts.
func (p *parser) offsetOf(i int) int {
	off := 0
	for ; i > 0 && off < len(p.src); i-- {
		k := bytes.IndexByte(p.src[off:], '\n')
		if k < 0 {
			return len(p.src)
		}
		off += k + 1
	}
	return off
}

func (p *parser) warn(offset int, format string, a ...any) {
	p.warnings = append(p.warnings, Warning{p.line(offset), fmt.Sprintf(format, a...)})
}

func (p *parser) fail(offset int, format string, a ...any) {
	p.errors = append(p.errors, Warning{p.line(offset), fmt.Sprintf(format, a...)})
}

// Parse reads src as a markdown plan with the given slug, making new IDs with gen in document
// order: the plan, then each phase followed by its tasks, then the appendices' rows, then the
// notes. Warnings don't stop the conversion; an error (an *Error) lists every row that couldn't be
// read. A plan without its "## Blockers" or "## Links" appendix is a *MissingAppendixError, with
// a draft of them. One without "## Artifacts" was written before gad had it, and reads as having
// none (see HasArtifacts).
func Parse(src []byte, slug string, gen plan.IDGen) (plan.Document, []Warning, error) {
	return parseOpts(src, slug, gen, false)
}

// parseOpts is Parse; allowMissing reads a plan without appendices as having none, for Draft.
func parseOpts(src []byte, slug string, gen plan.IDGen, allowMissing bool) (plan.Document, []Warning, error) {
	return parseWith(&parser{src: src, gen: gen}, slug, allowMissing)
}

func parseWith(p *parser, slug string, allowMissing bool) (plan.Document, []Warning, error) {
	made := map[string]bool{} // the IDs gen made: for lines the markdown gave none
	if outer := p.gen; outer != nil {
		p.gen = func() string {
			id := outer()
			for bytes.Contains(p.src, []byte(id)) { // one the file has already: only a test's numbered IDs can be
				id = outer()
			}
			made[id] = true
			return id
		}
	}
	src, gen := p.src, p.gen
	root := md.Parser().Parse(text.NewReader(src))

	lines := strings.Split(strings.TrimSuffix(string(src), "\n"), "\n")
	fence := fences(lines)
	h1 := -1
	for i := range lines {
		if lv, _ := headingAt(lines, fence, i); lv == 1 {
			h1 = i
			break
		}
		if !isBlank(lines[i]) {
			p.fail(0, "line %d: text before the H1 title isn't kept; move it below the title", i+1)
			break
		}
	}
	planID := ""
	if h1 >= 0 {
		_, text := heading(lines[h1])
		_, planID = cutID(text)
	}
	if planID == "" {
		planID = gen()
	}
	d := plan.Document{Plan: plan.Plan{
		ID:   planID,
		Slug: slug,
	}, Phases: []plan.Phase{}, Tasks: []plan.Task{}, Notes: []plan.Note{}, Blockers: []plan.Blocker{}, Waits: []plan.Wait{}, Links: []plan.Link{}, Artifacts: []plan.Artifact{}}
	if slug == "" {
		p.fail(0, "plan slug is empty")
	}
	p.checkIDTypes(lines, fence)
	p.header(root, &d.Plan)
	p.taskList(root, &d)
	var hasBlockers, hasLinks, hasArtifacts bool
	if len(p.errors) == 0 {
		found := p.appendices(root, lines, fence, &d)
		hasBlockers, hasLinks, hasArtifacts = found[blockersHeading], found[linksHeading], found[artifactsHeading]
		p.slots = hasBlockers && hasLinks
	}
	if h1 >= 0 && len(p.errors) == 0 {
		objEnd := h1 + 1
		if p.objEnd > 0 {
			objEnd = p.line(p.objEnd)
		}
		p.sections(lines, fence, objEnd, &d)
		d.SortNotes()
	}

	if len(p.errors) > 0 {
		return plan.Document{}, p.warnings, &Error{Problems: p.errors}
	}
	if !p.slots && !allowMissing {
		dr := draft(d)
		e := &MissingAppendixError{
			Draft: draftMarkdown(dr, !hasBlockers, !hasLinks), HeaderText: dr.headerText, dr: dr,
			needBlockers: !hasBlockers, needLinks: !hasLinks,
		}
		if !hasBlockers {
			e.Missing = append(e.Missing, blockersHeading)
		}
		if !hasLinks {
			e.Missing = append(e.Missing, linksHeading)
		}
		return plan.Document{}, p.warnings, e
	}
	if p.slots {
		// The blocker summary and Moved to / Replaced by in front of Brief comments are drawn
		// from the appendices: take them off.
		for i := range d.Tasks {
			t := &d.Tasks[i]
			if !t.Kind.InTaskList() || t.Comments == nil {
				continue
			}
			if hasArtifacts {
				c := p.stripShortLinks(*t, d)
				t.Comments = &c
			}
			if p.readWaits {
				p.addWaits(t, &d)
			}
			sum := summary(*t, d)
			items, _ := blockerItems(*t, d)
			c := stripListed(stripSummary(*t.Comments, sum), items)
			if c == *t.Comments && !oldAnswer(*t) { // an answer can read like a summary: "Replaced by 1.2"
				// A summary rendered before the appendices changed: drop it, the tables win.
				var stale []string
				c, stale = stripStale(c, sum)
				for _, s := range stale {
					p.warn(p.rowAt[t.ID], "task %s: dropped %q from Brief comments: it isn't what ## Blockers and ## Links say", t.Slug, s)
				}
			}
			// Text that reads like a dependency but isn't the summary is kept, and flagged: only
			// ## Blockers and ## Links are read.
			for _, cl := range clauses(c) {
				cl = strings.TrimSpace(cl)
				if m := blockerKwRe.FindStringSubmatch(cl); m != nil && !strings.EqualFold(m[1], "before") {
					p.warn(p.rowAt[t.ID], "task %s: Brief comments say %q, which isn't read; a blocker goes in ## Blockers", t.Slug, cl)
				} else if linkKwRe.MatchString(cl) {
					p.warn(p.rowAt[t.ID], "task %s: Brief comments say %q, which isn't read; a replaced_by link goes in ## Links", t.Slug, cl)
				}
			}
			if c == "" {
				t.Comments = nil
			} else {
				t.Comments = &c
			}
		}
	}
	d.SortArtifacts()
	splitBreakdown(&d, func(t plan.Task, why string) {
		p.warn(p.rowAt[t.ID], "task %s: its Task Breakdown entry is kept as text, and not read as Design, Relevant files, Unknowns / risks and Verification: %s", t.Slug, why)
	})
	d.ConvertDecisions()
	sortUserBlockers(&d)
	if !p.keepGad { // text gad writes itself, read back from a render: not the plan's own (a stored copy has its ID)
		all := d // IsGadText reads the whole document, so it's judged before any note goes
		all.Notes = slices.Clone(d.Notes)
		d.Notes = slices.DeleteFunc(d.Notes, func(n plan.Note) bool { return made[n.ID] && IsGadText(n, all) })
	}
	d.DeriveSlugs()
	if err := d.Validate(); err != nil {
		return plan.Document{}, p.warnings, err
	}
	return d, p.warnings, nil
}

// oldAnswer reports whether the comments of a row are the user's words, in a plan from before questions were blockers.
func oldAnswer(t plan.Task) bool {
	return t.Kind == plan.KindDecision && t.Comments != nil && (t.Status == plan.StatusCompleted || !t.Status.Done() && plan.IsSendBack(*t.Comments))
}

// blockSource returns the source of a block from its first line's start to its last line's end.
func (p *parser) blockSource(n gast.Node) (start, stop int, ok bool) {
	lines := n.Lines()
	if lines == nil || lines.Len() == 0 {
		return 0, 0, false
	}
	return lines.At(0).Start, lines.At(lines.Len() - 1).Stop, true
}

func (p *parser) text(n gast.Node) string {
	start, stop, ok := p.blockSource(n)
	if !ok {
		return ""
	}
	return strings.TrimSpace(string(p.src[start:stop]))
}

var (
	createdRe = regexp.MustCompile(`^\*\*Created\*\*:\s*(.*)$`)
	dateRe    = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2})(.*)$`)
)

// header reads the first H1 as the title, the paragraphs after it (up to the first non-paragraph
// block) as the objective, and the **Created** item of the first bullet list.
func (p *parser) header(root gast.Node, pl *plan.Plan) {
	var h1 gast.Node
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*gast.Heading); ok && h.Level == 1 {
			h1 = n
			break
		}
	}
	if h1 == nil {
		p.fail(0, "no H1 title")
		return
	}
	pl.Title, _ = cutID(p.text(h1))
	_, p.objEnd, _ = p.blockSource(h1)

	objStart, objStop := -1, -1
	n := h1.NextSibling()
	for ; n != nil; n = n.NextSibling() {
		if _, ok := n.(*gast.Paragraph); !ok {
			break
		}
		start, stop, _ := p.blockSource(n)
		if objStart < 0 {
			objStart = start
		}
		objStop = stop
	}
	if objStart >= 0 {
		obj := strings.TrimSpace(string(p.src[objStart:objStop]))
		pl.Objective = &obj
		p.objEnd = objStop
	}

	var list gast.Node
	for ; n != nil; n = n.NextSibling() {
		if h, ok := n.(*gast.Heading); ok && h.Level <= 2 {
			break
		}
		if l, ok := n.(*gast.List); ok && !l.IsOrdered() {
			list = l
			break
		}
	}
	h1Start, _, _ := p.blockSource(h1)
	if list == nil {
		p.warn(h1Start, "no header bullet list, so no **Created** date")
		return
	}
	for item := list.FirstChild(); item != nil; item = item.NextSibling() {
		first := item.FirstChild()
		if first == nil {
			continue
		}
		line, _ := cutID(firstLine(p.text(first)))
		m := createdRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		start, _, _ := p.blockSource(first)
		dm := dateRe.FindStringSubmatch(strings.TrimSpace(m[1]))
		if dm == nil {
			p.warn(start, "**Created** %q is not a YYYY-MM-DD date; created_at left empty", m[1])
			return
		}
		if _, err := time.Parse("2006-01-02", dm[1]); err != nil {
			p.warn(start, "**Created** %q is not a real date; created_at left empty", dm[1])
			return
		}
		if rest := strings.TrimSpace(dm[2]); rest != "" {
			p.warn(start, "**Created** has text after the date (%q); kept only the date", rest)
		}
		date := dm[1]
		pl.CreatedAt = &date
		return
	}
	p.warn(h1Start, "no **Created** line; created_at left empty")
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
