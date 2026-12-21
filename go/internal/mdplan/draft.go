package mdplan

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"
)

// A plan without both appendices is rejected: convert saves nothing and fails
// with MissingAppendixError, which carries a draft of the appendices made by a lossy keyword
// parse of the Task List's Brief comments and the header's **Origin** and **Related Plans**
// lines.
// The draft is only text for whoever fixes the plan; gad never stores it.

// MissingAppendixError is a plan without its "## Blockers" or "## Links" appendix.
type MissingAppendixError struct {
	Missing    []string // "Blockers", "Links"
	Retry      string   // how to try again: "run convert again" unless the caller says otherwise
	Draft      string   // the missing appendices, drafted, as markdown
	HeaderText []string // **Origin** / **Related Plans** text that isn't a link

	dr                      drafted
	needBlockers, needLinks bool // which appendices Draft holds
}

func (e *MissingAppendixError) Error() string {
	names := make([]string, len(e.Missing))
	for i, m := range e.Missing {
		names[i] = `"## ` + m + `"`
	}
	var b strings.Builder
	what, it := names[0]+" appendix", "it"
	if len(names) > 1 {
		what, it = strings.Join(names, " and ")+" appendices", "them"
	}
	fmt.Fprintf(&b, "has no %s; nothing was converted.\n", what)
	retry := e.Retry
	if retry == "" {
		retry = "run convert again"
	}
	b.WriteString("Add " + it + " at the end of the plan, then " + retry + ". Below is a draft made from the\n" +
		"Task List's Brief comments and the header. It's a guess: check every row, and add any\n" +
		"dependency written only in prose (Task Breakdown \"Unknowns\" lines, the Work Log, \"needs\n" +
		"approval\"). A plan with none keeps the header row alone.\n\n")
	b.WriteString(e.Draft)
	if len(e.HeaderText) > 0 {
		b.WriteString("\n\nThe header's **Origin** and **Related Plans** lines are made from ## Links, so this text in\n" +
			"them would be lost. Move it to Project Background, or make it a note artifact (gad artifacts create):\n")
		for _, t := range e.HeaderText {
			b.WriteString("\n- " + t)
		}
	}
	return b.String()
}

// Draft returns the drafted appendices a plan lacks, as markdown to append to it, or "" when it
// has both. It's how tests and the corpus check convert plans written before the appendices.
func Draft(src []byte, slug string) (string, error) {
	_, _, err := parseOpts(src, slug, plan.NewID, true)
	if err != nil {
		return "", err
	}
	_, _, err = parseOpts(src, slug, plan.NewID, false)
	var e *MissingAppendixError
	if errors.As(err, &e) {
		return e.Draft, nil
	}
	return "", nil
}

// WithDraft does what the rejection asks of whoever fixes a plan, without checking the guesses:
// it appends the drafted appendices, and moves header text that isn't a link out of the
// **Origin** and **Related Plans** values into a bullet of its own. A plan with both appendices
// comes back as it is.
func WithDraft(src []byte, slug string) ([]byte, error) {
	if _, _, err := parseOpts(src, slug, plan.NewID, true); err != nil {
		return src, err
	}
	_, _, err := parseOpts(src, slug, plan.NewID, false)
	var e *MissingAppendixError
	ok := errors.As(err, &e)
	if !ok {
		return src, nil
	}
	lines := strings.Split(strings.TrimRight(string(src), "\n"), "\n")
	var out []string
	inHeader, inTaskList, fence := true, false, ""
	for i := 0; i < len(lines); i++ {
		if run := fenceRun(lines[i]); run != "" && (fence == "" || (run[0] == fence[0] && len(run) >= len(fence))) {
			if fence == "" {
				fence = run
			} else {
				fence = ""
			}
		}
		if fence == "" && isHeadingLine(lines[i]) && strings.HasPrefix(lines[i], "## ") {
			inHeader = false
			inTaskList = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(lines[i], "## ")), "Task List")
		}
		// Take off only the clauses whose rows the draft adds, and only in the Task List itself.
		var drop []string
		if mm := taskRowRe.FindStringSubmatch(lines[i]); inTaskList && fence == "" && mm != nil {
			if e.needBlockers {
				drop = append(drop, e.dr.read[mm[1]]...)
			}
			if e.needLinks {
				drop = append(drop, e.dr.readLinks[mm[1]]...)
			}
		}
		if len(drop) > 0 {
			out = append(out, dropClauses(lines[i], drop))
			continue
		}
		m := headerSlotRe.FindStringSubmatch(lines[i])
		if !inHeader || m == nil {
			out = append(out, lines[i])
			continue
		}
		value := m[3]
		for i+1 < len(lines) && !isBlank(lines[i+1]) && indent(lines[i+1]) > 0 {
			i++
			value += " " + strings.TrimSpace(lines[i])
		}
		var moved []string
		for _, t := range e.HeaderText {
			if strings.Contains(value, t) {
				moved = append(moved, "- "+t)
			}
		}
		// The value as render will write it from the drafted links.
		kind := "origin"
		if m[2] == "Related Plans" {
			kind = "related"
		}
		var refs []string
		for _, l := range e.dr.links {
			if l.from == "plan" && l.kind == kind {
				if l.note != "" {
					refs = append(refs, l.to+" ("+l.note+")")
				} else {
					refs = append(refs, l.to)
				}
			}
		}
		if len(refs) == 0 {
			refs = []string{"(none)"}
		}
		out = append(out, m[1]+" "+strings.Join(refs, ", "))
		out = append(out, moved...)
	}
	return []byte(strings.Join(out, "\n") + "\n\n" + e.Draft + "\n"), nil
}

