package mdplan

import (
	"regexp"
	"strings"
	"unicode"

	"gad/internal/plan"

	gast "github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
)

// taskListColumns is the template's column count: #, Task, Status, Priority, Brief comments.
const taskListColumns = 5

var (
	// A phase cell: **Phase <label>: <name>**, optionally followed by a note ("** — observe …").
	phaseRe    = regexp.MustCompile(`^\*\*Phase ([0-9]+[A-Z]*): (.+?)\*\*(.*)$`)
	taskSlugRe = regexp.MustCompile(`^[0-9]+[A-Z]*\.[0-9]+[A-Z]*$`)
)

// statusWords maps a status cell's text, lowercased with the emoji removed, to the enum.
var statusWords = map[string]plan.Status{
	"todo":        plan.StatusTodo,
	"in progress": plan.StatusInProgress,
	"completed":   plan.StatusCompleted,
	"done":        plan.StatusCompleted, // not a template value: warns
	"skipped":     plan.StatusSkipped,
	"paused":      plan.StatusPaused,
	"blocked":     plan.StatusBlocked,
}

// statusEmoji is used when a status cell has an emoji and no text.
var statusEmoji = map[string]plan.Status{
	"⬜": plan.StatusTodo,
	"⌛": plan.StatusInProgress,
	"✅": plan.StatusCompleted,
	"⏩": plan.StatusSkipped,
	"⏸": plan.StatusPaused,
	"🚫": plan.StatusBlocked,
}

// taskList finds the table under "## Task List" and reads its rows into d.Phases and d.Tasks.
func (p *parser) taskList(root gast.Node, d *plan.Document) {
	planID := d.Plan.ID
	var heading gast.Node
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*gast.Heading); ok && h.Level == 2 && sectionKind(stripID(p.text(h))) == plan.NoteTaskList {
			heading = h
			break
		}
	}
	if heading == nil {
		p.fail(0, `no "## Task List" section`)
		return
	}
	var table *east.Table
	for n := heading.NextSibling(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*gast.Heading); ok && h.Level <= 2 {
			break
		}
		if t, ok := n.(*east.Table); ok {
			table = t
			break
		}
	}
	hStart, _, _ := p.blockSource(heading)
	if table == nil {
		p.fail(hStart, "the Task List section has no table")
		return
	}

	var phase *plan.Phase
	for n := table.FirstChild(); n != nil; n = n.NextSibling() {
		row, ok := n.(*east.TableRow)
		if !ok { // the header row
			if hdr, ok := n.(*east.TableHeader); ok && hdr.ChildCount() != taskListColumns {
				p.fail(rowStart(hdr, hStart), "the Task List has %d columns, want %d", hdr.ChildCount(), taskListColumns)
				return
			}
			continue
		}
		start := row.Pos()
		if got := p.rawCellCount(start); got != taskListColumns {
			p.fail(start, "row has %d cells, want %d", got, taskListColumns)
			continue
		}
		cells := p.cells(row)
		if cells[0] == "" {
			cell, id := cutID(cells[1])
			m := phaseRe.FindStringSubmatch(cell)
			if m == nil {
				p.fail(start, "row has an empty # cell but isn't a **Phase <label>: <name>** row")
				continue
			}
			if cells[2] != "" || cells[3] != "" || cells[4] != "" {
				p.warn(start, "phase row has text in its other cells; ignored")
			}
			title := strings.TrimSpace(m[2])
			if note := strings.TrimSpace(m[3]); note != "" {
				// There's no field for a phase note, so keep it in the title rather than lose it.
				title += " " + note
				p.warn(start, "phase %s has text after the bold name; added it to the title", m[1])
			}
			if id == "" {
				id = p.gen()
			}
			d.Phases = append(d.Phases, plan.Phase{ID: id, PlanID: planID, Slug: m[1], Title: title})
			phase = &d.Phases[len(d.Phases)-1]
			continue
		}
		if phase == nil {
			p.fail(start, "task %s comes before any phase row", cells[0])
			continue
		}
		if t, ok := p.task(start, cells, planID, phase.ID); ok {
			d.Tasks = append(d.Tasks, t)
			if p.rowAt == nil {
				p.rowAt = map[string]int{}
			}
			p.rowAt[t.ID] = start
		}
	}
}

