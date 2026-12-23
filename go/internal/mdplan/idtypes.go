package mdplan

import (
	"fmt"
	"regexp"
	"strings"

	"gad/internal/plan"
)

// Typed ID comments. Before anything reads
// the plan, checkIDTypes walks its lines outside fenced code and holds every ID comment to the
// type of the row it's on: the H1 title is the plan; in the Task List, a phase row (empty first
// cell) is a phase and any other row a task; in Future to-dos, a checklist item is a to-do; a
// "## Blockers", "## Links" or "## Artifacts" row is a blocker, a link or an artifact; every other line is a note's. An
// untyped comment (T4) or one of the wrong type (T5) fails the conversion, naming the line, so a
// file that missed the re-render can't silently lose its IDs.

var idTypes = map[string]string{ // type, how an error names its row
	idPlan: "the title", idPhase: "a phase row", idTask: "a task row", idTodo: "a to-do",
	idNote: "a note", idLog: "a Work Log entry", idBlocker: "a Blockers row or entry", idLink: "a Links row",
	idArtifact: "an Artifacts row",
}

// phaseRowRe is a Task List row with an empty first cell: a phase.
var phaseRowRe = regexp.MustCompile(`^\|\s*\|`)

// checkIDTypes records an error for each ID comment in lines that is untyped or doesn't fit its row.
func (p *parser) checkIDTypes(lines []string, fence []bool) {
	section := "" // the current H2's heading, without its ID
	for i, l := range lines {
		if fence[i] {
			continue
		}
		lv, text := headingAt(lines, fence, i)
		if lv == 2 {
			section, _ = cutID(text)
			section = strings.Join(strings.Fields(section), " ")
		}
		ends := []string{l}
		if strings.HasPrefix(l, "|") {
			// A row's comment ends a cell: usually the last, but a phase row's is in its name
			// cell, which the parser reads even when another cell has text.
			ends = strings.Split(strings.Trim(l, " |"), "|")
		}
		if _, name, _ := cutHandle(strings.TrimSpace(l)); name != "" {
			if k, ok := sectionHandles[name]; !ok || lv != 2 || sectionKind(section) != k {
				p.errors = append(p.errors, Warning{i + 1, fmt.Sprintf("<!-- gad:section:%s --> belongs on the heading of its section: ## %s or ## %s",
					name, headingFor(plan.NoteBackground), headingFor(plan.NoteInstructions))})
			}
			continue
		}
		want := lineType(section, l, lv)
		for _, end := range ends {
			p.checkIDType(i, strings.TrimSpace(end), want)
		}
	}
}

// checkIDType records an error if end finishes with an ID comment that is untyped or not of
// type want; i is its line's index.
func (p *parser) checkIDType(i int, end, want string) {
	m := idSuffixRe.FindStringSubmatch(end)
	if m == nil {
		return
	}
	got, id := m[1], m[2]
	switch {
	case got == "":
		p.errors = append(p.errors, Warning{i + 1, fmt.Sprintf(
			"untyped ID comment <!-- gad:%s -->: write it <!-- gad:%s:%s -->, or re-render the plan from the database (gad sync pull <plan> --discard; see docs/plan-skills.md)",
			id, want, id)})
	case idTypes[got] == "":
		p.errors = append(p.errors, Warning{i + 1, fmt.Sprintf("ID comment type %q isn't one of plan, phase, task, todo, note, log, blocker, link, artifact", got)})
	case got == idNote && want == idLog: // a file from before Work Log entries had their own type
	case got != want:
		msg := fmt.Sprintf("%s has a %s ID comment", idTypes[want], got)
		if (got == idTodo && want == idTask) || (got == idTask && want == idTodo) {
			// T6: moving a row between the Task List and Future to-dos keeps its ID once retyped.
			msg += fmt.Sprintf("; to make it a %s, change the comment to gad:%s:%s", map[string]string{idTask: "task", idTodo: "to-do"}[want], want, id)
		} else {
			msg += fmt.Sprintf(", want gad:%s", want)
		}
		p.errors = append(p.errors, Warning{i + 1, msg})
	}
}

// lineType is the ID type a comment ending line l should have: l is in the H2 section titled
// section, and is a heading of level lv (0 if it isn't one).
func lineType(section, l string, lv int) string {
	switch {
	case lv == 1:
		return idPlan
	case lv == 3 && strings.EqualFold(section, blockersHeading):
		return idBlocker
	case lv == 2:
		return idNote
	case lv > 0 && sectionKind(section) == plan.NoteLog:
		return idLog
	case lv > 0:
		return idNote
	case strings.HasPrefix(l, "|"):
		switch {
		case sectionKind(section) == knownSections["task list"]:
			if phaseRowRe.MatchString(l) {
				return idPhase
			}
			return idTask
		case strings.EqualFold(section, blockersHeading):
			return idBlocker
		case strings.EqualFold(section, linksHeading):
			return idLink
		case strings.EqualFold(section, artifactsHeading):
			return idArtifact
		}
	case sectionKind(section) == knownSections["future to-dos"] && todoRe.MatchString(l):
		return idTodo
	case sectionKind(section) == plan.NoteLog:
		return idLog
	}
	return idNote
}
