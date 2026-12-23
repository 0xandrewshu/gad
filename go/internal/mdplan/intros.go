package mdplan

import (
	"regexp"
	"slices"
	"strings"
	"sync"

	"gad/internal/plan"
)

// Section intros. The template opens Task Breakdown, Work Log and Future to-dos with a few lines saying what the section
// is for. Render writes them in a section that has no opening text of its own, and the store doesn't keep a new copy
// (IsGadText): they're gad's, so a new gad can change them in every plan. Plans stored before that keep their stored
// copy until the next release's migration drops it.

// introKinds are the sections that get the template's intro, in template order.
var introKinds = []plan.NoteKind{plan.NoteBreakdown, plan.NoteLog, plan.NoteTodos}

// sectionIntros is the template's intro for each of introKinds: the bodies of its untitled notes
// of that kind, in order (Task Breakdown's is a paragraph and four list items). Parsed from the
// embedded template once, so it stays in step with the /plan-create skill (TestTemplateMatchesSkill).
func sectionIntros() map[plan.NoteKind][]string { return introsOnce() }

// introsOnce is set in init, not in its declaration: parsing the template reads IsGadText, which reads sectionIntros.
var introsOnce func() map[plan.NoteKind][]string

func init() { introsOnce = sync.OnceValue(loadIntros) }

func loadIntros() map[plan.NoteKind][]string {
	d, _, err := parseWith(&parser{src: []byte(Template("Intro", "", "2026-01-01")), gen: plan.SeqIDs(), keepGad: true}, "intro", false)
	if err != nil {
		panic("mdplan: the embedded template doesn't parse: " + err.Error())
	}
	out := map[plan.NoteKind][]string{}
	for _, n := range d.Notes {
		if slices.Contains(introKinds, n.Kind) && isIntro(n) {
			out[n.Kind] = append(out[n.Kind], n.Body)
		}
	}
	return out
}

// isIntro reports whether n reads as a section's own text rather than an entry: no title (an
// entry's heading) and no task.
func isIntro(n plan.Note) bool { return n.Title == "" && n.TaskID == "" }

// headerItemRe is a header line gad writes itself: **Created**, or an **Origin** or **Related Plans** slot, whose
// value Render fills from the plan's links.
var headerItemRe = regexp.MustCompile(`^[-*+] \*\*(Created|Origin|Related Plans)\*\*:`)

// IsGadText reports whether n holds only text gad writes itself when it renders the plan, so the store needn't keep
// a new copy of it: a section's template intro, whole, a standard heading whose section has no text of the plan's
// own, or a header with only the **Created** line of the plan's own date and the bare Origin and Related Plans slots.
// Notes already stored stay (a new release's migration drops them); this keeps a render read back, or a new plan, from
// adding them.
func IsGadText(n plan.Note, doc plan.Document) bool {
	switch {
	case n.Kind == plan.NoteSection:
		// A standard heading of a section with no text of the plan's own, or of one with a handle (Background, Agent
		// Instructions): Render writes it in its place. Any other with text keeps its note, as the ID that reads and
		// edits the section as markdown.
		k := sectionKind(n.Title)
		return rendersHeading(k) && strings.TrimSpace(n.Body) == "" && (handleOf(k) != "" || !hasOwn(doc, k))
	case slices.Contains(introKinds, n.Kind):
		return isGadIntro(n, doc)
	case n.Kind == plan.NoteHeader && n.TaskID == "" && n.Title == "":
		for _, l := range strings.Split(strings.Trim(n.Body, "\n"), "\n") {
			switch {
			case !headerItemRe.MatchString(l):
				return false
			case strings.Contains(l, "**Created**:") && (doc.Plan.CreatedAt == nil || strings.TrimSpace(l[strings.Index(l, ":")+1:]) != *doc.Plan.CreatedAt):
				return false
			case !strings.Contains(l, "**Created**:") && strings.TrimSpace(l[strings.Index(l, ":")+1:]) != "":
				return false
			}
		}
		return true
	}
	return false
}

// isGadIntro reports whether n is part of its section's opening text, and that text is the template's intro, whole:
// one that differs is the plan's own.
func isGadIntro(n plan.Note, doc plan.Document) bool {
	if !slices.Contains(introKinds, n.Kind) || !isIntro(n) {
		return false
	}
	var own []string
	for _, o := range doc.Notes {
		if o.Kind == n.Kind && isIntro(o) {
			own = append(own, o.Body)
		}
	}
	return slices.Equal(own, sectionIntros()[n.Kind])
}

// EnsureHeadings gives a standard section that has text of the plan's own but no heading note one, with a new ID from
// gen, where Render puts it: that note's ID reads and edits the section as markdown, and with it a render converts back
// to the same document. A section with none of its own text gets no note (IsGadText), nor does one with a handle, which
// is known by its name. The store runs it on every save, and a sync push before merging.
func EnsureHeadings(doc *plan.Document, gen plan.IDGen) {
	var sections []plan.Note
	added := false
	for _, s := range newRenderer(*doc).sectionList() {
		switch {
		case s.note != nil:
			sections = append(sections, *s.note)
		case handleOf(s.kind) == "" && hasOwn(*doc, s.kind):
			sections = append(sections, plan.Note{ID: gen(), PlanID: doc.Plan.ID, Title: headingFor(s.kind), Kind: plan.NoteSection})
			added = true
		}
	}
	if !added {
		return
	}
	rest := slices.DeleteFunc(slices.Clone(doc.Notes), func(n plan.Note) bool { return n.Kind == plan.NoteSection })
	doc.Notes = append(sections, rest...)
	doc.SortNotes()
	doc.DeriveSlugs()
}

// hasOwn reports whether the standard section of the given kind has anything of the plan's own: a note of its kind that
// isn't gad's intro, or for the Task List and Future to-dos, a task or a to-do.
func hasOwn(doc plan.Document, kind plan.NoteKind) bool {
	if slices.ContainsFunc(doc.Notes, func(o plan.Note) bool { return o.Kind == kind && !isGadIntro(o, doc) }) {
		return true
	}
	switch kind {
	case plan.NoteTaskList:
		return slices.ContainsFunc(doc.Tasks, func(t plan.Task) bool { return t.Kind != plan.KindTodo })
	case plan.NoteTodos:
		return slices.ContainsFunc(doc.Tasks, func(t plan.Task) bool { return t.Kind == plan.KindTodo })
	}
	return false
}

// IsStandardSection reports whether title is the heading of a section Render writes in every plan.
func IsStandardSection(title string) bool { return rendersHeading(sectionKind(title)) }
