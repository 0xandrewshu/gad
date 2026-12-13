package mdplan

import (
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestCheckQuestion has each rule with a made-up question that breaks it, and ones that it has to leave alone.
func TestCheckQuestion(t *testing.T) {
	doc := plan.Document{
		Plan: plan.Plan{ID: "p", Slug: "demo"},
		Tasks: []plan.Task{
			{ID: "t1", Slug: "1.1", Title: "Draw the page", Status: plan.StatusTodo},
			{ID: "t2", Slug: "1.2", Title: "Build the page", Status: plan.StatusTodo},
		},
		Blockers:  []plan.Blocker{{ID: "b7", Slug: "B7", Title: "Which colour?", Kind: plan.BlockerQuestion}},
		Artifacts: []plan.Artifact{{ID: "a", Slug: "mock-1", Title: "The page", Kind: plan.ArtifactMock, Target: "https://example.com/m", TaskIDs: []string{"t1"}}},
		Waits:     []plan.Wait{{ID: "w", BlockerID: "waiting", BlockingTaskID: "t2"}},
	}
	const good = "The cache is slow.\n\n- A: Keep it. Cost: time.\n- B: Drop it. Cost: work.\n\nRecommendation: A, because it's small."
	const approval = "The page is drawn.\n\n- Approve: an agent builds it.\n- Request changes: say what."
	for _, c := range []struct {
		name, body, files string
		action            bool
		id                string
		refuse, warn      string // what one line has; "" for none
	}{
		{name: "a good question", body: good},
		{name: "no blank line before the recommendation", body: "Why.\n\n- A: Keep it.\n- B: Drop it.\nRecommendation: A.\nCan it be undone: Yes."},
		{name: "an example with the same options", body: "Why.\n\n- A: Keep it.\n- B: Drop it.\n\nExample: you open it.\n\n- A: it's slow\n- B: it's gone\n\nRecommendation: A."},
		{name: "bullets in the background, apart", body: "Two things:\n\n- one\n- two\n\nThe options:\n\n- A: Keep it.\n- B: Drop it.\n\nRecommendation: A."},
		{name: "one numbered question", body: "1. Is it slow?\n2. It's old.\n\nSo:\n\n- A: Keep it.\n- B: Drop it.\n\nRecommendation: A."},

		{name: "no body", body: " \n", refuse: "has no body"},
		{name: "one option", body: "Why.\n\n- A: Keep it.\n\nRecommendation: A.", refuse: "has only one option"},
		{name: "an option twice", body: "Why.\n\n- Yes: Today.\n- Yes: Tomorrow.", refuse: `two options called "Yes"`},
		{name: "numbered options", body: "Why.\n\n1. Keep it\n2. Drop it\n\nRecommendation: 1.", refuse: "has no options that gad can read"},
		{name: "options as lines", body: "Why.\n\nA: Keep it.\nB: Drop it.", refuse: "has no options that gad can read"},
		{name: "options as paragraphs", body: "Why.\n\n**A.** Keep it.\n\n**B.** Drop it.", refuse: "has no options that gad can read"},
		{name: "no recommendation", body: "Why.\n\n- A: Keep it.\n- B: Drop it.", refuse: "has options and no recommendation"},
		{name: "joined lists", body: "Two things:\n\n- one\n- two\n\n- A: Keep it.\n- B: Drop it.\n\nRecommendation: A.", refuse: "in one list with the bullets above"},
		{name: "a letter skipped", body: "Why.\n\n- A: Keep it.\n- C: Drop it.\n\nRecommendation: A.", refuse: "letters skip one"},
		{name: "letters and words", body: "Why.\n\n- A: Keep it.\n- B: Drop it.\n- Request changes: say what.\n\nRecommendation: A.", refuse: "mixes lettered options"},
		{name: "letters start again", body: "Why.\n\n- A: Keep it.\n- B: Drop it.\n\n- A: Red.\n- B: Blue.\n\nRecommendation: A.", refuse: "start again at A"},
		{name: "two lists of options", body: "Keep it?\n\n- A: Keep it.\n- B: Drop it.\n\nWhich colour?\n\n- A: Red.\n- B: Blue.\n\nRecommendation: A and A.", refuse: "a second list of options"},
		{name: "numbered questions", body: "1. Keep it?\n2. In which colour?\n\nThen:\n\n- A: Yes, red.\n- B: No.\n\nRecommendation: A.", refuse: "asks 2 numbered questions"},

		{name: "an approval of nothing", body: approval, refuse: "links nothing to look at"},
		{name: "an approval of words", body: approval, files: "the report that's attached", refuse: "links nothing to look at"},
		{name: "an approval of a task with no artifact", body: approval, files: "the mockup of Task 1.2", refuse: "links nothing to look at"},
		{name: "an approval of what isn't made yet", body: approval, id: "waiting", warn: "once it's made"},
		{name: "an approval of the plan", body: approval, files: "this plan"},
		{name: "an approval of a file", body: approval, files: "- [x](notes/x.md)"},
		{name: "an approval of a path", body: "See `docs/page.md`.\n\n- Approve: go.\n- Request changes: say what."},
		{name: "an approval of an artifact", body: approval, files: "Mock 1"},
		{name: "an approval of a task's artifact", body: approval, files: "the mockup of Task 1.1"},
		{name: "an approval of a web page", body: approval, files: "https://example.com"},

		{name: "no options", body: "What should the release be called?", warn: "has no options, so the user has to write"},
		{name: "no background", body: "- A: Keep it.\n- B: Drop it.\n\nRecommendation: A.", warn: "no background"},
		{name: "options only in the example", body: "Why.\n\nExample: you open it.\n\n- A: it's slow\n- B: it's gone\n\nRecommendation: A.", warn: "only under Example"},
		{name: "long", body: strings.Repeat("It is slow. ", 200) + "\n\n" + good, warn: "characters long"},
		{name: "a number alone", body: "Task 1.2 waits.\n\n" + good, warn: `names Task 1.2 by number alone, which the user doesn't know by heart: write "Task 1.2 (Build the page)"`},
		{name: "two numbers alone", body: "Task 9.9 waits, as B7 said.\n\n" + good, warn: `names Task 9.9, B7 by number alone, which the user doesn't know by heart: write "Task 9.9 (<its name>)"`},
		{name: "numbers with names", body: "Task 1.2 (build the page) waits, and so does the drawing (Task 1.1, with B7). Task 1.2 is next. It needs Go 1.25 and `B9`.\n\n" + good + "\n\nSee also: Task 9.9"},

		{name: "an action", action: true, body: "Only you can. \n\n1. Open it.\n2. Say that it's done."},
		{name: "an action with a command", action: true, body: "Only you can. Run:\n\n```sh\nmake it\n```"},
		{name: "an action in a line", action: true, body: "Only you can.\nSteps: open it, then say so."},
		{name: "an action with no body", action: true, refuse: "has no steps"},
		{name: "an action in prose", action: true, body: "Only you merge. Merge it.", warn: "has no list of steps"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := plan.Blocker{ID: "b", Slug: "B1", Title: "Keep it?", Kind: plan.BlockerQuestion, Body: &c.body}
			if c.id != "" {
				b.ID = c.id
			}
			if c.action {
				b.Kind = plan.BlockerAction
			}
			if c.files != "" {
				b.RelevantFiles = &c.files
			}
			got := CheckQuestion(doc, b)
			for _, x := range []struct {
				what, want string
				got        []string
			}{{"refused", c.refuse, got.Refuse}, {"warned", c.warn, got.Warn}} {
				if s := strings.Join(x.got, "; "); (x.want == "") != (s == "") || !strings.Contains(s, x.want) || len(x.got) > 1 {
					t.Errorf("%s %q, want %q", x.what, x.got, x.want)
				}
			}
		})
	}
	// Only one that the user can still answer is checked.
	done, answer := "2026-12-12T00:00:00Z", "A"
	for _, b := range []plan.Blocker{{Kind: plan.BlockerTask}, {Kind: plan.BlockerQuestion, ResolvedAt: &done}, {Kind: plan.BlockerQuestion, Outcome: &answer}} {
		if got := CheckQuestion(plan.Document{}, b).All(); len(got) != 0 {
			t.Errorf("%+v: %q", b, got)
		}
	}
}

// TestRecommendationAfterTheOptions: with no blank line before it, it's still the recommendation, and what follows
// keeps its order.
func TestRecommendationAfterTheOptions(t *testing.T) {
	q := parseQuestion("Why.\n\n- A: Keep it. Cost: time.\n- B: Drop it. Cost: work.\nRecommendation: B, it's old.\nCan it be undone: Yes.\n\nIt takes a day.", nil)
	var cost, undo []string
	for _, n := range q.options[1].cost {
		cost = append(cost, plainOf(q, n))
	}
	for _, n := range q.undo {
		undo = append(undo, plainOf(q, n))
	}
	if q.recommended != "B" || strings.Join(cost, "|") != "work." || strings.Join(undo, "|") != "Yes.|It takes a day." {
		t.Errorf("recommended %q, cost %q, undo %q", q.recommended, cost, undo)
	}
}
