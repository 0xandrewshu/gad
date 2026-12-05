package mdplan

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"
)

// Task Breakdown fields. A Breakdown
// entry that is one task with only the labelled fields is read into the task's fields, and its
// note keeps just the heading. Every other entry stays one verbatim note.

// fieldLabels are the labels render writes, in FieldNames order.
var fieldLabels = []string{"Design", "Relevant files", "Unknowns / risks", "Verification"}

var (
	// A field label at the start of a line: "**Design**: …". Unknowns is read under its old
	// name too.
	fieldLabelRe = regexp.MustCompile(`^\*\*(Design|Relevant files|Unknowns / risks|Unknowns / blockers|Verification)\*\*:(.*)$`)
	// Any other bold label at the start of a line ("**Build spec**:", "**Decision (…):**"), or a
	// known one with words before its colon ("**Design** (narrowed …):"). Either keeps the entry
	// verbatim.
	otherLabelRe = regexp.MustCompile(`^\*\*[^*]+(\*\*\s*:|:\*\*)|^\*\*(Design|Relevant files|Unknowns[^*]*|Verification)\*\*\s*\(`)
	// A heading for exactly one task: "Task 1.1", "Task 1.1 — …"; not "Tasks 1.1–1.3", "Task
	// 2.2 / 2.3" or "Task 1.1 and 1.2".
	oneTaskRe   = regexp.MustCompile(`^Task ([0-9]+[A-Z]*\.[0-9]+[A-Z]*)\b(.*)$`)
	moreTasksRe = regexp.MustCompile(`^\s*(?:[–\-/,&]|and)\s*[0-9]+[A-Z]*\.[0-9]`)
	// A line that starts or continues a block a following label line would join: a list item, a
	// table row, a code fence, a quote, or an indented line.
	headingLineRe = regexp.MustCompile(`^#{1,6}(\s|$)`)
	blockLineRe   = regexp.MustCompile("^\\s*(?:[-*+]|[0-9]+[.)])\\s|^\\s*\\||^\\s*(?:```|~~~)|^\\s*>|^ {2,}\\S")
)

func fieldIndex(label string) int {
	if label == "Unknowns / blockers" {
		return 2
	}
	for i, l := range fieldLabels {
		if l == label {
			return i
		}
	}
	return -1
}

