package mdplan

import (
	"regexp"
	"strings"

	"gad/internal/plan"
)

// The line-level reading every section but the Task List table uses. A plan's text is kept
// verbatim, so instead of a markdown AST this works on source lines, with just enough CommonMark
// to split them safely: fenced code (so a "# comment" in a shell block isn't a heading), ATX
// headings at column 0, list items, and blank-line-separated blocks.

// idComment is how an item's ID rides in the markdown: an HTML comment naming the row's type and
// ID, <!-- gad:task:<id> -->, which renders as nothing. It ends a heading line, a table cell or a
// list item's first line, or sits on its own line just before a block. The types are the ID kinds below; checkIDTypes holds each comment to the
// type of the row it's on before anything reads it, so the readers here take any type. The older
// untyped form, <!-- gad:<id> -->, still matches the patterns, so checkIDTypes can refuse it by
// line (T4) instead of it being read as text.
//
// The plan's own comment, on the title, also holds the version of the plan the file was written from:
// <!-- gad:plan:<id> <updated_at> -->. `gad sync push` reads it to tell the file's edits from an older
// file put back by git. It isn't part of the plan document.
const (
	idPlan     = "plan"
	idPhase    = "phase"
	idTask     = "task"
	idTodo     = "todo"
	idNote     = "note"
	idLog      = "log"     // a Work Log entry's note; files from before it have note there, which is still read
	idSection  = "section" // a section's handle, by name: see handleRe
	idBlocker  = "blocker"
	idLink     = "link"
	idArtifact = "artifact"
)

const versionPattern = `[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?Z`

const uuidPattern = `[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`

var (
	// The type token is wider than the known types, so checkIDTypes can name a bad one ("Task",
	// "task2") instead of the comment going unread.
	idSuffixRe = regexp.MustCompile(` ?<!-- gad:(?:([A-Za-z0-9_-]+):)?(` + uuidPattern + `)(?: (` + versionPattern + `))? -->$`)
	idLineRe   = regexp.MustCompile(`^<!-- gad:(?:([A-Za-z0-9_-]+):)?(` + uuidPattern + `) -->$`)
	// handleRe is a section's handle, which ends the heading of a section read and edited by its name rather than by a
	// row's ID: <!-- gad:section:background -->, with the plan's version when the section is sent as a part.
	handleRe = regexp.MustCompile(` ?<!-- gad:section:([A-Za-z0-9_-]+)(?: (` + versionPattern + `))? -->$`)
)

// sectionHandles are the sections a handle names, by the handle's name.
var sectionHandles = map[string]plan.NoteKind{"background": plan.NoteBackground, "instructions": plan.NoteInstructions}

// handleOf is the name of kind's handle, or "" for a section without one.
func handleOf(kind plan.NoteKind) string {
	for name, k := range sectionHandles {
		if k == kind {
			return name
		}
	}
	return ""
}

// handleKey is how the renderer's replace and add maps name a section with a handle, in place of a note's ID.
func handleKey(name string) string { return "section:" + name }

// sectionComment is the handle that ends the heading of the section of the given kind, with version unless it's "".
func sectionComment(kind plan.NoteKind, version string) string {
	name := handleOf(kind)
	if version != "" {
		name += " " + version
	}
	return "<!-- gad:" + idSection + ":" + name + " -->"
}

// cutHandle removes a trailing section handle from s, returning s without it, the handle's name and its version.
func cutHandle(s string) (rest, name, version string) {
	m := handleRe.FindStringSubmatchIndex(s)
	if m == nil {
		return s, "", ""
	}
	if m[4] >= 0 {
		version = s[m[4]:m[5]]
	}
	return strings.TrimRight(s[:m[0]], " "), s[m[2]:m[3]], version
}

// idComment returns the comment that carries a row's type and id.
func idComment(typ, id string) string { return "<!-- gad:" + typ + ":" + id + " -->" }

// planComment is the title's ID comment, with the plan's version unless it's "".
func planComment(id, version string) string {
	if version != "" {
		id += " " + version
	}
	return idComment(idPlan, id)
}

// Version returns the version a markdown plan's title says it was written from: the plan's updated_at
// then. It's "" when the title has none: a file nobody has pushed, or one from before gad wrote versions.
func Version(src []byte) string {
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	fence := fences(lines)
	for i := range lines {
		if lv, text := headingAt(lines, fence, i); lv == 1 {
			if m := idSuffixRe.FindStringSubmatch(text); m != nil && m[1] == idPlan {
				return m[3]
			}
			return ""
		}
	}
	return ""
}

// cutID removes a trailing ID comment from s, returning s without it and the ID ("" if none). A section's handle is
// removed too, with no ID: the section's kind is its heading's.
func cutID(s string) (string, string) {
	if rest, name, _ := cutHandle(s); name != "" {
		return rest, ""
	}
	m := idSuffixRe.FindStringSubmatchIndex(s)
	if m == nil {
		return s, ""
	}
	return strings.TrimRight(s[:m[0]], " "), s[m[4]:m[5]]
}

