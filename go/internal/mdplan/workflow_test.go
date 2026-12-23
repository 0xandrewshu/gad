package mdplan

import (
	"strings"
	"testing"

	"gad/internal/plan"
)

// oldCopy is a plan stored when each had a workflow section of its own.
func oldCopy() plan.Document {
	gen := plan.SeqIDs()
	p := gen()
	note := func(kind plan.NoteKind, title, body string) plan.Note {
		return plan.Note{ID: gen(), PlanID: p, Kind: kind, Title: title, Body: body}
	}
	d := plan.Document{
		Phases: []plan.Phase{}, Tasks: []plan.Task{}, Blockers: []plan.Blocker{}, Waits: []plan.Wait{}, Links: []plan.Link{}, Artifacts: []plan.Artifact{},
		Plan: plan.Plan{ID: p, Slug: "x", Title: "X", CreatedAt: ptr("2026-11-29")},
		Notes: []plan.Note{
			note(plan.NoteSection, "Task Update Workflow", ""), note(plan.NoteSection, "Task List", ""), note(plan.NoteSection, "Work Log", ""),
			note(plan.NoteHeader, "", "- **Created**: 2026-11-29"),
			note(plan.NoteWorkflow, "", "Edit this file by hand."), note(plan.NoteLog, "", "- did a thing"),
		},
	}
	d.DeriveSlugs()
	return d
}

// TestRenderWorkflow: every plan's markdown has gad's workflow section, once and before the rest, whatever the plan stored.
// Its web page doesn't.
func TestRenderWorkflow(t *testing.T) {
	gen := plan.SeqIDs()
	for name, d := range map[string]plan.Document{"empty": {Plan: plan.Plan{ID: gen(), Slug: "x", Title: "X"}}, "with its own": oldCopy()} {
		md := string(Render(d))
		if strings.Count(md, "## Task Update Workflow") != 1 || !strings.Contains(md, renderWorkflow()+"\n\n## Agent Instructions <!-- gad:section:instructions -->\n\n## Task List") {
			t.Errorf("%s: no workflow section before the Task List:\n%s", name, md)
		}
		if strings.Contains(md, "by hand") {
			t.Errorf("%s: the stored copy shows:\n%s", name, md)
		}
		if text, _ := RenderSection(d, "task update workflow", "v"); string(text) != renderWorkflow()+"\n" {
			t.Errorf("%s: --section: %s", name, text)
		}
		page, err := NewPage(d, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range page.Sections {
			if s.Kind == plan.NoteWorkflow {
				t.Errorf("%s: the web page shows it: %+v", name, s)
			}
		}
		if own := string(RenderOwn(d)); strings.Contains(own, "Task Update Workflow") {
			t.Errorf("%s: RenderOwn has it:\n%s", name, own)
		}
	}
}

// TestParseWorkflow: the section isn't read into the plan, with a warning when it says something of its own.
func TestParseWorkflow(t *testing.T) {
	const rest = "\n\n## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|---|---|---|---|\n\n## Blockers\n\n| Task | Waits on | Kind | Note | State |\n|---|---|---|---|---|\n\n## Links\n\n| From | Kind | To | Note |\n|---|---|---|---|\n"
	for name, c := range map[string]struct {
		section string
		warns   int
	}{
		"gad's":          {renderWorkflow(), 0},
		"the template's": {"## Task Update Workflow\n\n" + workflowBodies()[1], 0},
		"its own":        {"## Task Update Workflow\n\nAsk before each push.", 1},
		"empty":          {"## Task Update Workflow", 0},
		"a second one":   {renderWorkflow() + "\n\n## Task Update Workflow\n\nAsk before each push.", 1},
	} {
		d, warns, err := Parse([]byte("# X\n\n- **Created**: 2026-11-29\n\n"+c.section+rest), "x", plan.SeqIDs())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(warns) != c.warns || c.warns == 1 && (warns[0].Line != 5+strings.Count(c.section[:strings.LastIndex(c.section, "## Task")], "\n") || !strings.Contains(warns[0].Message, "## Agent Instructions")) {
			t.Errorf("%s: warnings %v, want %d", name, warns, c.warns)
		}
		for _, n := range d.Notes {
			if isWorkflow(n) {
				t.Errorf("%s: stored %+v", name, n)
			}
		}
	}
}

// TestKeepWorkflow: a plan's own copy stays stored when its markdown, which doesn't have it, is read back.
func TestKeepWorkflow(t *testing.T) {
	d := oldCopy()
	back, _, err := Parse(Render(d), "x", madeIDs(t))
	if err != nil {
		t.Fatal(err)
	}
	checkNoMadeIDs(t, back)
	if len(back.Notes) != len(d.Notes)-2 {
		t.Fatalf("read back %d notes of %d", len(back.Notes), len(d.Notes))
	}
	KeepWorkflow(&back, d)
	back.DeriveSlugs()
	diffDocs(t, d, back)
}

// TestSecondWorkflow: a second copy that a plan stored stays stored too, and isn't shown.
func TestSecondWorkflow(t *testing.T) {
	d := oldCopy()
	d.Notes = append(d.Notes, plan.Note{ID: "0193b0a0-0000-7000-8000-0000000000ff", PlanID: d.Plan.ID, Kind: plan.NoteSection, Title: "Task Update Workflow", Body: "Ask first."})
	d.SortNotes()
	d.DeriveSlugs()
	md := Render(d)
	if strings.Count(string(md), "## Task Update Workflow") != 1 || strings.Contains(string(md)+string(RenderOwn(d)), "Ask first") {
		t.Errorf("the second copy shows:\n%s", md)
	}
	if _, titles := RenderSection(d, "no such section", ""); strings.Count(strings.Join(titles, "\n"), "Task Update Workflow") != 1 {
		t.Errorf("titles: %q", titles)
	}
	back, _, err := Parse(md, "x", madeIDs(t))
	if err != nil {
		t.Fatal(err)
	}
	checkNoMadeIDs(t, back)
	KeepWorkflow(&back, d)
	back.DeriveSlugs()
	diffDocs(t, d, back)
}

// TestUneditedOldWorkflow: a file that gad wrote with the plan's own copy, or without any, isn't an edited one.
func TestUneditedOldWorkflow(t *testing.T) {
	d := oldCopy()
	old := render(d, "v1", style{artifacts: true, stored: true})
	if !strings.Contains(string(old), "by hand") || !Unedited(old, d, "v1") {
		t.Errorf("a file from before counts as edited:\n%s", old)
	}
	if Unedited([]byte(strings.Replace(string(old), "by hand", "with care", 1)), d, "v1") {
		t.Error("an edited one doesn't")
	}
}
