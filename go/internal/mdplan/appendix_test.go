package mdplan

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

const appendixPlan = `# Links test

Do it.

- **Created**: 2026-11-30
- **Origin**: plan-a
- **Related Plans**: PR #12 (the API change)

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------------|
|| **Phase 1: One** ||||
| 1.1 | First | ✅ Completed | High | |
| 1.2 | Second | 🚫 Blocked | High | Waits on 1.1, plan-b:2.1; check the logs |
| 1.3 | Third | ⬜ TODO | Medium | 3 blockers |
| 1.4 | Fourth | ⏩ Skipped | Low | Moved to plan-b:3.2 |

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|
| 1.2 | 1.1 | task | | satisfied |
| 1.2 | plan-b:2.1 | task | | open |
| 1.3 | user | user | approve the schema | open |
| 1.3 | — | external | Not before 2099-12-04 | open |
| 1.3 | — | external | vendor quota | open |
| 1.3 | 1.2 | task | | resolved 2026-11-29: done by hand |

## Links

| From | Kind | To | Note |
|------|------|----|------|
| plan | origin | plan-a | |
| plan | related | PR #12 | the API change |
| 1.4 | replaced_by | plan-b:3.2 | moved |
| 1.3 | related | 1.1 | |
`

func TestAppendicesParse(t *testing.T) {
	d, w := parse(t, appendixPlan)
	if len(w) != 0 {
		t.Errorf("warnings: %v", w)
	}
	if len(d.Blockers) != 6 || len(d.Links) != 4 {
		t.Fatalf("got %d blockers, %d links", len(d.Blockers), len(d.Links))
	}
	slugOf := map[string]string{}
	for _, tk := range d.Tasks {
		slugOf[tk.ID] = tk.Slug
	}
	// What waits on the user comes after the rows of the table, whatever its place there was.
	b := []plan.Blocker{d.Blockers[0], d.Blockers[1], d.Blockers[5], d.Blockers[2], d.Blockers[3], d.Blockers[4]}
	if b[0].Slug != "task_1.2_1.1" || slugOf[string(b[0].TaskID)] != "1.2" || slugOf[string(b[0].BlockingTaskID)] != "1.1" {
		t.Errorf("blocker 1: %+v", b[0])
	}
	if b[1].BlockingTaskID != "" || deref(b[1].BlockingTaskRef) != "plan-b:2.1" {
		t.Errorf("blocker 2 (another plan): %+v", b[1])
	}
	if b[2].Kind != plan.BlockerAction || b[2].Title != "approve the schema" || b[2].TaskID != "" || len(d.Waits) != 1 || slugOf[string(d.Waits[0].TaskID)] != "1.3" || d.Waits[0].On() != b[2].ID {
		t.Errorf("blocker 3 (user): %+v", b[2])
	}
	if b[3].Kind != plan.BlockerExternal || b[3].Title != "Not before 2099-12-04" {
		t.Errorf("blocker 4 (a day): %+v", b[3])
	}
	if b[4].Kind != plan.BlockerExternal || b[4].Title != "vendor quota" {
		t.Errorf("blocker 5 (external): %+v", b[4])
	}
	if deref(b[5].ResolvedAt) != "2026-11-29T00:00:00Z" || deref(b[5].Outcome) != "done by hand" {
		t.Errorf("blocker 6 (resolved): %+v", b[5])
	}

	l := d.Links
	if l[0].Kind != plan.LinkOrigin || !l[0].Orphan || deref(l[0].ToRef) != "plan-a" || l[0].Slug != "origin_plan_plan-a" {
		t.Errorf("link 1: %+v", l[0])
	}
	if l[1].Title != "the API change" || deref(l[1].ToRef) != "PR #12" {
		t.Errorf("link 2: %+v", l[1])
	}
	if slugOf[string(l[2].FromTaskID)] != "1.4" || l[2].Kind != plan.LinkReplacedBy || l[2].Title != "moved" {
		t.Errorf("link 3: %+v", l[2])
	}
	if l[3].Orphan || string(l[3].ToPlanID) != d.Plan.ID || slugOf[string(l[3].ToTaskID)] != "1.1" || l[3].Slug != "related_1.3_1.1" {
		t.Errorf("link 4 (to a task here): %+v", l[3])
	}

	// The summaries in Brief comments come off; the task's own comments stay.
	for _, tk := range d.Tasks {
		want := map[string]string{"1.2": "check the logs"}[tk.Slug]
		if got := comments(tk); got != want {
			t.Errorf("task %s comments = %q, want %q", tk.Slug, got, want)
		}
	}
	// The header's Origin and Related values are slots.
	header := false
	for _, n := range d.Notes {
		if n.Kind == plan.NoteHeader {
			header = true
			if !strings.Contains(n.Body, "- **Origin**:\n- **Related Plans**:") {
				t.Errorf("header = %q", n.Body)
			}
		}
	}
	if !header {
		t.Error("no header note")
	}
}

