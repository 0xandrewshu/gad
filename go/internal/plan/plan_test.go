package plan

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func readFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/plans/basic.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRoundTripIdenticalBytes(t *testing.T) {
	for _, name := range []string{"basic.json", "blockers-links.json"} {
		in, err := os.ReadFile("../../testdata/plans/" + name)
		if err != nil {
			t.Fatal(err)
		}
		d, err := Decode(bytes.NewReader(in))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var out bytes.Buffer
		if err := Encode(&out, d); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(in, out.Bytes()) {
			t.Fatalf("%s: round trip changed the bytes:\n%s", name, out.String())
		}
	}
}

func str(s string) *string { return &s }

// valid returns a small valid document built with SeqIDs.
func valid() Document {
	id := SeqIDs()
	planID := id()
	ph := Phase{ID: id(), PlanID: planID, Slug: "1", Title: "One"}
	return Document{
		Plan:   Plan{ID: planID, Slug: "p", Title: "P", CreatedAt: str("2026-11-01")},
		Phases: []Phase{ph},
		Tasks: []Task{
			{ID: id(), PlanID: planID, PhaseID: NullID(ph.ID), Slug: "1.1", Title: "A", Status: StatusTodo, Priority: PriorityHigh},
			{ID: id(), PlanID: planID, PhaseID: NullID(ph.ID), Slug: "1.2", Title: "B", Status: StatusCompleted, Priority: PriorityLow, Comments: str("c")},
		},
	}
}

func TestSeqIDsAreValid(t *testing.T) {
	if err := valid().Validate(); err != nil {
		t.Fatal(err)
	}
	gen := SeqIDs()
	for i := 0; i < 300; i++ {
		if id := gen(); !ValidID(id) {
			t.Fatalf("SeqIDs produced invalid %q", id)
		}
	}
	if id := NewID(); !ValidID(id) {
		t.Fatalf("NewID produced invalid %q", id)
	}
}

