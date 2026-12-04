package mdplan

import (
	"fmt"
	"regexp"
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

// splitFields reads a Breakdown entry's body as fields. ok is false unless the body is only the
// known labels, each once, in order, each with a value, starting at its first non-blank line,
// with no other bold label and no heading at the start of a line outside fenced code.
func splitFields(body string) (fields [4]*string, ok bool) {
	lines := strings.Split(body, "\n")
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	if start == len(lines) || !fieldLabelRe.MatchString(lines[start]) {
		return fields, false // empty, or text or code before the first label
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
			return fields, false
		}
	}
	for k, f := range found {
		if k > 0 && f.idx <= found[k-1].idx {
			return fields, false // repeated, or out of order
		}
		stop := len(lines)
		if k+1 < len(found) {
			stop = found[k+1].line
		}
		first := strings.TrimPrefix(fieldLabelRe.FindStringSubmatch(lines[f.line])[2], " ")
		value := strings.Join(trimBlank(append([]string{first}, lines[f.line+1:stop]...)), "\n")
		if strings.TrimSpace(value) == "" {
			return fields, false
		}
		fields[f.idx] = &value
	}
	return fields, true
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
// task and no other Breakdown note names that task.
func splitBreakdown(d *plan.Document) {
	entries := map[plan.NullID]int{}
	for _, n := range d.Notes {
		if n.Kind == plan.NoteBreakdown && n.TaskID != "" {
			entries[n.TaskID]++
		}
	}
	for i := range d.Notes {
		n := &d.Notes[i]
		if n.Kind != plan.NoteBreakdown || n.TaskID == "" || entries[n.TaskID] != 1 {
			continue
		}
		m := oneTaskRe.FindStringSubmatch(n.Title)
		if m == nil || moreTasksRe.MatchString(m[2]) {
			continue
		}
		fields, ok := splitFields(n.Body)
		if !ok {
			continue
		}
		for j := range d.Tasks {
			t := &d.Tasks[j]
			if plan.NullID(t.ID) != n.TaskID || !t.Kind.InTaskList() || t.HasFields() {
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
