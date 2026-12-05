package mdplan

import (
	"bytes"
	"strings"
	"testing"

	"gad/internal/plan"
)

const oldDecisions = `# Demo

Do it.

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------------|
|| **Phase 1: First** ||||
| 1.1 | **Decision:** Which one? | ⬜ TODO | High | |
| 1.2 | **Decision:** Pick a color | ✅ Completed | High | B: Red |
| 1.3 | **Decision:** Merge it | 🚫 Blocked | High | |
| 1.4 | **Decision:** Or that? | ⏩ Skipped | High | not needed |
| 1.5 | **Decision:** Really? | ⬜ TODO | High | Clarify: what? |
| 1.6 | Build it | 🚫 Blocked | Medium | |

## Task Breakdown

### Task 1.1 — Which one?

**Design**: Why.

- A: This.
- B: That.

Recommendation: A.

**Relevant files**: ` + "`a.go`" + `

### Task 1.2 — Pick a color

**Design**: Why.

- A: Blue.
- B: Red.

## Artifacts

| Artifact | Title | Tasks |
|----------|-------|-------|
| [Mock 1](https://example.com/x) | Mock | 1.1, 1.6 <!-- gad:artifact:00000000-0000-7000-8000-0000000000a1 --> |

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|
| 1.6 | 1.1 | task | | open |
| 1.6 | 1.2 | task | | satisfied |
| 1.3 | 1.6 | task | | open |

## Links

| From | Kind | To | Note |
|------|------|----|------|
`

// TestOldDecisions: a file from before questions were blockers reads as one from after, and so does its JSON.
func TestOldDecisions(t *testing.T) {
	doc, _, err := Parse([]byte(oldDecisions), "demo", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(doc.Tasks) != 1 || doc.Tasks[0].Slug != "1.6" {
		t.Errorf("tasks %+v", doc.Tasks)
	}
	var got []string
	byID := map[string]string{doc.Tasks[0].ID: "1.6"}
	for _, b := range doc.Blockers {
		byID[b.ID] = b.Slug
		s := b.Slug + " " + string(b.Kind) + " " + deref(b.Outcome)
		if b.ResolvedAt != nil {
			s += " resolved"
		}
		got = append(got, s)
	}
	for _, w := range doc.Waits {
		got = append(got, byID[w.Waiting()]+" waits on "+byID[w.On()])
	}
	want := "1.1 user_question \n1.2 user_question B: Red resolved\n1.3 user_action \n1.4 user_question Dropped: not needed resolved\n1.5 user_question Clarify: what?\n" +
		"1.6 waits on 1.1\n1.6 waits on 1.2\n1.3 waits on 1.6"
	if s := strings.Join(got, "\n"); s != want {
		t.Errorf("got\n%s\nwant\n%s", s, want)
	}
	if q := doc.Blockers[0]; deref(q.Body) != "Why.\n\n- A: This.\n- B: That.\n\nRecommendation: A." || deref(q.RelevantFiles) != "`a.go`\n- [Mock](https://example.com/x)" {
		t.Errorf("1.1: %q, %q", deref(q.Body), deref(q.RelevantFiles))
	}
	if a := doc.Artifacts[0].TaskIDs; len(a) != 1 || a[0] != doc.Tasks[0].ID {
		t.Errorf("the artifact's tasks: %v", a)
	}

	out := Render(doc)
	if strings.Contains(string(out), "Decision:") || !strings.Contains(string(out), "**State**: open: Clarify: what?") {
		t.Errorf("rendered:\n%s", out)
	}
	again, _, err := Parse(out, "demo", func() string { t.Fatal("a new ID"); return "" })
	if err != nil {
		t.Fatal(err)
	}
	if r := Render(again); !bytes.Equal(r, out) {
		t.Errorf("read back as\n%s", r)
	}
}

// TestOpenState: what an open question's State can say after "open".
func TestOpenState(t *testing.T) {
	md := string(Render(func() plan.Document {
		doc, _, err := Parse([]byte(oldDecisions), "demo", plan.NewID)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}()))
	_, _, err := Parse([]byte(strings.Replace(md, "open: Clarify: what?", "open: maybe", 1)), "demo", plan.NewID)
	if err == nil || !strings.Contains(err.Error(), "only when it was sent back") {
		t.Errorf("err = %v", err)
	}
}