func TestAppendicesRender(t *testing.T) {
	d, _ := parse(t, appendixPlan)
	out := string(Render(d))
	for _, want := range []string{
		"- **Origin**: plan-a\n",
		"- **Related Plans**: PR #12 (the API change)\n",
		"| Waits on 1.1, plan-b:2.1; check the logs <!-- gad:",
		"| 3 blockers <!-- gad:", // blocker-6 is resolved, so 3 of 4
		"| Moved to plan-b:3.2 <!-- gad:",
		"| 1.2 | plan-b:2.1 | task | | open <!-- gad:",
		"| 1.3 | — | external | vendor quota | open <!-- gad:",
		"| 1.3 | 1.2 | task | | resolved 2026-11-29: done by hand <!-- gad:",
		"| 1.2 | 1.1 | task | | satisfied <!-- gad:",
		"| 1.3 | related | 1.1 | <!-- gad:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q:\n%s", want, out)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(out), "|") || strings.Index(out, "## Blockers") > strings.Index(out, "## Links") {
		t.Errorf("appendices aren't last, Blockers then Links:\n%s", out)
	}
	roundTrip(t, "links-test.md", []byte(appendixPlan))
}

func TestAppendixSummaryShapes(t *testing.T) {
	d, _ := parse(t, appendixPlan)
	byslug := map[string]plan.Task{}
	for _, tk := range d.Tasks {
		byslug[tk.Slug] = tk
	}
	// Three or more in another plan: counted, naming the plans.
	ref := "plan-c:1.1"
	for i := 0; i < 2; i++ {
		d.Blockers = append(d.Blockers, plan.Blocker{TaskID: plan.NullID(byslug["1.4"].ID), Kind: plan.BlockerTask, BlockingTaskRef: &ref})
	}
	d.Blockers = append(d.Blockers, plan.Blocker{TaskID: plan.NullID(byslug["1.4"].ID), Kind: plan.BlockerExternal, Title: "ok?"})
	if got := summary(byslug["1.4"], d); got != "3 blockers, incl. plan-c; Moved to plan-b:3.2" {
		t.Errorf("summary = %q", got)
	}
	// "Waits on 2.1" isn't the start of "Waits on 2.10".
	if got := stripSummary("Waits on 2.10", "Waits on 2.1"); got != "Waits on 2.10" {
		t.Errorf("stripSummary = %q", got)
	}
	if got := stripSummary("Waits on 2.1, which is skipped", "Waits on 2.1"); got != "which is skipped" {
		t.Errorf("stripSummary kept %q", got)
	}
}

