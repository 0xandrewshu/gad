package mdplan

import (
	"slices"
	"sync"

	"gad/internal/plan"
)

// Section intros. The template opens Task Breakdown, Work Log and
// Future to-dos with a few lines saying what the section is for. A plan started from the template
// keeps them as notes; a plan stored from a JSON document, or from a file written without them,
// has none. AddSectionIntros gives such a plan the template's text as stored notes, each of its
// section's kind (the kind is what places a note in its section), so they render with ID comments
// and read back as the same notes: a push of the render changes nothing.

// introKinds are the sections that get the template's intro, in template order.
var introKinds = []plan.NoteKind{plan.NoteBreakdown, plan.NoteLog, plan.NoteTodos}

// sectionIntros is the template's intro for each of introKinds: the bodies of its untitled notes
// of that kind, in order (Task Breakdown's is a paragraph and four list items). Parsed from the
// embedded template once, so it stays in step with the /plan-create skill (TestTemplateMatchesSkill).
var sectionIntros = sync.OnceValue(func() map[plan.NoteKind][]string {
	d, _, err := Parse([]byte(Template("Intro", "", "2026-01-01")), "intro", plan.SeqIDs())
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
})

// isIntro reports whether n reads as a section's own text rather than an entry: no title (an
// entry's heading) and no task.
func isIntro(n plan.Note) bool { return n.Title == "" && n.TaskID == "" }

// AddSectionIntros adds the template's intro to each of Task Breakdown, Work Log and Future
// to-dos that has no text of its own (no untitled note without a task), ahead of the section's
// entries, with new IDs from gen. If it adds any, it also gives each section with content its
// heading note (EnsureSections), so every line render writes carries an ID. The store runs it on
// every save; a plan whose section has its own opening text, or the intro already, is left alone.
func AddSectionIntros(doc *plan.Document, gen plan.IDGen) {
	added := false
	for _, kind := range introKinds {
		if slices.ContainsFunc(doc.Notes, func(n plan.Note) bool { return n.Kind == kind && isIntro(n) }) {
			continue
		}
		var intro []plan.Note
		for _, body := range sectionIntros()[kind] {
			intro = append(intro, plan.Note{ID: gen(), PlanID: doc.Plan.ID, Kind: kind, Body: body})
		}
		at := slices.IndexFunc(doc.Notes, func(n plan.Note) bool { return n.Kind == kind })
		if at < 0 {
			at = len(doc.Notes)
		}
		doc.Notes = slices.Insert(doc.Notes, at, intro...)
		added = true
	}
	if added {
		EnsureSections(doc, gen)
	}
}