func TestValidateErrors(t *testing.T) {
	cases := map[string]struct {
		edit func(*Document)
		want string
	}{
		"uuidv4":        {func(d *Document) { d.Plan.ID = "0193f1a2-7c4e-4b3a-9f1e-3c2d4b5a6e7f" }, "not a lowercase UUIDv7"},
		"uppercase":     {func(d *Document) { d.Plan.ID = "0193F1A2-7C4E-7B3A-9F1E-3C2D4B5A6E7F" }, "not a lowercase UUIDv7"},
		"duplicate id":  {func(d *Document) { d.Tasks[1].ID = d.Tasks[0].ID }, "already used"},
		"bad phase_id":  {func(d *Document) { d.Tasks[0].PhaseID = NullID(NewID()) }, "not a phase in this document"},
		"dup task slug": {func(d *Document) { d.Tasks[1].Slug = "1.1" }, "duplicate task slug"},
		"dup phase slug": {func(d *Document) {
			d.Phases = append(d.Phases, Phase{ID: NewID(), PlanID: d.Plan.ID, Slug: "1", Title: "X"})
		}, "duplicate phase slug"},
		"bad status":     {func(d *Document) { d.Tasks[0].Status = "done" }, "unknown status"},
		"bad priority":   {func(d *Document) { d.Tasks[0].Priority = "urgent" }, "unknown priority"},
		"bad task slug":  {func(d *Document) { d.Tasks[0].Slug = "1" }, "doesn't look like 1.1"},
		"bad phase slug": {func(d *Document) { d.Phases[0].Slug = "b" }, "doesn't look like 1 or 2B"},
		"bad date":       {func(d *Document) { d.Plan.CreatedAt = str("Nov 1") }, "not YYYY-MM-DD"},
		"empty title":    {func(d *Document) { d.Plan.Title = "" }, "title is empty"},
		"empty slug":     {func(d *Document) { d.Plan.Slug = "" }, "slug is empty"},
		"bad kind":       {func(d *Document) { d.Tasks[0].Kind = "chore" }, "unknown kind"},
		"todo with phase": {func(d *Document) {
			d.Tasks[0].Kind, d.Tasks[0].Slug = KindTodo, "todo-1"
		}, "a todo has no phase"},
		"todo slug":     {func(d *Document) { d.Tasks[0].Kind, d.Tasks[0].PhaseID = KindTodo, "" }, "doesn't look like todo-1"},
		"title newline": {func(d *Document) { d.Tasks[0].Title = "a\nb" }, "title has a line break"},
		"cell newline":  {func(d *Document) { d.Tasks[1].Comments = str("a\nb") }, "comments has a line break"},
		"note task":     {func(d *Document) { d.Notes = []Note{note(d, func(n *Note) { n.TaskID = NullID(NewID()) })} }, "not a task in this document"},
		"note kind":     {func(d *Document) { d.Notes = []Note{note(d, func(n *Note) { n.Kind = "misc" })} }, "unknown kind"},
		"note empty":    {func(d *Document) { d.Notes = []Note{note(d, func(n *Note) { n.Body = "" })} }, "title and body are both empty"},
		"section title": {func(d *Document) {
			d.Notes = []Note{note(d, func(n *Note) { n.Kind, n.Slug = NoteSection, "section-1" })}
		}, "needs a title"},
		"empty field": {func(d *Document) { d.Tasks[0].Verification = str(" ") }, "verification is empty"},
		"todo field": {func(d *Document) {
			d.Tasks[0].Kind, d.Tasks[0].Slug, d.Tasks[0].PhaseID, d.Tasks[0].Design = KindTodo, "todo-1", "", str("x")
		}, "a todo has no Task Breakdown fields"},
		"fields and note text": {func(d *Document) {
			d.Tasks[0].Design = str("x")
			d.Notes = []Note{note(d, func(n *Note) { n.Kind, n.Slug, n.Title = NoteBreakdown, "breakdown-1", "Task 1.1 — T" })}
		}, "has Task Breakdown fields and this Breakdown note has text"},
	}
	for name, tc := range cases {
		d := valid()
		tc.edit(&d)
		err := d.Validate()
		var ve *ValidationError
		if !errors.As(err, &ve) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want an error containing %q", name, err, tc.want)
		}
	}
}

// note returns a valid log note for d, changed by edit.
func note(d *Document, edit func(*Note)) Note {
	n := Note{ID: NewID(), PlanID: d.Plan.ID, TaskID: NullID(d.Tasks[0].ID), Slug: "log-1", Kind: NoteLog, Body: "- did it"}
	edit(&n)
	return n
}