func rowStart(n gast.Node, fallback int) int {
	if r, ok := n.FirstChild().(*east.TableCell); ok && r.Lines().Len() > 0 {
		return r.Lines().At(0).Start
	}
	return fallback
}

func (p *parser) task(start int, cells []string, planID, phaseID string) (plan.Task, bool) {
	ok := true
	comments, id := cutID(cells[4])
	cells[4] = comments
	if id == "" {
		id = p.gen()
	}
	t := plan.Task{ID: id, PlanID: planID, PhaseID: plan.NullID(phaseID), Slug: cells[0], Title: cells[1], Kind: plan.KindTask}
	if title, ok := strings.CutPrefix(t.Title, plan.DecisionLabel); ok {
		// Written before a question was a blocker. Parse turns it into one.
		t.Kind, t.Title = plan.KindDecision, strings.TrimSpace(title)
	}
	if !taskSlugRe.MatchString(t.Slug) {
		p.fail(start, "task number %q doesn't look like 1.1 or 2B.3", t.Slug)
		ok = false
	}
	if t.Title == "" {
		p.fail(start, "task %s has no title", t.Slug)
		ok = false
	}
	if s, good := p.status(start, cells[2]); good {
		t.Status = s
	} else {
		ok = false
	}
	switch pr := plan.Priority(strings.ToLower(cells[3])); {
	case pr.Valid():
		t.Priority = pr
	default:
		p.fail(start, "task %s: unknown priority %q (want Highest, High, Medium, Low or Lowest)", t.Slug, cells[3])
		ok = false
	}
	if cells[4] != "" {
		c := cells[4]
		t.Comments = &c
	}
	return t, ok
}

// status maps a status cell: the text after the emoji decides; an emoji alone is used if there's
// no text.
func (p *parser) status(start int, cell string) (plan.Status, bool) {
	emoji, words := splitEmoji(cell)
	if words != "" {
		s, ok := statusWords[strings.ToLower(strings.Join(strings.Fields(words), " "))]
		if !ok {
			p.fail(start, "unknown status %q", cell)
			return "", false
		}
		if strings.EqualFold(strings.TrimSpace(words), "done") {
			p.warn(start, "status %q isn't a template value; read as completed", cell)
		}
		if e, ok := statusEmoji[emoji]; ok && e != s {
			p.warn(start, "status %q: the emoji and the text disagree; used the text", cell)
		}
		return s, true
	}
	if s, ok := statusEmoji[emoji]; ok {
		return s, true
	}
	p.fail(start, "unknown status %q", cell)
	return "", false
}

// splitEmoji splits a status cell into its leading symbols (emoji, with variation selectors
// removed) and the words after them.
func splitEmoji(cell string) (emoji, words string) {
	cell = strings.TrimSpace(cell)
	i := strings.IndexFunc(cell, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
	if i < 0 {
		i = len(cell)
	}
	emoji = strings.Map(func(r rune) rune {
		if r == '️' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, cell[:i])
	return emoji, cell[i:]
}

// cells returns a row's cells as trimmed source markdown, with the table escape \| turned back
// into |.
func (p *parser) cells(row *east.TableRow) []string {
	var out []string
	for c := row.FirstChild(); c != nil; c = c.NextSibling() {
		s := ""
		if lines := c.Lines(); lines != nil && lines.Len() > 0 {
			seg := lines.At(0)
			s = strings.TrimSpace(string(p.src[seg.Start:seg.Stop]))
		}
		out = append(out, strings.ReplaceAll(s, `\|`, "|"))
	}
	return out
}

// rawCellCount counts the cells on the source line that starts at offset, since goldmark pads
// short rows and drops extra cells.
func (p *parser) rawCellCount(offset int) int {
	end := offset
	for end < len(p.src) && p.src[end] != '\n' {
		end++
	}
	line := strings.TrimSpace(string(p.src[offset:end]))
	line = strings.TrimPrefix(line, "|")
	if strings.HasSuffix(line, "|") && !strings.HasSuffix(line, `\|`) {
		line = line[:len(line)-1]
	}
	n := 1
	for i := 0; i < len(line); i++ {
		if line[i] == '|' && (i == 0 || line[i-1] != '\\') {
			n++
		}
	}
	return n
}

// stripID removes a trailing ID comment.
func stripID(s string) string { s, _ = cutID(s); return s }
