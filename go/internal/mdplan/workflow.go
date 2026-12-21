package mdplan

import (
	_ "embed"
	"slices"
	"strings"
	"sync"

	"gad/internal/plan"
)

// workflowMD is the "## Task Update Workflow" section, heading included: how an agent works on a plan with gad's commands.
// Render writes it in every plan and Parse skips it, so it's never stored and a new gad changes it everywhere. Plans
// stored before that have a copy of their own, as notes that aren't shown (KeepWorkflow). The plan's web
// page leaves the section out: it's for agents.
//
//go:embed workflow.md
var workflowMD string

func renderWorkflow() string { return strings.TrimSpace(workflowMD) }

// ownWorkflow reports whether body, the text under a plan's "## Task Update Workflow", is gad's: the section that Render
// writes, or the template's, for plans kept without gad.
func ownWorkflow(body string) bool {
	return body == "" || slices.Contains(workflowBodies(), body)
}

var workflowBodies = sync.OnceValue(func() []string {
	var out []string
	for _, src := range []string{workflowMD, templateMD} {
		_, s, _ := strings.Cut(src, "## "+headingFor(plan.NoteWorkflow)+"\n")
		s, _, _ = strings.Cut(s, "\n## ")
		out = append(out, strings.TrimSpace(s))
	}
	return out
})

// isWorkflow reports whether n is part of a plan's own copy of the workflow section: its heading or its text.
func isWorkflow(n plan.Note) bool {
	return n.Kind == plan.NoteWorkflow || n.Kind == plan.NoteSection && sectionKind(n.Title) == plan.NoteWorkflow
}

// KeepWorkflow gives doc, read from markdown written from base, base's own copy of the workflow section. The markdown
// doesn't have it, which doesn't mean that an edit deleted it.
func KeepWorkflow(doc *plan.Document, base plan.Document) {
	has := func(id string) int { return slices.IndexFunc(doc.Notes, func(n plan.Note) bool { return n.ID == id }) }
	after := 0 // where the notes of base before this one end in doc
	for _, n := range base.Notes {
		at := has(n.ID)
		if at < 0 && isWorkflow(n) {
			at = after
			doc.Notes = slices.Insert(doc.Notes, at, n)
		}
		if at >= 0 {
			after = at + 1
		}
	}
	doc.SortNotes()
}