// blockID takes the ID off a block's lines: a first line that is only the comment, or a comment
// ending the first line. It returns the lines without it.
func blockID(lines []string) ([]string, string) {
	if len(lines) == 0 {
		return lines, ""
	}
	if m := idLineRe.FindStringSubmatch(lines[0]); m != nil {
		return lines[1:], m[2]
	}
	first, id := cutID(lines[0])
	if id == "" {
		return lines, ""
	}
	out := append([]string{first}, lines[1:]...)
	return out, id
}

// withID writes a note's body with its ID, of type typ: at the end of the first line of a list item (a line of its own
// would end the list), else on a line of its own before the block.
func withID(typ, id, body string) string {
	if id == "" {
		return body
	}
	first, rest, _ := strings.Cut(body, "\n")
	if isListItem(first) {
		if rest == "" && !strings.Contains(body, "\n") {
			return first + " " + idComment(typ, id)
		}
		return first + " " + idComment(typ, id) + "\n" + rest
	}
	return idComment(typ, id) + "\n" + body
}

var (
	headingRe  = regexp.MustCompile(`^(#{1,6})(?:[ \t]+(.*?))?[ \t]*$`)
	listItemRe = regexp.MustCompile(`^ ?([-*+]|[0-9]{1,9}[.)])( |$)`)
	todoRe     = regexp.MustCompile(`^[-*+] \[([ xX])\] (.*)$`)
)

// heading returns the level and text of an ATX heading at column 0, or 0.
func heading(line string) (int, string) {
	m := headingRe.FindStringSubmatch(line)
	if m == nil {
		return 0, ""
	}
	return len(m[1]), strings.TrimSpace(m[2])
}

// isListItem reports whether line starts a list item at the top level (indent 0 or 1).
func isListItem(line string) bool { return listItemRe.MatchString(line) }

func isBlank(line string) bool { return strings.TrimSpace(line) == "" }

func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// fences marks the lines that are part of a fenced code block: the opening line, the contents
// and the closing line. Fences may be indented (inside a list item). As in CommonMark, a backtick
// fence's info string can't hold a backtick, so inline code such as ```` ``` ```` doesn't open
// one; and a fence that never closes runs to the end.
func fences(lines []string) []bool {
	in, _ := fenceMarks(lines)
	return in
}

// fenceMarks is fences, plus which lines open a fence.
func fenceMarks(lines []string) (in, opens []bool) {
	in = make([]bool, len(lines))
	opens = make([]bool, len(lines))
	var char byte
	var length int
	open := false
	for i, l := range lines {
		t := strings.TrimLeft(l, " ")
		if open {
			in[i] = true
			if n := run(t, char); n >= length && strings.TrimSpace(t[n:]) == "" {
				open = false
			}
			continue
		}
		if c, n := fenceOpen(t); n > 0 {
			in[i], opens[i], open, char, length = true, true, true, c, n
		}
	}
	return in, opens
}

// fenceOpen returns the fence character and length if t (without its indent) opens a fence.
func fenceOpen(t string) (byte, int) {
	if t == "" || (t[0] != '`' && t[0] != '~') {
		return 0, 0
	}
	n := run(t, t[0])
	if n < 3 || (t[0] == '`' && strings.Contains(t[n:], "`")) {
		return 0, 0
	}
	return t[0], n
}

func run(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

// trimBlank drops blank lines from both ends.
func trimBlank(lines []string) []string {
	for len(lines) > 0 && isBlank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && isBlank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// splitBlocks splits lines (with their fence marks) into top-level blocks: each list item at the
// top level is a block, with everything indented under it and lazy continuation lines; anything
// else runs to the next blank line outside a fence. An ID comment line stays with the block after
// it. Blank lines between blocks are dropped.
func splitBlocks(lines []string, fence []bool) [][]string {
	var out [][]string
	i, n := 0, len(lines)
	for i < n {
		if !fence[i] && isBlank(lines[i]) {
			i++
			continue
		}
		start := i
		if !fence[i] && idLineRe.MatchString(lines[i]) && i+1 < n {
			i++
		}
		if !fence[i] && isListItem(lines[i]) {
			i++
			prevBlank := false
			for i < n {
				l := lines[i]
				if !fence[i] && isBlank(l) {
					prevBlank = true
					i++
					continue
				}
				if indent(l) < 2 && (!fence[i] || isFenceStart(lines, fence, i)) {
					if prevBlank || isListItem(l) || isHeadingLine(l) || idLineRe.MatchString(l) || fence[i] {
						break
					}
				}
				prevBlank = false
				i++
			}
		} else {
			for i < n && (fence[i] || !isBlank(lines[i])) {
				i++
			}
		}
		out = append(out, trimBlank(lines[start:i]))
	}
	return out
}

// isFenceStart reports whether line i opens a fence (rather than being inside one).
func isFenceStart(lines []string, fence []bool, i int) bool {
	_, opens := fenceMarks(lines)
	return fence[i] && opens[i]
}

func isHeadingLine(l string) bool { lv, _ := heading(l); return lv > 0 }

// headingAt returns the level and text of line i, or 0 when it's not a heading or is fenced.
func headingAt(lines []string, fence []bool, i int) (int, string) {
	if fence[i] {
		return 0, ""
	}
	return heading(lines[i])
}
