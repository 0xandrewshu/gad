package mdplan

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

var update = flag.Bool("update", false, "rewrite golden files")

// TestRenderGolden renders testdata/plans/basic.json (convert's output for basic.md) and
// compares it with basic.rendered.md; converting that back gives basic.json again.
func TestRenderGolden(t *testing.T) {
	data, err := os.ReadFile("../../testdata/plans/basic.json")
	if err != nil {
		t.Fatal(err)
	}
	d, err := plan.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	got := Render(d)
	const golden = "../../testdata/plans/basic.rendered.md"
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("render differs from %s (run with -update):\n%s", golden, got)
	}
	back, _, err := Parse(got, "basic", madeIDs(t))
	if err != nil {
		t.Fatal(err)
	}
	checkNoMadeIDs(t, back)
	var out bytes.Buffer
	if err := plan.Encode(&out, back); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) {
		t.Errorf("convert of the render differs from basic.json:\n%s", out.String())
	}
}

// TestRenderSynthesizesSections: a document with no section notes renders the Task List and every known section in
// the template's order, with gad's header items and intros. Once EnsureHeadings has given the sections with text a
// heading note, it reads back to the same notes: Parse drops gad's own text, so no new note is kept.
func TestRenderSynthesizesSections(t *testing.T) {
	gen := plan.SeqIDs()
	p := gen()
	d := plan.Document{
		Plan: plan.Plan{ID: p, Slug: "x", Title: "X", CreatedAt: ptr("2026-11-29")},
		Notes: []plan.Note{
			{ID: gen(), PlanID: p, Slug: "log-1", Kind: plan.NoteLog, Body: "- did a thing"},
			{ID: gen(), PlanID: p, Slug: "background-1", Kind: plan.NoteBackground, Body: "Why."},
		},
	}
	r := Render(d)
	md := string(r)
	want := "# X <!-- gad:plan:" + p + " -->\n\n- **Created**: 2026-11-29\n- **Origin**: (none)\n- **Related Plans**: (none)\n\n" +
		renderWorkflow() + "\n\n## Agent Instructions <!-- gad:section:instructions -->\n\n## Task List\n\n"
	if len(md) < len(want) || md[:len(want)] != want {
		t.Fatalf("render:\n%s", md)
	}
	if i, j := strings.Index(md, "## Project Background"), strings.Index(md, "## Work Log"); i < 0 || j < i {
		t.Errorf("sections out of template order:\n%s", md)
	}
	for _, intro := range []string{"Implementation design doc, one entry per task", "When the user tells you to save a task for later"} {
		if !strings.Contains(md, intro) {
			t.Errorf("render lacks gad's intro %q", intro)
		}
	}
	EnsureHeadings(&d, gen) // as the store does: the two sections with text get a heading note
	r = Render(d)
	back, _, err := Parse(r, "x", madeIDs(t))
	if err != nil {
		t.Fatal(err)
	}
	checkNoMadeIDs(t, back)
	if !bytes.Equal(Render(back), r) {
		t.Error("render isn't stable")
	}
	if len(back.Notes) != len(d.Notes) {
		t.Errorf("notes: %d after the round trip, %d before", len(back.Notes), len(d.Notes))
	}
}

func ptr(s string) *string { return &s }

// TestAgentInstructionsRenderFirst: the plan's Agent Instructions are read into notes of their own kind, and render
// right after gad's workflow, ahead of the Task List, even when the file had them last. Rendered again, they stay.
func TestAgentInstructionsRenderFirst(t *testing.T) {
	src := `# Demo

Ship it.

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: Build** ||||
| 1.1 | Build it | ⬜ TODO | Medium | |

## Work Log

## Agent Instructions

Run the tests with make check before each commit.

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|

## Links

| From | Kind | To | Note |
|------|------|----|------|
`
	doc, _, err := Parse([]byte(src), "demo", plan.SeqIDs())
	if err != nil {
		t.Fatal(err)
	}
	var kinds []plan.NoteKind
	for _, n := range doc.Notes {
		if n.Body == "Run the tests with make check before each commit." {
			kinds = append(kinds, n.Kind)
		}
	}
	if !slices.Equal(kinds, []plan.NoteKind{plan.NoteInstructions}) {
		t.Fatalf("the instructions' notes have kinds %v, want [instructions]", kinds)
	}
	got := string(Render(doc))
	workflow, instr, list := strings.Index(got, "## Task Update Workflow"), strings.Index(got, "## Agent Instructions"), strings.Index(got, "## Task List")
	if workflow < 0 || workflow >= instr || instr >= list {
		t.Fatalf("want the workflow, then Agent Instructions, then the Task List:\n%s", got)
	}
	back, _, err := Parse([]byte(got), "demo", plan.SeqIDs())
	if err != nil {
		t.Fatal(err)
	}
	if again := string(Render(back)); again != got {
		t.Errorf("rendered again:\n%s\nwant\n%s", again, got)
	}
}

// TestAdditionalNotesGone: a plan's notes are artifacts, so a file's ## Additional Notes is read, with a warning, as a
// section of its own when it has text, and dropped when it's empty; as one part to store, it's refused.
func TestAdditionalNotesGone(t *testing.T) {
	const appendices = "\n\n## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|---|---|---|---|\n\n## Blockers\n\n| Task | Waits on | Kind | Note | State |\n|---|---|---|---|---|\n\n## Links\n\n| From | Kind | To | Note |\n|---|---|---|---|\n"
	for name, c := range map[string]struct {
		section string
		kept    bool
	}{
		"empty":     {"## Additional Notes\n", false},
		"with text": {"## Additional Notes\n\n- A finding.\n\n### Why\n\nBecause.", true},
	} {
		doc, warns, err := Parse([]byte("# X\n\n- **Created**: 2026-12-20\n\n"+c.section+appendices), "x", plan.SeqIDs())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(warns) != 1 || !strings.Contains(warns[0].Message, "gad artifacts create") {
			t.Errorf("%s: warnings %v; want one that names gad artifacts create", name, warns)
		}
		var kept []plan.Note
		for _, n := range doc.Notes {
			if n.Kind == plan.NoteAdditional || n.Title == "Additional Notes" {
				kept = append(kept, n)
			}
		}
		if !c.kept && len(kept) != 0 {
			t.Errorf("%s: kept %+v", name, kept)
		}
		if c.kept && (len(kept) != 1 || kept[0].Kind != plan.NoteSection || kept[0].Body != "- A finding.\n\n### Why\n\nBecause.") {
			t.Errorf("%s: kept %+v; want one section note with all the text", name, kept)
		}
	}
	if _, err := ParseNote([]byte("## Additional Notes\n\nA finding.\n"), true); err == nil || !strings.Contains(err.Error(), "gad artifacts create") {
		t.Errorf("as a part: %v; want it refused, naming gad artifacts create", err)
	}
}

// madeIDs is an ID generator for parsing a render back: a line that gets a new ID must be text gad writes itself, which
// Parse then drops, so no note with one of these IDs may be kept (checkNoMadeIDs).
func madeIDs(t *testing.T) plan.IDGen {
	t.Helper()
	n := 0
	return func() string { n++; return fmt.Sprintf("ffffffff-0000-7000-8000-%012d", n) }
}

// checkNoMadeIDs fails if back kept a note whose ID madeIDs made.
func checkNoMadeIDs(t *testing.T, back plan.Document) {
	t.Helper()
	for _, n := range back.Notes {
		if strings.HasPrefix(n.ID, "ffffffff-") {
			t.Errorf("parse kept a note with a new ID: %+v", n)
		}
	}
}
