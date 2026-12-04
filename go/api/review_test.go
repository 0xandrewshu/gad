package api

import (
	"context"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

const raised = "There are two.\n\n- A: The first. It's old. Cost: slow.\n- B: The second.\n\nRecommendation: B, since it's new."

func question(title, design string, tasks ...string) map[string]any {
	return map[string]any{"title": title, "design": design, "tasks": append([]string{}, tasks...)}
}

func review(verdict string, questions ...map[string]any) map[string]any {
	return map[string]any{"verdict": verdict, "reply": "See `a.go`.", "questions": append([]map[string]any{}, questions...)}
}

// TestReviewFine: the review is under the answer, and nothing else changes.
func TestReviewFine(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.6", "A", "")
	f.answer("1.1", "B", "But keep a copy.")
	before := f.task("1.1")
	if before.Question.Submit != "review" {
		t.Fatalf("submit %q", before.Question.Submit)
	}
	f.send("1.1")
	r := f.run(0)
	for _, want := range []string{"<answer>\nB: Really drop it? But keep a copy.\n</answer>", "- Decision 1.6: Keep it? (answered: A: Keep it)", "- Decision 1.7: Keep it? (open)", "Task 1.3: Build it (todo)"} {
		if !strings.Contains(r.req.Prompt, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	tasks := len(f.doc().Tasks)
	r.reply(review("fine"))
	f.wait("")
	got := f.task("1.1")
	if got.Status != before.Status || got.CommentsHTML != before.CommentsHTML || got.Question.UpdatedAt != before.Question.UpdatedAt || got.Question.Submit != "" || len(f.doc().Tasks) != tasks {
		t.Errorf("%+v", got)
	}
	all, short := f.comments()
	if !strings.HasSuffix(short, "answer: B: Really drop it? But keep a copy.\n> review: See `a.go`.") {
		t.Errorf("comments:\n%s", short)
	}
	if c := all[len(all)-1]; *c.Verdict != "fine" || c.Actor != "agent" || *c.Session != "run-session" {
		t.Errorf("%+v", c)
	}
	// Another answer can be reviewed again, and the first review stays.
	f.answer("1.1", "A", "")
	if got := f.task("1.1").Question; got.Submit != "review" || len(got.Replies) != 2 || len(got.Replies[0].Replies) != 1 {
		t.Errorf("%+v", got)
	}
}

// TestReviewRaises: new questions come right after the reviewed one, and hold up what hasn't started.
func TestReviewRaises(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	f.run(0).reply(review("concern", question("Decision: Which\n  copy?", raised, "1.3", "1.3", "1.4"), question("And when?", raised)))
	f.wait("")

	q := f.task("1.1B")
	if q.Title != "Decision: Which copy?" || q.Kind != plan.KindDecision || q.Status != plan.StatusTodo || q.Priority != plan.PriorityHigh || len(q.Question.Options) != 2 || !slices.Equal(q.Question.Holds, []string{"1.3"}) {
		t.Errorf("%+v %+v", q, q.Question)
	}
	if c := q.Question.Replies; len(c) != 1 || c[0].Kind != plan.CommentRaised || !slices.Equal(c[0].Questions, []string{"1.1"}) {
		t.Errorf("%+v", c)
	}
	if got := f.task("1.3"); got.Status != plan.StatusBlocked {
		t.Errorf("1.3 is %s", got.Status)
	}
	if got := f.task("1.1C"); got.Title != "Decision: And when?" || len(got.Question.Holds) != 0 {
		t.Errorf("%+v", got)
	}
	got := f.task("1.1")
	if got.Status != plan.StatusCompleted || got.CommentsHTML != "B: Really drop it?" {
		t.Errorf("%+v", got)
	}
	rev := got.Question.Replies[0].Replies[0]
	if rev.Verdict != "concern" || !slices.Equal(rev.Questions, []string{"1.1B", "1.1C"}) || rev.BodyHTML != "<p>See <code>a.go</code>.</p>" {
		t.Errorf("%+v", rev)
	}
	var numbers []string
	for _, p := range pageTasks(f.page()) {
		numbers = append(numbers, p.Slug)
	}
	if s := strings.Join(numbers[:4], " "); s != "1.1 1.1B 1.1C 1.2" {
		t.Errorf("order: %s", s)
	}
	// Answering the new question frees what it held up.
	f.answer("1.1B", "B", "")
	if got := f.task("1.3"); got.Status != plan.StatusTodo {
		t.Errorf("1.3 is %s", got.Status)
	}
	if err := f.st.View(context.Background(), func(tx *store.Tx) error {
		changes, _, err := tx.Changes(context.Background(), f.docID())
		if c := changes[len(changes)-2]; c.Actor != "agent" || *c.Session != "run-session" {
			t.Errorf("the review's change: %+v", c)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// TestReviewStarted: a new question doesn't stop a task that has started, and the review says so.
func TestReviewStarted(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.edit("1.3", func(t *plan.Task) { t.Status = plan.StatusInProgress })
	f.send("1.1")
	f.run(0).reply(review("concern", question("Which?", raised, "1.3")))
	f.wait("")
	if got := f.task("1.3"); got.Status != plan.StatusInProgress || len(got.WaitsOn) != 0 {
		t.Errorf("%+v", got)
	}
	if got := f.task("1.1").Question.Replies[0].Replies[0].BodyHTML; !strings.Contains(got, "already started on Task 1.3 (Build it)") {
		t.Errorf("review %s", got)
	}
}

// TestBadReview: a review that isn't right is refused as a whole.
func TestBadReview(t *testing.T) {
	for _, tc := range []struct {
		name, detail string
		out          map[string]any
	}{
		{"verdict", "its verdict", review("bad")},
		{"no reply", "no reply", map[string]any{"verdict": "fine", "reply": "", "questions": []string{}}},
		{"a question the plan has", "which is Decision 1.2", review("concern", question("cut the Release", raised))},
		{"twice the same", "which is Decision 1.1B", review("concern", question("Why?", raised), question("Why?", raised))},
		{"no title", "no title", review("concern", question(" ", raised))},
		{"no options", "has no options", review("concern", question("Why?", "Say it."))},
		{"a heading", "is a heading", review("concern", question("Why?", "x\n## y\n"+raised))},
		{"no such task", "Task 9.9", review("concern", question("Why?", raised, "9.9"))},
		{"too many", "4 questions", review("concern", question("1?", raised), question("2?", raised), question("3?", raised), question("4?", raised))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentFixture(t)
			f.answer("1.1", "B", "")
			n := len(f.doc().Tasks)
			f.send("1.1")
			f.run(0).reply(tc.out)
			f.wait("1.1 failed bad_reply")
			if d := f.agents.page(f.doc(), plan.StoredPlan{}).Runs[0].Detail; !strings.Contains(d, tc.detail) {
				t.Errorf("detail %q", d)
			}
			if _, short := f.comments(); short != "answer: B: Really drop it?" || len(f.doc().Tasks) != n || f.task("1.1").Question.Submit != "review" {
				t.Errorf("comments: %s", short)
			}
		})
	}
}

// TestReviewMeanwhile: an answer that's changed or taken back during the run isn't reviewed.
func TestReviewMeanwhile(t *testing.T) {
	for _, option := range []string{"A", "reset"} {
		f := newAgentFixture(t)
		f.answer("1.1", "B", "")
		f.send("1.1")
		r := f.run(0)
		f.answer("1.1", option, "")
		<-r.ended
		f.wait("")
		if _, short := f.comments(); strings.Contains(short, "review") {
			t.Errorf("comments: %s", short)
		}
	}
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	r := f.run(0)
	f.edit("1.1", func(t *plan.Task) { s := "A: Keep `it`"; t.Comments = &s })
	r.reply(review("concern", question("Why?", raised)))
	f.wait("1.1 changed")
	if _, short := f.comments(); strings.Contains(short, "review") {
		t.Errorf("comments: %s", short)
	}
}

// TestNotReviewed: old answers, and ones that nothing needs anymore.
func TestNotReviewed(t *testing.T) {
	f := newAgentFixture(t)
	f.edit("1.1", func(t *plan.Task) { s := "B"; t.Status, t.Comments = plan.StatusCompleted, &s })
	if got := f.task("1.1").Question.Submit; got != "" {
		t.Errorf("saved by a push: %q", got)
	}
	f = newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.edit("1.3", func(t *plan.Task) { t.Status = plan.StatusCompleted })
	if got := f.task("1.1").Question.Submit; got != "" {
		t.Errorf("all done: %q", got)
	}
}
