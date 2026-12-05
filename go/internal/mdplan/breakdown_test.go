package mdplan

import (
	"strings"
	"testing"

	"gad/internal/plan"
)

// breakdownPlan is a plan with three tasks and the given Task Breakdown section body.
func breakdownPlan(entries string) string {
	return `# Breakdown test

Do it.

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------------|
|| **Phase 1: One** ||||
| 1.1 | First | ⬜ TODO | High | |
| 1.2 | Second | ⬜ TODO | Medium | |
| 1.3 | Third | ⬜ TODO | Low | |

## Task Breakdown

` + entries + `
`
}

func fieldsOf(d plan.Document, slug string) [4]*string {
	for _, t := range d.Tasks {
		if t.Slug == slug {
			f := t.Fields()
			return [4]*string{f[0], f[1], f[2], f[3]}
		}
	}
	return [4]*string{}
}

func breakdownNote(d plan.Document, title string) (plan.Note, bool) {
	for _, n := range d.Notes {
		if n.Kind == plan.NoteBreakdown && strings.HasPrefix(n.Title, title) {
			return n, true
		}
	}
	return plan.Note{}, false
}

func val(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// Each shape lands as expected: some split, everything else stays verbatim.
func TestBreakdownSplitShapes(t *testing.T) {
	clean := "**Design**: Do it.\n**Relevant files**: `a.go`.\n**Unknowns / blockers**: None.\n**Verification**: go test."
	for _, tc := range []struct {
		name, entry string
		want        [4]string // "" = expect the entry kept verbatim
	}{
		{"S1 all four", "### Task 1.1 — First\n\n" + clean, [4]string{"Do it.", "`a.go`.", "None.", "go test."}},
		{"S1 new label", "### Task 1.1 — First\n\n**Unknowns / risks**: Maybe.\n**Verification**: Run it.", [4]string{"<nil>", "<nil>", "Maybe.", "Run it."}},
		{"S2 one field", "### Task 1.1\n\n**Verification**: Run it.", [4]string{"<nil>", "<nil>", "<nil>", "Run it."}},
		{
			"value on the next line, with blank lines and code", "### Task 1.1 — First\n\n**Design**:\n- one\n- two\n\n```go\n**Not**: a label\n```\n\nMore.\n**Verification**: Run it.",
			[4]string{"- one\n- two\n\n```go\n**Not**: a label\n```\n\nMore.", "<nil>", "<nil>", "Run it."},
		},
		{"S3 other label", "### Task 1.1 — First\n\n**Design**: Do it.\n**Build spec**: x.\n**Verification**: Run it.", [4]string{}},
		{"S3 colon inside the bold", "### Task 1.1 — First\n\n**Design**: Do it.\n**Decision (2026-11-17):** a.\n**Verification**: Run it.", [4]string{}},
		{"S4 text first", "### Task 1.1 — First\n\n**Rescoped onto #9.** Moved.\n\n" + clean, [4]string{}},
		{"S5 no labels", "### Task 1.1 — First\n\n⏩ Skipped: replaced.", [4]string{}},
		{"S6 words before the colon", "### Task 1.1 — First\n\n**Design** (narrowed 2026-11-05): Do it.\n**Verification**: Run it.", [4]string{}},
		{"S7 several tasks", "### Tasks 1.1–1.2 — Both\n\n" + clean, [4]string{}},
		{"slash heading", "### Task 1.1 / 1.2 — Both\n\n" + clean, [4]string{}},
		{"repeated field", "### Task 1.1\n\n**Design**: a.\n**Design**: b.", [4]string{}},
		{"out of order", "### Task 1.1\n\n**Verification**: a.\n**Design**: b.", [4]string{"b.", "<nil>", "<nil>", "a."}},
		{"empty value", "### Task 1.1\n\n**Design**:\n**Verification**: a.", [4]string{"<nil>", "<nil>", "<nil>", "a."}},
		{"only empty values", "### Task 1.1\n\n**Design**:\n**Verification**:", [4]string{}},
		{"h4 inside", "### Task 1.1\n\n**Design**: a.\n\n#### More\n\n**Verification**: b.", [4]string{}},
		{"code only", "### Task 1.1\n\n```go\nrun()\n```", [4]string{}},
		{"code before the first label", "### Task 1.1\n\n```go\nrun()\n```\n**Design**: a.", [4]string{}},
		{
			"a ~~~ line inside a ``` fence", "### Task 1.1\n\n**Design**:\n```text\n~~~\n**Verification**: example\n```\n**Verification**: real",
			[4]string{"```text\n~~~\n**Verification**: example\n```", "<nil>", "<nil>", "real"},
		},
		{"two entries for one task", "### Task 1.1 — First\n\n" + clean + "\n\n### Task 1.1 — Again\n\n" + clean, [4]string{}},
	} {
		d, _ := parse(t, breakdownPlan(tc.entry))
		got := fieldsOf(d, "1.1")
		n, ok := breakdownNote(d, "Task")
		if !ok {
			t.Errorf("%s: no Breakdown note", tc.name)
			continue
		}
		if tc.want == [4]string{} {
			if got != [4]*string{} {
				t.Errorf("%s: split, want verbatim; fields %q %q %q %q", tc.name, val(got[0]), val(got[1]), val(got[2]), val(got[3]))
			}
			if strings.TrimSpace(n.Body) == "" {
				t.Errorf("%s: note body empty, want the entry verbatim", tc.name)
			}
			continue
		}
		for i, w := range tc.want {
			if val(got[i]) != w {
				t.Errorf("%s: %s = %q, want %q", tc.name, plan.FieldNames[i], val(got[i]), w)
			}
		}
		if n.Body != "" {
			t.Errorf("%s: note body %q, want empty", tc.name, n.Body)
		}
	}
}

// renderFields: the fixed order and labels, nil fields left out, a value that starts with a
// block on the next line, and a blank line only after a value that ends in a block.
func TestRenderFields(t *testing.T) {
	tk := plan.Task{
		Design:       str("Do it:\n\n- one\n- two"),
		Unknowns:     str("None."),
		Verification: str("- `go test`\n- `make check`"),
	}
	want := "**Design**: Do it:\n\n- one\n- two\n\n" +
		"**Unknowns / risks**: None.\n" +
		"**Verification**:\n- `go test`\n- `make check`"
	if got := renderFields(tk); got != want {
		t.Errorf("renderFields:\n%s\nwant:\n%s", got, want)
	}
	if got := renderFields(plan.Task{}); got != "" {
		t.Errorf("no fields: %q", got)
	}
}

// A split entry renders from its task's fields, under its stored heading, and the rendered plan
// parses back to the same document: same fields, same note, nothing else.
func TestBreakdownRenderRoundTrip(t *testing.T) {
	src := breakdownPlan("### Task 1.2 — Short name\n\n" +
		"**Design**:\n- one\n- two\n**Relevant files**: `a.go`\n**Unknowns / blockers**: None.\n**Verification**: Run it.\n\n" +
		"### Task 1.3 — Kept\n\n**Build spec**: verbatim.")
	d, _ := parse(t, src)
	md := string(Render(d))
	for _, s := range []string{
		"### Task 1.2 — Short name <!-- gad:",
		"-->\n\n**Design**:\n- one\n- two\n\n**Relevant files**: `a.go`\n**Unknowns / risks**: None.\n**Verification**: Run it.\n",
		"**Build spec**: verbatim.",
	} {
		if !strings.Contains(md, s) {
			t.Errorf("render has no %q:\n%s", s, md)
		}
	}
	back, _, err := Parse([]byte(md), "test", plan.SeqIDs())
	if err != nil {
		t.Fatal(err)
	}
	if a, b := fieldsOf(d, "1.2"), fieldsOf(back, "1.2"); val(a[0]) != val(b[0]) || val(a[1]) != val(b[1]) ||
		val(a[2]) != val(b[2]) || val(a[3]) != val(b[3]) {
		t.Errorf("fields after a round trip differ: %q vs %q", val(a[0]), val(b[0]))
	}
	if string(Render(back)) != md {
		t.Errorf("render isn't stable:\n%s\nvs\n%s", Render(back), md)
	}
}

func str(s string) *string { return &s }

// A document whose task has fields but no Breakdown note (it never went through the store)
// renders a heading for it, without an ID, in task order; converting that back gives the fields.
func TestRenderFieldsWithoutNote(t *testing.T) {
	d, _ := parse(t, breakdownPlan("### Task 1.3 — Third\n\n**Verification**: Three."))
	for i := range d.Tasks {
		if d.Tasks[i].Slug == "1.2" {
			d.Tasks[i].Design = str("Two.")
		}
	}
	md := string(Render(d))
	i, j := strings.Index(md, "### Task 1.2 — Second\n\n**Design**: Two."), strings.Index(md, "### Task 1.3 — Third")
	if i < 0 || j < i {
		t.Fatalf("no heading for 1.2 before 1.3:\n%s", md)
	}
	// Random IDs: the markdown already holds the sequential ones the first parse made.
	back, _, err := Parse([]byte(md), "test", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	if got := fieldsOf(back, "1.2"); val(got[0]) != "Two." {
		t.Errorf("1.2 design after convert: %q", val(got[0]))
	}
	if _, ok := breakdownNote(back, "Task 1.2"); !ok {
		t.Error("convert didn't make a note for 1.2's heading")
	}
}

// TestCheckField checks that CheckField accepts exactly the values that read back from the
// markdown renderFields writes.
func TestCheckField(t *testing.T) {
	for _, c := range []struct{ name, value, want string }{
		{"paragraphs and a list", "Why.\n\n- A: one\n- B: two\n\nRecommendation: A", ""},
		{"label on the first line", "**Background:** why\n\nmore", ""},
		{"bold text that isn't a label", "Why.\n\n**Important** for A", ""},
		{"bold label in a list", "Why.\n- **Options:** A", ""},
		{"label and heading in a code block", "Why.\n\n```md\n**Options:**\n# Title\n```", ""},
		{"code block first", "```sh\n# comment\n```", ""},
		{"unknown label", "Why.\n\n**Options:**\n- A", "line 3 starts with a bold label"},
		{"unknown label, colon outside", "Why.\n**Options**: A", "line 2 starts with a bold label"},
		{"another field's label", "Why.\n**Verification**: run it", "line 2 starts with a bold label"},
		{"heading", "Why.\n\n#### Options", "line 3 is a heading"},
		{"open code block", "Why.\n```\ncode", "opened on line 2 is never closed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := CheckField(c.value)
			if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("CheckField: %v, want %q", err, c.want)
			}
			design, verification := c.value, "go test"
			got, why := splitFields(renderFields(plan.Task{Design: &design, Verification: &verification}))
			back := why == "" && got[0] != nil && *got[0] == design && got[3] != nil && *got[3] == verification
			if back != (err == nil) {
				t.Errorf("reads back: %v, but CheckField says %v", back, err)
			}
		})
	}
}

// TestKeptEntryWarns: an entry that looks like fields and is kept as text says so, with the reason. Others are quiet.
func TestKeptEntryWarns(t *testing.T) {
	for entry, want := range map[string]string{
		"**Verification**: a.\n**Design**: b.":                     "",
		"Skipped: replaced by the new one.":                        "",
		"**Design**: a.\n**Build spec**: b.\n**Verification**: c.": `"**Build spec**: b." starts something`,
		"Moved.\n\n**Design**: a.":                                 "text before the first label",
		"**Design**: a.\n**Design**: b.":                           "**Design** twice",
		"**Design**: a.\n\n### Task 1.1 — Again\n\nMore.":          "several entries",
	} {
		_, warnings := parse(t, breakdownPlan("### Task 1.1 — First\n\n"+entry))
		var got []string
		for _, w := range warnings {
			if strings.Contains(w.Message, "Task Breakdown entry") {
				got = append(got, w.Message)
			}
		}
		if (want == "") != (len(got) == 0) || want != "" && (len(got) != 1 || !strings.Contains(got[0], "task 1.1: ") || !strings.Contains(got[0], want)) {
			t.Errorf("%q: warnings %q, want %q", entry, got, want)
		}
	}
}