type (
	draftBlocker struct{ task, waits, kind, note string }
	draftLink    struct{ from, kind, to, note string }
)

const num = `[0-9]+[A-Z]*\.[0-9]+[A-Z]*`

var (
	clauseSplitRe = regexp.MustCompile(`; |\. `)
	blockerKwRe   = regexp.MustCompile(`(?i)^(waits? on|depends on|blocked on|blocked by|not before|before) `)
	linkKwRe      = regexp.MustCompile(`(?i)^(moved to|replaced by|superseded by) `)
	joinRe        = regexp.MustCompile(`^(, then |, and | and on |, | and )`)
	rangeRe       = regexp.MustCompile(`^(?:Tasks? )?(` + num + `) ?[–—-] ?(` + num + `)`)
	xplanRe       = regexp.MustCompile("^`?([A-Za-z0-9_./-]+?)(?:\\.md)?`?(?: Tasks? |:)(" + num + ")")
	taskItemRe    = regexp.MustCompile(`^(?:Tasks? )?(` + num + `)`)
	phaseItemRe   = regexp.MustCompile(`^Phase ([0-9]+[A-Z]*)\b`)
	userColonRe   = regexp.MustCompile(`^user: (.+)$`)
	theUserRe     = regexp.MustCompile(`^the user\b.*$`)
	dayRe         = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}\b`)
	headerRefRe   = regexp.MustCompile("`?([A-Za-z0-9_./-]+\\.md)`?(?: \\(((?:[^()]|\\([^()]*\\))*)\\))?")
	notPlanDirRe  = regexp.MustCompile(`(^|/)plans/(notes|research|tasks|mocks|logs)/`)
)

// clauses splits a Brief comments cell at "; " and ". " (a period not between digits can't be
// followed by a space inside a task number).
func clauses(cell string) []string { return clauseSplitRe.Split(cell, -1) }

// drafted is what the legacy parse found.
type drafted struct {
	blockers   []draftBlocker
	states     []string // each blocker's State, as render would work it out
	links      []draftLink
	headerText []string            // header text that isn't a link
	read       map[string][]string // task slug -> the "Waits on" clauses read whole into blockers
	readLinks  map[string][]string // task slug -> the "Moved to" clauses read into links
}

// draft runs the legacy parse over d.
func draft(d plan.Document) drafted {
	read, readLinks := map[string][]string{}, map[string][]string{}
	var bs []draftBlocker
	var ls []draftLink
	var order []plan.Task // Task List rows, in table order, for ranges and phases
	phaseSlug := map[string]string{}
	for _, ph := range d.Phases {
		phaseSlug[ph.ID] = ph.Slug
	}
	inPlan := map[string]bool{}
	for _, t := range d.Tasks {
		if t.Kind.InTaskList() {
			order = append(order, t)
			inPlan[t.Slug] = true
		}
	}
	for _, t := range order {
		if t.Comments == nil || oldAnswer(t) { // an answer stays where it is
			continue
		}
		for _, c := range clauses(*t.Comments) {
			c = strings.TrimSpace(c)
			if m := linkKwRe.FindStringSubmatch(c); m != nil {
				if l, ok := linkFrom(t.Slug, strings.ToLower(m[1]), c[len(m[0]):], inPlan); ok {
					ls = append(ls, l)
					readLinks[t.Slug] = append(readLinks[t.Slug], c)
				}
				continue
			}
			m := blockerKwRe.FindStringSubmatch(c)
			if m == nil {
				continue
			}
			body := c[len(m[0]):]
			switch kw := strings.ToLower(m[1]); kw {
			case "not before":
				if dayRe.MatchString(body) && strings.TrimRight(body[10:], " .") == "" {
					bs = append(bs, draftBlocker{t.Slug, "—", "external", "Not before " + body[:10]}) // no date kind
					read[t.Slug] = append(read[t.Slug], c)
				} else {
					bs = append(bs, draftBlocker{t.Slug, "—", "external", "not before " + body})
				}
			case "before":
				// Kept in Brief comments: it's about another task's row.
				if mm := taskItemRe.FindStringSubmatch(body); mm != nil && inPlan[mm[1]] {
					bs = append(bs, draftBlocker{mm[1], t.Slug, "task", ""})
				}
			default:
				items, whole := waitItems(t.Slug, body, order, phaseSlug, inPlan)
				bs = append(bs, items...)
				if whole {
					read[t.Slug] = append(read[t.Slug], c)
				}
			}
		}
	}
	// State as render works it out, so the draft reads like a rendered plan.
	status := map[string]plan.Status{}
	for _, t := range order {
		status[t.Slug] = t.Status
	}
	states := make([]string, len(bs))
	for i, b := range bs {
		states[i] = "open"
		switch st := status[b.waits]; {
		case b.kind == "task" && (st == plan.StatusCompleted || st == plan.StatusSkipped):
			states[i] = "satisfied"
		}
	}
	hl, text := headerLinks(d)
	return drafted{bs, states, append(hl, ls...), text, read, readLinks}
}

// waitItems reads the items of a "Waits on" body: tasks, ranges, phases, tasks in other plans,
// the user and days, joined by ", " and "and". The list stops at the first item that doesn't
// fit; if the first doesn't, the whole body is one external blocker. whole reports that every
// word of body went into the items.
func waitItems(task, body string, order []plan.Task, phaseSlug map[string]string, inPlan map[string]bool) (_ []draftBlocker, whole bool) {
	var out []draftBlocker
	rest := body
	for {
		var got []draftBlocker
		switch {
		case rangeRe.MatchString(rest):
			m := rangeRe.FindStringSubmatch(rest)
			in := false
			for _, t := range order {
				if t.Slug == m[1] {
					in = true
				}
				if in && t.Slug != task {
					got = append(got, draftBlocker{task, t.Slug, "task", ""})
				}
				if t.Slug == m[2] {
					break
				}
			}
			if !in || !inPlan[m[2]] {
				got = []draftBlocker{{task, "—", "external", m[0]}}
			}
			rest = rest[len(m[0]):]
		case xplanRe.MatchString(rest) && !taskItemRe.MatchString(rest):
			m := xplanRe.FindStringSubmatch(rest)
			got = []draftBlocker{{task, plan.TaskRef(strings.TrimSuffix(path.Base(m[1]), ".md"), m[2]), "task", ""}}
			rest = rest[len(m[0]):]
		case taskItemRe.MatchString(rest):
			m := taskItemRe.FindStringSubmatch(rest)
			if inPlan[m[1]] {
				got = []draftBlocker{{task, m[1], "task", ""}}
			} else {
				got = []draftBlocker{{task, "—", "external", m[1]}}
			}
			rest = rest[len(m[0]):]
		case phaseItemRe.MatchString(rest):
			m := phaseItemRe.FindStringSubmatch(rest)
			for _, t := range order {
				if phaseSlug[string(t.PhaseID)] == m[1] && t.Slug != task {
					got = append(got, draftBlocker{task, t.Slug, "task", ""})
				}
			}
			if len(got) == 0 {
				// No such phase, or no other task in it: keep the words as an external blocker.
				got = []draftBlocker{{task, "—", "external", m[0]}}
			}
			rest = rest[len(m[0]):]
		case userColonRe.MatchString(rest):
			got = []draftBlocker{{task, "user", "user", userColonRe.FindStringSubmatch(rest)[1]}}
			rest = ""
		case theUserRe.MatchString(rest):
			got = []draftBlocker{{task, "user", "user", rest}}
			rest = ""
		case dayRe.MatchString(rest):
			got = []draftBlocker{{task, "—", "external", "Not before " + rest[:10]}} // no date kind
			rest = rest[10:]
		default:
			if len(out) == 0 {
				return []draftBlocker{{task, "—", "external", body}}, true
			}
			return out, false
		}
		out = append(out, got...)
		j := joinRe.FindString(rest)
		if j == "" {
			return out, strings.TrimRight(rest, " .") == ""
		}
		rest = rest[len(j):]
	}
}

// linkFrom drafts a replaced_by link from a "Moved to …", "Replaced by …" or "Superseded by …"
// clause: to a task here, a task in another plan, or (anything else) an orphan with the text. A
// bare task number that isn't in the plan drafts nothing (convert would refuse the row), so the
// clause stays in Brief comments for a person to fix.
func linkFrom(task, verb, body string, inPlan map[string]bool) (draftLink, bool) {
	note := map[string]string{"moved to": "moved", "superseded by": "superseded"}[verb]
	l := draftLink{task, "replaced_by", body, note}
	if m := taskItemRe.FindStringSubmatch(body); m != nil && m[0] == body {
		if !inPlan[m[1]] {
			return l, false
		}
		l.to = m[1]
	} else if m := xplanRe.FindStringSubmatch(body); m != nil && m[0] == body {
		l.to = plan.TaskRef(strings.TrimSuffix(path.Base(m[1]), ".md"), m[2])
	}
	return l, true
}

// headerLinks drafts links from the header's **Origin** and **Related Plans** lines: one per
// plan path, with the parenthesized text after it as the note. Text that isn't a link is returned
// for the error.
func headerLinks(d plan.Document) ([]draftLink, []string) {
	var body string
	for _, n := range d.Notes {
		if n.Kind == plan.NoteHeader {
			body += n.Body + "\n"
		}
	}
	var out []draftLink
	var text []string
	lines := strings.Split(body, "\n")
	for i := 0; i < len(lines); i++ {
		m := headerSlotRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		value := m[3]
		for i+1 < len(lines) && !isBlank(lines[i+1]) && indent(lines[i+1]) > 0 {
			i++
			value += " " + strings.TrimSpace(lines[i])
		}
		value = strings.TrimSpace(value)
		kind := "origin"
		if m[2] == "Related Plans" {
			kind = "related"
		}
		if rest, ok := strings.CutPrefix(value, "(none)"); ok {
			if rest = strings.Trim(rest, " .;,"); rest != "" {
				text = append(text, rest)
			}
			continue
		}
		// The text between links is kept piece by piece, so each piece is a substring of the
		// value that WithDraft can find and move.
		prev := 0
		keep := func(piece string) {
			if piece = strings.Trim(piece, " .;,-"); strings.Trim(piece, " ,") != "" {
				text = append(text, piece)
			}
		}
		for _, r := range headerRefRe.FindAllStringSubmatchIndex(value, -1) {
			if notPlanDirRe.MatchString(value[r[2]:r[3]]) {
				continue
			}
			note := ""
			if r[4] >= 0 {
				note = value[r[4]:r[5]]
			}
			out = append(out, draftLink{"plan", kind, strings.TrimSuffix(path.Base(value[r[2]:r[3]]), ".md"), note})
			keep(value[prev:r[0]])
			prev = r[1]
		}
		keep(value[prev:])
	}
	return out, text
}

// draftMarkdown renders the drafted appendices that are missing.
func draftMarkdown(dr drafted, needBlockers, needLinks bool) string {
	bs, states, ls := dr.blockers, dr.states, dr.links
	var parts []string
	if needBlockers {
		var b strings.Builder
		b.WriteString("## " + blockersHeading + "\n\n" + tableHead(blockerColumns))
		for i, r := range bs {
			b.WriteString(row(r.task, cell(r.waits), r.kind, cell(r.note), states[i]))
		}
		parts = append(parts, b.String())
	}
	if needLinks {
		var b strings.Builder
		b.WriteString("## " + linksHeading + "\n\n" + tableHead(linkColumns))
		for _, r := range ls {
			b.WriteString(row(r.from, r.kind, cell(r.to), cell(r.note)))
		}
		parts = append(parts, b.String())
	}
	return strings.Join(parts, "\n\n")
}

var taskRowRe = regexp.MustCompile(`^\| *(` + num + `) *\|`)

// dropClauses removes the given clauses from a Task List row's last cell (Brief comments), with
// the separator after each (or before, for the last), keeping the ID comment.
func dropClauses(row string, drop []string) string {
	end := strings.LastIndex(row, "|")
	start := -1
	for i := end - 1; i >= 0; i-- {
		if row[i] == '|' && (i == 0 || row[i-1] != '\\') {
			start = i
			break
		}
	}
	if start < 0 {
		return row
	}
	cellText, id := cutID(strings.TrimSpace(row[start+1 : end]))
	seps := clauseSplitRe.FindAllStringIndex(cellText, -1)
	var parts, joins []string
	prev := 0
	for _, sp := range seps {
		parts = append(parts, cellText[prev:sp[0]])
		joins = append(joins, cellText[sp[0]:sp[1]])
		prev = sp[1]
	}
	parts = append(parts, cellText[prev:])
	var b strings.Builder
	for i, p := range parts {
		if slices.Contains(drop, strings.TrimSpace(p)) {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(joins[i-1])
		}
		b.WriteString(p)
	}
	c := strings.TrimSpace(b.String())
	if id != "" {
		c = strings.TrimSpace(c + " " + idComment(idTask, id))
	}
	if c == "" {
		return row[:start+1] + " |" + row[end+1:]
	}
	return row[:start+1] + " " + c + " |" + row[end+1:]
}