// TestWaitsInWords: a list of what a task waits on is read with "and" in it, and with words after it, which stay as the
// comment.
func TestWaitsInWords(t *testing.T) {
	const src = "# P\n\n## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|---|---|---|---|\n|| **Phase 1: One** ||||\n" +
		"| 1.1 | A | ⬜ TODO | High | |\n| 1.2 | B | ⬜ TODO | High | |\n| 1.3 | C | 🚫 Blocked | High | CELL |\n\n" +
		"## Blockers\n\n| Task | Waits on | Kind | Note | State |\n|---|---|---|---|---|\nROWS\n## Links\n\n| From | Kind | To | Note |\n|---|---|---|---|\n"
	one, both := "| 1.3 | 1.1 | task | | open |\n", "| 1.3 | 1.1 | task | | open |\n| 1.3 | 1.2 | task | | open |\n"
	for _, c := range []struct{ rows, cell, want string }{
		{both, "Waits on 1.1, 1.2", ""},
		{both, "Waits on 1.1 and 1.2", ""},
		{both, "Waits on 1.2 and 1.1; small", "small"},
		{both, "Waits on 1.1, and 1.2, only for the size; small", "only for the size; small"},
		{one, "Waits on 1.1, only for the size", "only for the size"},
		{one, "Waits on 1.1 (the size)", "(the size)"},
	} {
		for _, isNew := range []bool{false, true} {
			rows := c.rows
			if isNew {
				rows = "" // a new plan's waits are read from the comments
			}
			md := []byte(strings.NewReplacer("CELL", c.cell, "ROWS\n", rows).Replace(src))
			d, w, err := Parse(md, "p", plan.SeqIDs())
			if isNew {
				d, w, err = ParseNew(md, "p", plan.SeqIDs())
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := comments(d.Tasks[2]); got != c.want || len(d.Blockers) != strings.Count(c.rows, "\n") || hasWarning(w, "task 1.3") {
				t.Errorf("%q (new: %v): comments %q, want %q; %d blockers; %v", c.cell, isNew, got, c.want, len(d.Blockers), w)
			}
		}
	}
	// A list that names more than the table isn't a list with words after it.
	d, w, err := Parse([]byte(strings.NewReplacer("CELL", "Waits on 1.1, 1.2", "ROWS\n", one).Replace(src)), "p", plan.SeqIDs())
	if err != nil || comments(d.Tasks[2]) != "" || !hasWarning(w, `dropped "Waits on 1.1, 1.2"`) {
		t.Errorf("a longer list: %v, %q, %v", err, comments(d.Tasks[2]), w)
	}
}

func TestStaleSummaryDropped(t *testing.T) {
	src := strings.Replace(appendixPlan, "| 1.4 | Fourth | ⏩ Skipped | Low | Moved to plan-b:3.2 |",
		"| 1.4 | Fourth | ⏩ Skipped | Low | Waits on 1.9; 2 blockers; Moved to plan-b:3.2; Waits on the vendor |", 1)
	d, w := parse(t, src)
	for _, tk := range d.Tasks {
		if tk.Slug == "1.4" && comments(tk) != "Waits on the vendor" {
			t.Errorf("comments = %q", comments(tk))
		}
	}
	if !hasWarning(w, `dropped "Waits on 1.9"`) || !hasWarning(w, `dropped "2 blockers"`) {
		t.Errorf("warnings: %v", w)
	}
	if hasWarning(w, `dropped "Moved to plan-b:3.2"`) {
		t.Errorf("warned about a current summary part: %v", w)
	}
	if !hasWarning(w, `"Waits on the vendor", which isn't read`) {
		t.Errorf("no warning for free text: %v", w)
	}
}

// With three or more blockers the summary is a count, but the template has agents list them
// ("Waits on 2.1, user: …"). A list naming exactly the open blockers, in any order, is the summary
// said in full: taken off without a warning, and rendered back as the count. A list that
// differs is kept and flagged.
func TestListedBlockersTaken(t *testing.T) {
	const row = "| 1.3 | Third | ⬜ TODO | Medium | 3 blockers |"
	for _, tc := range []struct{ cell, want string }{
		{"Waits on vendor quota, user: approve the schema, Not before 2099-12-04", ""},
		{"3 blockers; Waits on user: approve the schema, Not before 2099-12-04, vendor quota; check it", "check it"},
	} {
		src := strings.Replace(appendixPlan, row, "| 1.3 | Third | ⬜ TODO | Medium | "+tc.cell+" |", 1)
		d, w := parse(t, src)
		for _, tk := range d.Tasks {
			if tk.Slug == "1.3" && comments(tk) != tc.want {
				t.Errorf("%q: comments = %q, want %q", tc.cell, comments(tk), tc.want)
			}
		}
		if hasWarning(w, "task 1.3") {
			t.Errorf("%q: warned: %v", tc.cell, w)
		}
		md := string(Render(d))
		want := "| Medium | 3 blockers <!--"
		if tc.want != "" {
			want = "| Medium | 3 blockers; " + tc.want + " <!--"
		}
		if !strings.Contains(md, want) {
			t.Errorf("%q: render has no %q:\n%s", tc.cell, want, md)
		}
	}
	// One blocker short: not the summary, so it's kept and flagged.
	src := strings.Replace(appendixPlan, row, "| 1.3 | Third | ⬜ TODO | Medium | Waits on user: approve the schema, 2099-12-04 |", 1)
	d, w := parse(t, src)
	for _, tk := range d.Tasks {
		if tk.Slug == "1.3" && comments(tk) != "Waits on user: approve the schema, 2099-12-04" {
			t.Errorf("short list: comments = %q", comments(tk))
		}
	}
	if !hasWarning(w, "which isn't read") {
		t.Errorf("short list: no warning: %v", w)
	}
}

// A header value that isn't what ## Links renders is dropped, with a warning naming its line.
func TestStaleHeaderDropped(t *testing.T) {
	_, w := parse(t, appendixPlan)
	if hasWarning(w, "after **") {
		t.Errorf("warned about current header values: %v", w)
	}
	src := strings.Replace(appendixPlan, "- **Origin**: plan-a", "- **Origin**: plans/plan-z.md", 1)
	d, w := parse(t, src)
	if !hasWarning(w, `dropped "plans/plan-z.md" after **Origin**`) {
		t.Errorf("warnings: %v", w)
	}
	for _, l := range w {
		if strings.Contains(l.Message, "after **Origin**") && l.Line != 6 {
			t.Errorf("line %d, want 6", l.Line)
		}
	}
	if len(d.Links) == 0 || deref(d.Links[0].ToRef) != "plan-a" {
		t.Errorf("links changed: %+v", d.Links)
	}
}

func TestAppendixRowErrors(t *testing.T) {
	for _, tc := range []struct{ row, want string }{
		{"| 9.9 | 1.1 | task | | open |", `Task "9.9" is not a task`},
		{"| 1.2 | 1.9 | task | | open |", `Waits on "1.9" is not a task`},
		{"| 1.2 | someone | task | | open |", "a task blocker waits on a task number"},
		{"| 1.2 | user | user | | open |", "a user blocker needs a Note"},
		{"| 1.2 | 2026-12-04 | date | | open |", `unknown Kind "date"`},
		{"| 1.2 | x | external | v | open |", "an external blocker's Waits on is —"},
		{"| 1.2 | 1.1 | soon | | open |", `unknown Kind "soon"`},
		{"| 1.2 | 1.1 | task | | done |", `State "done"`},
		{"| 1.2 | 1.1 | task | open |", "row has 4 cells, want 5"},
	} {
		src := strings.Replace(appendixPlan, "| 1.2 | 1.1 | task | | satisfied |", tc.row, 1)
		pe := parseErr(t, src)
		if !strings.Contains(pe.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.row, pe, tc.want)
		}
	}
	for _, tc := range []struct{ row, want string }{
		{"| 9.9 | related | 1.1 | |", `From "9.9"`},
		{"| plan | depends | 1.1 | |", `unknown Kind "depends"`},
		{"| plan | related | 1.9 | |", `To "1.9" is not a task`},
	} {
		src := strings.Replace(appendixPlan, "| 1.3 | related | 1.1 | |", tc.row, 1)
		pe := parseErr(t, src)
		if !strings.Contains(pe.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.row, pe, tc.want)
		}
	}
	// Rows split across two tables: the second would be lost, so it's refused.
	src2 := appendixPlan + "\n| From | Kind | To | Note |\n|------|------|----|------|\n| plan | related | PR #1 | |\n"
	if pe := parseErr(t, src2); !strings.Contains(pe.Error(), "a second table in the ## Links section") {
		t.Errorf("second table: %v", pe)
	}
	src := strings.Replace(appendixPlan, "| Task | Waits on | Kind | Note | State |", "| Task | On | Kind | Note | State |", 1)
	if pe := parseErr(t, src); !strings.Contains(pe.Error(), "want Task | Waits on | Kind | Note | State") {
		t.Errorf("columns: %v", pe)
	}
}

