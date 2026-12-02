package mdplan

import (
	"bytes"
	"flag"
	"os"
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
	back, _, err := Parse(got, "basic", func() string { t.Fatal("parse made a new ID"); return "" })
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := plan.Encode(&out, back); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) {
		t.Errorf("convert of the render differs from basic.json:\n%s", out.String())
	}
}

// TestRenderSynthesizesSections renders a document with no section notes, as one an agent
// built by hand: the Task List and the sections with content get the template's headings, in
// the template's order, and EnsureSections gives them IDs so a round trip is exact.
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
	md := string(Render(d))
	want := "# X <!-- gad:plan:" + p + " -->\n\n- **Created**: 2026-11-29\n\n## Task List\n\n"
	if len(md) < len(want) || md[:len(want)] != want {
		t.Fatalf("render:\n%s", md)
	}
	if i, j := bytes.Index([]byte(md), []byte("## Project Background")), bytes.Index([]byte(md), []byte("## Work Log")); i < 0 || j < i {
		t.Errorf("sections out of template order:\n%s", md)
	}
	EnsureSections(&d, gen)
	d.SortNotes()
	r := Render(d)
	back, _, err := Parse(r, "x", func() string { t.Fatal("parse made a new ID"); return "" })
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(Render(back), r) {
		t.Error("render after EnsureSections isn't stable")
	}
	if len(back.Notes) != len(d.Notes) {
		t.Errorf("notes: %d after the round trip, %d before", len(back.Notes), len(d.Notes))
	}
}

func ptr(s string) *string { return &s }