// splitFields reads a Breakdown entry's body as fields. why says what keeps it text instead, unless the body is only the
// known labels, each once, in any order, starting at its first non-blank line,
// with no other bold label and no heading at the start of a line outside fenced code. A label with no text is no field.
func splitFields(body string) (fields [4]*string, why string) {
	lines := strings.Split(body, "\n")
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	if start == len(lines) || !fieldLabelRe.MatchString(lines[start]) {
		return fields, "it has text before the first label"
	}
	type field struct{ idx, line int }
	var found []field
	fence := "" // the open fence's run of ` or ~; a closer uses the same character, at least as many
	for i := start; i < len(lines); i++ {
		l := lines[i]
		if run := fenceRun(l); run != "" {
			switch {
			case fence == "":
				fence = run
			case run[0] == fence[0] && len(run) >= len(fence) && strings.TrimSpace(strings.TrimLeft(l, " ")[len(run):]) == "":
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		if m := fieldLabelRe.FindStringSubmatch(l); m != nil {
			found = append(found, field{fieldIndex(m[1]), i})
			continue
		}
		if otherLabelRe.MatchString(l) || headingLineRe.MatchString(l) {
			return fields, fmt.Sprintf("%q starts something that isn't one of the four fields", clip(l))
		}
	}
	some := false
	for k, f := range found {
		if slices.ContainsFunc(found[:k], func(o field) bool { return o.idx == f.idx }) {
			return [4]*string{}, fmt.Sprintf("it has **%s** twice", fieldLabels[f.idx])
		}
		stop := len(lines)
		if k+1 < len(found) {
			stop = found[k+1].line
		}
		first := strings.TrimPrefix(fieldLabelRe.FindStringSubmatch(lines[f.line])[2], " ")
		value := strings.Join(trimBlank(append([]string{first}, lines[f.line+1:stop]...)), "\n")
		if strings.TrimSpace(value) != "" {
			fields[f.idx], some = &value, true
		}
	}
	if !some {
		return fields, "none of its labels has text"
	}
	return fields, ""
}

// anyLabel reports whether a line of body, outside fenced code, starts with one of the four labels, so that the entry
// looks like one with fields.
func anyLabel(body string) bool {
	in := false
	for _, l := range strings.Split(body, "\n") {
		if fenceRun(l) != "" {
			in = !in
		} else if !in && fieldLabelRe.MatchString(l) {
			return true
		}
	}
	return false
}

// CheckField refuses a field value that wouldn't read back from the markdown renderFields writes:
// splitFields would take a line of it for a label or a heading, and keep the whole entry as text
// or put part of it in another field. The first line is safe, since it follows the field's label.
func CheckField(value string) error {
	fence, opened := "", 0
	for i, l := range strings.Split(value, "\n") {
		if run := fenceRun(l); run != "" {
			switch {
			case fence == "":
				fence, opened = run, i+1
			case run[0] == fence[0] && len(run) >= len(fence) && strings.TrimSpace(strings.TrimLeft(l, " ")[len(run):]) == "":
				fence = ""
			}
			continue
		}
		if fence != "" || i == 0 {
			continue
		}
		switch {
		case fieldLabelRe.MatchString(l), otherLabelRe.MatchString(l):
			return fmt.Errorf("line %d starts with a bold label (%q), which the plan's markdown would read as "+
				"another Task Breakdown field; write the label without bold", i+1, clip(l))
		case headingLineRe.MatchString(l):
			return fmt.Errorf("line %d is a heading (%q), which would end the task's entry in the plan's "+
				"markdown; write it as plain text", i+1, clip(l))
		}
	}
	if fence != "" {
		return fmt.Errorf("the code block opened on line %d is never closed", opened)
	}
	return nil
}

// clip shortens a line for an error message.
func clip(l string) string {
	if r := []rune(l); len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return l
}

// splitBreakdown moves each splittable Breakdown entry into its task's fields, leaving the note
// with its heading and an empty body. An entry is split only when its heading names exactly one
// task and no other Breakdown note names that task. keep is told of each entry of one task that has fields' labels and
// isn't split: its text is safe, but the task has no design for `gad tasks get`.
func splitBreakdown(d *plan.Document, keep func(t plan.Task, why string)) {
	entries := map[plan.NullID]int{}
	for _, n := range d.Notes {
		if n.Kind == plan.NoteBreakdown && n.TaskID != "" {
			entries[n.TaskID]++
		}
	}
	for i := range d.Notes {
		n := &d.Notes[i]
		if n.Kind != plan.NoteBreakdown || n.TaskID == "" {
			continue
		}
		m := oneTaskRe.FindStringSubmatch(n.Title)
		if m == nil || moreTasksRe.MatchString(m[2]) {
			continue
		}
		fields, why := splitFields(n.Body)
		if entries[n.TaskID] != 1 {
			why = "the task has several entries"
		}
		for j := range d.Tasks {
			t := &d.Tasks[j]
			if plan.NullID(t.ID) != n.TaskID || !t.Kind.InTaskList() || t.HasFields() {
				continue
			}
			if why != "" {
				if anyLabel(n.Body) {
					keep(*t, why)
				}
				continue
			}
			t.Design, t.RelevantFiles, t.Unknowns, t.Verification = fields[0], fields[1], fields[2], fields[3]
			n.Body = ""
		}
	}
}

// renderFields writes a task's fields as a Breakdown entry's body: each field that isn't nil,
// in order, as "**Label**: value". A value whose first line starts a block (a list, a table, a
// fence, a quote) goes on the line after its label. The next label follows on the next line,
// unless the value before it ends in such a block, which a label line would otherwise join:
// then a blank line comes first.
func renderFields(t plan.Task) string {
	var b strings.Builder
	prev := ""
	for i, f := range t.Fields() {
		if f == nil {
			continue
		}
		if b.Len() > 0 {
			if blockLineRe.MatchString(prev) {
				b.WriteString("\n\n")
			} else {
				b.WriteString("\n")
			}
		}
		b.WriteString("**" + fieldLabels[i] + "**:")
		if blockLineRe.MatchString(firstLine(*f)) {
			b.WriteString("\n")
		} else {
			b.WriteString(" ")
		}
		b.WriteString(*f)
		prev = lastLine(*f)
	}
	return b.String()
}

// fenceRun is the run of ` or ~ (three or more) a fence line starts with, after up to three
// spaces, or "".
func fenceRun(l string) string {
	t := strings.TrimLeft(l, " ")
	if len(l)-len(t) > 3 || len(t) < 3 || (t[0] != '`' && t[0] != '~') {
		return ""
	}
	n := 0
	for n < len(t) && t[n] == t[0] {
		n++
	}
	if n < 3 {
		return ""
	}
	return t[:n]
}

func lastLine(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