func TestMissingAppendixDraft(t *testing.T) {
	src := `# Old plan

Do it.

- **Created**: 2026-11-01
- **Origin**: plans/2026-10-01-parent.md (Task 3, the rest). See the thread in Slack.
- **Related Plans**: (none)

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------------|
|| **Phase 1: One** ||||
| 1.1 | First | ✅ Completed | High | |
| 1.2 | Second | ⬜ TODO | High | Waits on 1.1 and ` + "`other-plan.md`" + ` Task 2.1; risky |
| 1.3 | Third | ⬜ TODO | Medium | Depends on Phase 1, then the user |
| 1.4 | Fourth | ⏩ Skipped | Low | Replaced by 1.3 |
| 1.5 | Fifth | ⬜ TODO | Low | Waits on the vendor |
`
	_, _, err := Parse([]byte(src), "old", plan.SeqIDs())
	var me *MissingAppendixError
	if !errors.As(err, &me) {
		t.Fatalf("want *MissingAppendixError, got %v", err)
	}
	if strings.Join(me.Missing, ",") != "Blockers,Links" {
		t.Errorf("missing = %v", me.Missing)
	}
	for _, want := range []string{
		"| 1.2 | 1.1 | task | | satisfied |",
		"| 1.2 | other-plan:2.1 | task | | open |",
		"| 1.3 | 1.1 | task | | satisfied |",
		"| 1.3 | 1.2 | task | | open |",
		"| 1.3 | user | user | the user | open |",
		"| 1.5 | — | external | the vendor | open |",
		"| plan | origin | 2026-10-01-parent | Task 3, the rest |",
		"| 1.4 | replaced_by | 1.3 | |",
	} {
		if !strings.Contains(me.Draft, want) {
			t.Errorf("draft lacks %q:\n%s", want, me.Draft)
		}
	}
	if len(me.HeaderText) != 1 || me.HeaderText[0] != "See the thread in Slack" {
		t.Errorf("header text = %q", me.HeaderText)
	}
	if !strings.Contains(me.Error(), "Move it to Project Background or Additional Notes") {
		t.Errorf("error: %v", me)
	}

	// WithDraft does what the error asks: the plan converts, and the clauses it read are gone.
	fixed, err := WithDraft([]byte(src), "old")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := Parse(fixed, "old", plan.SeqIDs())
	if err != nil {
		t.Fatalf("parse of the fixed plan: %v\n%s", err, fixed)
	}
	for _, tk := range d.Tasks {
		want := map[string]string{"1.2": "risky"}[tk.Slug]
		if got := comments(tk); got != want {
			t.Errorf("task %s comments = %q, want %q", tk.Slug, got, want)
		}
	}
	if !strings.Contains(string(fixed), "- **Origin**: 2026-10-01-parent (Task 3, the rest)\n- See the thread in Slack\n") {
		t.Errorf("header not fixed:\n%s", fixed)
	}
	if again, _ := WithDraft(fixed, "old"); string(again) != string(fixed) {
		t.Errorf("WithDraft of a plan with appendices changed it")
	}
}

