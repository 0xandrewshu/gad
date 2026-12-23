package mdplan

import (
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
)

// Kept is what the store keeps of a plan's notes: Project Background and Agent Instructions as one text each, the Work
// Log as entries, and nothing else. gad writes the rest of a rendered plan itself (standard headings, header items,
// intros, a task's Breakdown heading), and a plan's other text belongs in a note artifact.
type Kept struct {
	Background, Instructions *string     // markdown without the heading; nil when the plan has no such text
	Log                      []plan.Note // the Work Log entries, in order, but gad's intro
	Unkept                   []string    // text the plan can't keep, each said in words ("## Risks")
}

// Keep sorts doc's notes into what a plan keeps. A section's notes are joined as Render joins them, without their IDs,
// so the text reads back the same.
func Keep(doc plan.Document) Kept {
	var k Kept
	var bg, in []plan.Note
	for _, n := range doc.Notes {
		switch {
		case n.Kind == plan.NoteBackground:
			bg = append(bg, n)
		case n.Kind == plan.NoteInstructions:
			in = append(in, n)
		case IsGadText(n, doc) || isIntroBlock(n):
		case n.Kind == plan.NoteLog:
			k.Log = append(k.Log, n)
		case n.Kind == plan.NoteSection && rendersHeading(sectionKind(n.Title)) && strings.TrimSpace(n.Body) == "":
			// A standard heading: Render writes it.
		case n.Kind == plan.NoteBreakdown && n.TaskID != "" && n.Title != "" && strings.TrimSpace(n.Body) == "":
			// A task's Breakdown heading: Render writes it from the task.
		case n.Kind != plan.NoteSection && n.Title == "" && strings.TrimSpace(n.Body) == "":
		default:
			k.Unkept = append(k.Unkept, unkept(n))
		}
	}
	k.Background, k.Instructions = SectionText(bg), SectionText(in)
	return k
}

// SectionText is a section's notes as one text, as Render writes them without IDs; nil for none, or only blank ones.
func SectionText(notes []plan.Note) *string {
	var bs []block
	for _, n := range notes {
		n.ID = ""
		if b := noteBlock(n); strings.TrimSpace(b.text) != "" {
			bs = append(bs, b)
		}
	}
	if len(bs) == 0 {
		return nil
	}
	s := join(bs)
	return &s
}

// unkept says where a note that a plan can't keep is.
func unkept(n plan.Note) string {
	quote := func() string {
		return fmt.Sprintf("%q", clip(strings.TrimSpace(firstLine(strings.TrimLeft(n.Body, "\n")))))
	}
	switch n.Kind {
	case plan.NoteSection:
		return "## " + n.Title
	case plan.NoteHeader:
		return "the lines under the objective, " + quote()
	}
	where := "## " + headingFor(n.Kind)
	if n.Kind == plan.NoteTaskIntro {
		where = "## " + headingFor(plan.NoteTaskList)
	}
	if n.Kind == plan.NoteBreakdown && n.TaskID != "" {
		return "### " + n.Title + " in " + where + " (a task's entry is only its fields: **Design**:, **Relevant files**:, " +
			"**Unknowns / risks**: and **Verification**:, each once, at the start of a line)"
	}
	if n.Title != "" {
		return "### " + n.Title + " in " + where
	}
	return "text in " + where + ", " + quote()
}

// UnkeptError is the error for a plan with text it can't keep.
func UnkeptError(slug string, unkept []string) error {
	return fmt.Errorf("plan %s: a plan keeps text only in its Project Background, Agent Instructions and Work Log, and in "+
		"its tasks' fields; move this text into one of those, or into a note artifact (gad artifacts create, kind note, "+
		"with the text): %s", slug, strings.Join(unkept, "; "))
}

// isIntroBlock reports whether n is one block of its section's template intro, as a plan has it when the rest of the
// intro was edited away or a block was added to it: gad's own text all the same.
func isIntroBlock(n plan.Note) bool {
	return isIntro(n) && slices.Contains(sectionIntros()[n.Kind], n.Body)
}

// AsKept is d as a save and a load give it back: its sections as one note each, with the IDs made from the plan's
// (plan.SectionNoteID), then its Work Log, with the rest of its notes gone. It's for comparing a document read from
// markdown with the stored one; it doesn't check what Keep refuses.
func AsKept(d plan.Document) plan.Document {
	k := Keep(d)
	notes := []plan.Note{}
	for _, s := range []struct {
		kind plan.NoteKind
		text *string
	}{{plan.NoteInstructions, k.Instructions}, {plan.NoteBackground, k.Background}} {
		if s.text != nil {
			notes = append(notes, plan.Note{ID: plan.SectionNoteID(d.Plan.ID, s.kind), PlanID: d.Plan.ID, Kind: s.kind, Body: *s.text})
		}
	}
	d.Notes = append(notes, k.Log...)
	d.SortNotes()
	d.DeriveSlugs()
	return d
}