func TestValidNotesAndTodo(t *testing.T) {
	d := valid()
	d.Notes = []Note{note(&d, func(*Note) {}), {ID: NewID(), PlanID: d.Plan.ID, Slug: "section-1", Kind: NoteSection, Title: "Work Log"}}
	d.Tasks = append(d.Tasks, Task{ID: NewID(), PlanID: d.Plan.ID, Slug: "todo-1", Title: "Later", Kind: KindTodo, Status: StatusTodo, Priority: PriorityMedium})
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := Encode(&b, d); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"phase_id": null`) {
		t.Errorf("a todo's phase_id isn't written as null:\n%s", b.String())
	}
	back, err := Decode(&b)
	if err != nil {
		t.Fatal(err)
	}
	if back.Tasks[2].PhaseID != "" {
		t.Errorf("todo phase_id %q", back.Tasks[2].PhaseID)
	}
}

func TestDecodeRejects(t *testing.T) {
	in := string(readFixture(t))
	cases := map[string]string{
		"unknown field": strings.Replace(in, `"slug": "basic",`, `"slug": "basic", "extra": 1,`, 1),
		"missing field": strings.Replace(in, `"comments": null`, `"title2": null`, 1),
		"markdown":      "# A plan\n",
		"bad phase_id":  strings.Replace(in, `"phase_id": "00000000-0000-7000-8000-000000000002"`, `"phase_id": "00000000-0000-7000-8000-000000000099"`, 1),
	}
	for name, input := range cases {
		if _, err := Decode(strings.NewReader(input)); err == nil {
			t.Errorf("%s: Decode accepted it", name)
		}
	}
	if _, err := Decode(strings.NewReader("# A plan\n")); !errors.Is(err, ErrNotJSON) {
		t.Errorf("markdown: want ErrNotJSON, got %v", err)
	}
}

func TestEncodeEmptyListsAndHTML(t *testing.T) {
	d := Document{Plan: Plan{ID: NewID(), Slug: "s", Title: "a <b> & c"}}
	var out bytes.Buffer
	if err := Encode(&out, d); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	for _, want := range []string{`"phases": []`, `"tasks": []`, `"a <b> & c"`, `"objective": null`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in:\n%s", want, s)
		}
	}
	if !strings.HasSuffix(s, "}\n") {
		t.Error("no trailing newline")
	}
	if _, err := Decode(strings.NewReader(s)); err != nil {
		t.Errorf("encoded empty plan doesn't decode: %v", err)
	}
}

func TestCompareSlugs(t *testing.T) {
	ordered := []string{"0", "1", "2", "2B", "2C", "3", "10"}
	tasks := []string{"1.1", "1.2", "1.2B", "1.10", "2.1", "2B.1", "10.1"}
	for _, list := range [][]string{ordered, tasks} {
		for i := range list {
			for j := range list {
				got := CompareSlugs(list[i], list[j])
				want := 0
				if i < j {
					want = -1
				} else if i > j {
					want = 1
				}
				if got != want {
					t.Errorf("CompareSlugs(%q, %q) = %d, want %d", list[i], list[j], got, want)
				}
			}
		}
	}
}

func TestSort(t *testing.T) {
	tl := Document{
		Phases: []Phase{{ID: "b", Slug: "10"}, {ID: "a", Slug: "2"}},
		Tasks: []Task{
			{ID: "t3", Slug: "10.1", PhaseID: "b"},
			{ID: "t2", Slug: "2.10", PhaseID: "a"},
			{ID: "t1", Slug: "2.9", PhaseID: "a"},
		},
	}
	tl.Sort()
	var got []string
	for _, ph := range tl.Phases {
		got = append(got, ph.Slug)
	}
	for _, tk := range tl.Tasks {
		got = append(got, tk.Slug)
	}
	if strings.Join(got, " ") != "2 10 2.9 2.10 10.1" {
		t.Fatalf("got %v", got)
	}
}

// Task Breakdown fields: all four, none, or some; a Breakdown note with only a heading may sit
// beside them. They survive Encode and Decode, and a nil field is left out of the JSON.
func TestTaskBreakdownFields(t *testing.T) {
	d := valid()
	d.Tasks[0].Kind, d.Tasks[1].Kind = KindTask, KindTask // as Decode reads them back
	d.Tasks[0].Design, d.Tasks[0].RelevantFiles = str("Do it.\n\n- one\n- two"), str("`a.go`")
	d.Tasks[0].Unknowns, d.Tasks[0].Verification = str("None."), str("go test ./...")
	d.Tasks[1].Verification = str("Run it.")
	d.Notes = []Note{{
		ID: NewID(), PlanID: d.Plan.ID, TaskID: NullID(d.Tasks[0].ID), Slug: "breakdown-1",
		Title: "Task 1.1 — T", Kind: NoteBreakdown,
	}}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := Encode(&b, d); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Count(out, `"verification"`) != 2 || strings.Count(out, `"design"`) != 1 {
		t.Errorf("nil fields should be left out, set ones written:\n%s", out)
	}
	back, err := Decode(&b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Tasks, d.Tasks) {
		t.Errorf("tasks after Decode:\n%#v\nwant\n%#v", back.Tasks, d.Tasks)
	}
	if back.Tasks[1].Design != nil || !back.Tasks[1].HasFields() || valid().Tasks[0].HasFields() {
		t.Errorf("HasFields or nil fields wrong")
	}
}

// TestTitleLogEntriesOtherTaskLead: a Work Log note whose bold lead names another
// task gets its own task's heading, so the next parse doesn't relink it to the task in the lead.
func TestTitleLogEntriesOtherTaskLead(t *testing.T) {
	d := Document{
		Tasks: []Task{{ID: "t1", Slug: "1.1"}, {ID: "t2", Slug: "1.2"}},
		Notes: []Note{
			{Kind: NoteLog, TaskID: "t1", Body: "- **1.2**: reviewed"},
			{Kind: NoteLog, TaskID: "t2", Body: "- **1.2**: done"},
		},
	}
	d.TitleLogEntries()
	if d.Notes[0].Title != "Task 1.1" || d.Notes[1].Title != "" {
		t.Errorf("titles %q, %q; want \"Task 1.1\", \"\"", d.Notes[0].Title, d.Notes[1].Title)
	}
}

// TestOldDates: a document written before gad dropped not_before still decodes: not_before is dropped, and a
// date blocker becomes an external one.
func TestOldDates(t *testing.T) {
	in := []byte(`{"blockers": [{"kind": "external", "not_before": null}, {"kind": "date", "title": "", "not_before": "2099-12-04"}]}`)
	var doc struct{ Blockers []map[string]any }
	if err := json.Unmarshal(RenameOldFields(in), &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc.Blockers[0]["not_before"]; ok || doc.Blockers[1]["kind"] != "external" || doc.Blockers[1]["title"] != "Not before 2099-12-04" {
		t.Errorf("got %v", doc.Blockers)
	}
}

// TestOldDatesAndDecisions: a document with both a decision task and a blocker with not_before converts
// both: oldDecisions reads strictly, so it needs not_before gone first.
func TestOldDatesAndDecisions(t *testing.T) {
	in := []byte(`{"tasks": [{"id": "t1", "slug": "1.1", "kind": "decision", "title": "Which?", "status": "todo"}],
		"blockers": [{"id": "b1", "kind": "external", "title": "Vendor", "not_before": null}]}`)
	var doc struct {
		Tasks    []map[string]any
		Blockers []map[string]any
	}
	if err := json.Unmarshal(RenameOldFields(in), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Tasks) != 0 {
		t.Errorf("tasks %v; want the decision converted", doc.Tasks)
	}
	kinds := []any{}
	for _, b := range doc.Blockers {
		if _, ok := b["not_before"]; ok {
			t.Errorf("blocker %v keeps not_before", b)
		}
		kinds = append(kinds, b["kind"])
	}
	if len(doc.Blockers) != 2 {
		t.Errorf("blockers %v; want the external one and the question", kinds)
	}
}

// TestPlanStatusClosedWorked: a paused plan is neither closed nor worked, and
// the status a document from a file leaves unset ("") counts as worked.
func TestPlanStatusClosedWorked(t *testing.T) {
	for s, want := range map[PlanStatus][2]bool{
		"": {false, true}, PlanActive: {false, true}, PlanPaused: {false, false},
		PlanCompleted: {true, false}, PlanArchived: {true, false},
	} {
		if got := [2]bool{s.Closed(), s.Worked()}; got != want {
			t.Errorf("%q: Closed, Worked = %v, want %v", s, got, want)
		}
	}
	if !PlanPaused.Valid() {
		t.Error("paused isn't a valid plan status")
	}
}

// Every priority is valid and ranks by its place; one that isn't valid comes last.
func TestPriority(t *testing.T) {
	for i, p := range Priorities {
		if !p.Valid() || p.Rank() != i {
			t.Errorf("%s: valid %v, rank %d; want true, %d", p, p.Valid(), p.Rank(), i)
		}
	}
	if p := Priority("urgent"); p.Valid() || p.Rank() != len(Priorities) || p.Label() != "Urgent" {
		t.Errorf("urgent: valid %v, rank %d, label %s", p.Valid(), p.Rank(), p.Label())
	}
	if got := Priority("").Label(); got != "" {
		t.Errorf("no priority: label %q", got)
	}
}