// comments is a task's Brief comments, "" for none.
func comments(t plan.Task) string {
	if t.Comments == nil {
		return ""
	}
	return *t.Comments
}

// WithDraft keeps what it doesn't turn into rows: a clause whose appendix the plan already has,
// a phase with no tasks (drafted as external), an unknown "Replaced by", a Task List row copied
// into a fenced example, and the header text on both sides of a link.
func TestWithDraftKeeps(t *testing.T) {
	src := "# Old plan\n\nDo it.\n\n" +
		"- **Created**: 2026-11-01\n" +
		"- **Origin**: Ask Alice; plans/2026-10-01-parent.md; ask Bob\n" +
		"- **Related Plans**: (none)\n\n" +
		"## Task List\n\n" +
		"| # | Task | Status | Priority | Brief comments |\n" +
		"|---|------|--------|----------|----------------|\n" +
		"|| **Phase 1: One** ||||\n" +
		"| 1.1 | First | ⬜ TODO | High | Depends on Phase 9 |\n" +
		"| 1.2 | Second | ⏩ Skipped | Low | Replaced by 1.9 |\n" +
		"| 1.3 | Third | ⬜ TODO | Low | Waits on the vendor |\n\n" +
		"## Additional Notes\n\n```markdown\n| 1.3 | Third | ⬜ TODO | Low | Waits on the vendor |\n```\n"

	fixed, err := WithDraft([]byte(src), "old")
	if err != nil {
		t.Fatal(err)
	}
	s := string(fixed)
	for _, want := range []string{
		"| 1.1 | — | external | Phase 9 | open |", // drafted, so the clause can go
		"| 1.2 | Second | ⏩ Skipped | Low | Replaced by 1.9 |",
		"```markdown\n| 1.3 | Third | ⬜ TODO | Low | Waits on the vendor |\n```",
		"- Ask Alice\n- ask Bob\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("fixed plan lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "replaced_by") {
		t.Errorf("drafted a link to the unknown 1.9:\n%s", s)
	}
	if _, _, err := Parse(fixed, "old", plan.SeqIDs()); err != nil {
		t.Errorf("parse of the fixed plan: %v", err)
	}

	// The plan has ## Blockers but no ## Links: only Links is drafted, so "Waits on" stays.
	src = strings.Replace(src, "## Additional Notes", "## Blockers\n\n| Task | Waits on | Kind | Note | State |\n|------|----------|------|------|-------|\n\n## Additional Notes", 1)
	fixed, err = WithDraft([]byte(src), "old")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(fixed), "| 1.3 | Third | ⬜ TODO | Low | Waits on the vendor |\n") {
		t.Errorf("a Waits on clause was dropped with no Blockers row drafted:\n%s", fixed)
	}
}

