package mdplan

import (
	"strings"
	"testing"

	"gad/internal/plan"
)

const taskList = "## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|------|--------|----------|----------|\n\n"

// tail is the appendices a plan needs to parse.
const tail = "\n## Blockers\n\n| Task | Waits on | Kind | Note | State |\n|---|---|---|---|---|\n\n## Links\n\n| From | Kind | To | Note |\n|---|---|---|---|\n"

// TestSectionHandles: Project Background and Agent Instructions render with their handle and read back with no
// heading note; an old note ID on their heading is still read; a handle anywhere but on its own heading is refused.
// Work Log entries carry a log ID, and an older note ID there is still read.
func TestSectionHandles(t *testing.T) {
	const old = "0193b0a0-0000-7000-8000-0000000000aa"
	const entry = "0193b0a0-0000-7000-8000-0000000000bb"
	src := "# X <!-- gad:plan:0193b0a0-0000-7000-8000-000000000001 -->\n\n" +
		"## Agent Instructions\n\nAsk first.\n\n" +
		"## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|------|--------|----------|----------|\n\n" +
		"## Project Background <!-- gad:note:" + old + " -->\n\nWhy.\n\n" +
		"## Work Log\n\n- did a thing <!-- gad:note:" + entry + " -->\n" + tail
	d, _, err := Parse([]byte(src), "x", plan.SeqIDs())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range d.Notes {
		if n.Kind == plan.NoteSection && (n.Title == "Project Background" || n.Title == "Agent Instructions") {
			t.Errorf("a heading note for %s: %+v", n.Title, n)
		}
	}
	md := string(Render(d))
	for _, want := range []string{
		"## Agent Instructions <!-- gad:section:instructions -->\n\n",
		"## Project Background <!-- gad:section:background -->\n\n",
		"- did a thing <!-- gad:log:" + entry + " -->",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("render lacks %q:\n%s", want, md)
		}
	}
	back, _, err := Parse([]byte(md), "x", madeIDs(t))
	if err != nil {
		t.Fatal(err)
	}
	checkNoMadeIDs(t, back)
	if string(Render(back)) != md {
		t.Error("render isn't stable")
	}

	// On the page, the two sections are named by their heading.
	page, err := NewPage(back, nil, nil, allHere)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range page.Sections {
		if s.Kind == plan.NoteBackground || s.Kind == plan.NoteInstructions {
			got = append(got, s.Anchor+" "+s.Title)
		}
	}
	if want := "section_agent_instructions Agent Instructions|section_project_background Project Background"; strings.Join(got, "|") != want {
		t.Errorf("page sections %q, want %q", strings.Join(got, "|"), want)
	}

	for name, c := range map[string]struct{ src, want string }{
		"on the other section": {"## Agent Instructions <!-- gad:section:background -->\n", "belongs on the heading of its section"},
		"on a block":           {"## Project Background\n\nWhy. <!-- gad:section:background -->\n", "belongs on the heading of its section"},
		"unknown name":         {"## Risks <!-- gad:section:risks -->\n", "belongs on the heading of its section"},
		"log outside the log":  {"## Project Background\n\n<!-- gad:log:" + entry + " -->\nWhy.\n", "has a log ID comment, want gad:note"},
	} {
		_, _, err := Parse([]byte("# X\n\n"+taskList+c.src+tail), "x", plan.SeqIDs())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}

// TestSectionPart: a section with a handle is written as a part with the plan's version on its handle, and read back
// by its name.
func TestSectionPart(t *testing.T) {
	d, _, err := Parse([]byte("# X\n\n"+taskList+"## Project Background\n\nWhy.\n"+tail), "x", plan.SeqIDs())
	if err != nil {
		t.Fatal(err)
	}
	const v = "2026-01-02T03:04:05.000000Z"
	part, _ := RenderSection(d, "project background", v)
	if !strings.HasPrefix(string(part), "## Project Background <!-- gad:section:background "+v+" -->\n\n") {
		t.Fatalf("part:\n%s", part)
	}
	p, err := ParseNote(part, false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Section != "background" || p.Version != v || p.ID != "" || strings.Contains(p.Text, v) {
		t.Errorf("parsed %+v", p)
	}
	if _, err := ParseNote([]byte("## Agent Instructions <!-- gad:section:background -->\n\nX\n"), false); err == nil {
		t.Error("a handle on another section's heading was read")
	}
	src, _ := RenderWith(d, SectionKey(p.Section), strings.Replace(p.Text, "Why.", "Why not.", 1))
	if !strings.Contains(string(src), "## Project Background <!-- gad:section:background -->\n\n") || !strings.Contains(string(src), "Why not.") {
		t.Errorf("RenderWith:\n%s", src)
	}
}