// TestOldCrossPlanFormRefused: a task in another plan is
// plan-b:2.1 in the Blockers and Links tables; the older plan-b 2.1 is an error naming the row
// and the new form.
func TestOldCrossPlanFormRefused(t *testing.T) {
	for _, tc := range []struct{ from, to, want string }{
		{"| 1.2 | plan-b:2.1 | task |", "| 1.2 | plan-b 2.1 | task |", `## Blockers: Waits on "plan-b 2.1": write a task in another plan as plan-b:2.1`},
		{"| replaced_by | plan-b:3.2 |", "| replaced_by | plan-b 3.2 |", `## Links: To "plan-b 3.2": write a task in another plan as plan-b:3.2`},
	} {
		if !strings.Contains(appendixPlan, tc.from) {
			t.Fatalf("fixture lacks %q", tc.from)
		}
		_, _, err := Parse([]byte(strings.Replace(appendixPlan, tc.from, tc.to, 1)), "links-test", plan.SeqIDs())
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.to, err, tc.want)
		}
	}
}

// TestClearedIsResolved: a plan's file from before blockers were "resolved" reads as it did.
func TestClearedIsResolved(t *testing.T) {
	if m := resolvedRe.FindStringSubmatch("cleared 2026-12-01: yes"); m == nil || m[1] != "2026-12-01" || m[2] != "yes" {
		t.Errorf("%q", m)
	}
}

// TestNewPlanWaitsOnADay: a new plan with no appendices whose task waits on a day drafts an external
// blocker, Not before the day, since there's no date kind (migration 00014).
func TestNewPlanWaitsOnADay(t *testing.T) {
	for _, cell := range []string{"Waits on 2099-12-04", "Not before 2099-12-04"} {
		md := "# P\n\n## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|---|---|---|---|\n|| **Phase 1: One** ||||\n" +
			"| 1.1 | A | 🚫 Blocked | High | " + cell + " |\n"
		d, _, err := ParseNew([]byte(md), "p", plan.SeqIDs())
		if err != nil {
			t.Fatalf("%s: %v", cell, err)
		}
		if len(d.Blockers) != 1 || d.Blockers[0].Kind != plan.BlockerExternal || d.Blockers[0].Title != "Not before 2099-12-04" {
			t.Errorf("%s: blockers %+v", cell, d.Blockers)
		}
	}
}

// TestTagsInFencedCode: a Tags or Created line inside a code block in the header is an example, so
// parse leaves it in the note and takes no tags from it, and render puts the plan's Tags item outside the block.
func TestTagsInFencedCode(t *testing.T) {
	header := "```md\n- **Created**: 2026-12-01\n- **Tags**: example\n```"
	lines := strings.Split(header, "\n")
	out, tags := cutTags(lines)
	if tags != nil || strings.Join(out, "\n") != header {
		t.Errorf("cutTags on a fenced example: tags %q, lines %q", tags, out)
	}
	got := withPlanItems(header, plan.Plan{Tags: []string{"ui"}})
	if want := header + "\n\n- **Tags**: ui"; got != want {
		t.Errorf("withPlanItems after a fenced Created:\n%s\nwant\n%s", got, want)
	}
	outside := "- **Created**: 2026-12-01\n\n```md\n- **Tags**: example\n```"
	if out, tags := cutTags(strings.Split(outside, "\n")); !slices.Equal(tags, nil) || len(out) != 5 {
		t.Errorf("a real Created line and a fenced Tags: tags %q, lines %q", tags, out)
	}
	if got := withPlanItems(outside, plan.Plan{Tags: []string{"ui"}}); !strings.HasPrefix(got, "- **Created**: 2026-12-01\n- **Tags**: ui\n\n```") {
		t.Errorf("withPlanItems after a real Created:\n%s", got)
	}
}
