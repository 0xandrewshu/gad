package api

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"gad/internal/plan"
	"gad/internal/store"
)

const raised = "There are two.\n\n- A: The first. It's old. Cost: slow.\n- B: The second.\n\nRecommendation: B, since it's new."

func question(title, design string, tasks ...string) map[string]any {
	return map[string]any{"title": title, "design": design, "tasks": append([]string{}, tasks...)}
}

func review(verdict string, questions ...map[string]any) map[string]any {
	return map[string]any{"verdict": verdict, "settled": true, "reply": "See `a.go`.", "questions": append([]map[string]any{}, questions...)}
}

// TestReviewFine: the review is under the answer, and closes the question.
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
	for _, want := range []string{"<answer>\nB: Really drop it? But keep a copy.\n</answer>", "- Question 1.6: Keep it? (answered: A: Keep it)", "- Question 1.7: Keep it? (open)", "Task 1.3: Build it (blocked)"} {
		if !strings.Contains(r.req.Prompt, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	tasks := len(f.doc().Blockers)
	r.reply(review("fine"))
	f.wait("")
	got := f.task("1.1")
	if got.Status != before.Status || got.CommentsHTML != before.CommentsHTML || got.Question.Status != "done" || f.task("1.3").Status != plan.StatusTodo || got.Question.Submit != "" || len(f.doc().Blockers) != tasks {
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

// TestReviewConcern: a concern asks the user again, every time, with the thread; it closes once a review is fine.
func TestReviewConcern(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	f.run(0).reply(review("concern"))
	f.wait("")
	if got := f.task("1.1").Question; got.Status != "open" || got.Answer != nil || got.Submit != "" {
		t.Fatalf("asked again: %+v", got)
	}
	f.answer("1.1", "B", "")
	if got := f.task("1.1").Question; got.Status != "ready" || got.Submit != "review" {
		t.Fatalf("answered: %+v", got)
	}
	f.send("1.1")
	r := f.run(1)
	if !strings.Contains(r.req.Prompt, "agent (review):\nSee `a.go`.") {
		t.Errorf("the prompt has no earlier review:\n%s", r.req.Prompt)
	}
	r.reply(review("concern"))
	f.wait("")
	if got := f.task("1.1").Question; got.Status != "open" || got.Answer != nil {
		t.Fatalf("asked a second time: %+v", got)
	}
	f.answer("1.1", "B", "")
	f.send("1.1")
	f.run(2).reply(review("fine"))
	f.wait("")
	if got := f.task("1.1").Question; got.Status != "done" {
		t.Errorf("closed: %+v", got)
	}
}

// TestReviewUnsettled: what isn't settled stays open, even when the review files questions or calls it fine.
func TestReviewUnsettled(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	out := review("fine", question("And when?", raised))
	out["settled"] = false
	f.run(0).reply(out)
	f.wait("")
	if got := f.task("1.1").Question; got.Status != "open" || got.Answer != nil {
		t.Errorf("%+v", got)
	}
	if got := f.task("B2"); got.Title != "And when?" {
		t.Errorf("%+v", got)
	}
}

// TestRunFailsOrStops: a failed run hands the question back as failed; one the user stops is theirs to send again.
func TestRunFailsOrStops(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	f.run(0).reply(map[string]any{"verdict": "no", "reply": "x", "questions": []any{}})
	f.wait("1.1 failed bad_reply")
	f.agents.wg.Wait()
	if got := f.task("1.1").Question; got.Status != "open" || got.Step != "failed" || got.Submit != "review" {
		t.Fatalf("failed: %+v", got)
	}
	f.send("1.1")
	f.run(1)
	if got := f.task("1.1").Question; got.Status != "review" || got.Step != "" {
		t.Fatalf("sent again: %+v", got)
	}
	request(f.h, "DELETE", "/api/plans/demo/agent", "localhost")
	f.agents.wg.Wait()
	if got := f.task("1.1").Question; got.Status != "ready" {
		t.Errorf("stopped: %+v", got)
	}
}

// TestReviewRaises: new questions get numbers of their own, and hold up what hasn't started.
func TestReviewRaises(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	f.run(0).reply(review("concern", question("Decision: Which\n  copy?", raised, "1.3", "1.3", "1.4"), question("And when?", raised)))
	f.wait("")

	q := f.task("B2")
	if q.Title != "Which copy?" || q.Kind != "question" || q.Status != plan.StatusTodo || len(q.Question.Options) != 2 || !slices.Equal(q.Question.Holds, []string{"1.3"}) {
		t.Errorf("%+v %+v", q, q.Question)
	}
	if c := q.Question.Replies; len(c) != 1 || c[0].Kind != plan.CommentRaised || !slices.Equal(c[0].Questions, []string{"1.1"}) {
		t.Errorf("%+v", c)
	}
	if got := f.task("1.3"); got.Status != plan.StatusBlocked {
		t.Errorf("1.3 is %s", got.Status)
	}
	if got := f.task("B3"); got.Title != "And when?" || len(got.Question.Holds) != 0 {
		t.Errorf("%+v", got)
	}
	got := f.task("1.1")
	if got.Status != plan.StatusCompleted || got.CommentsHTML != "B: Really drop it?" {
		t.Errorf("%+v", got)
	}
	rev := got.Question.Replies[0].Replies[0]
	if rev.Verdict != "concern" || !slices.Equal(rev.Questions, []string{"B2", "B3"}) || rev.BodyHTML != "<p>See <code>a.go</code>.</p>" {
		t.Errorf("%+v", rev)
	}
	var numbers []string
	for _, p := range pageTasks(f.page()) {
		numbers = append(numbers, p.Slug)
	}
	if s := strings.Join(numbers, " "); s != "1.3 1.5 1.1 1.2 1.4 1.6 1.7 1.8 1.9 B2 B3" {
		t.Errorf("order: %s", s)
	}
	if err := f.st.View(context.Background(), func(tx *store.Tx) error {
		changes, _, err := tx.Changes(context.Background(), f.docID())
		if c := changes[len(changes)-1]; c.Actor != "agent" || *c.Session != "run-session" {
			t.Errorf("the review's change: %+v", c)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Answering the new question, and its review, free what it held up.
	f.answer("B2", "B", "")
	f.closeIt("B2")
	if got := f.task("1.3"); got.Status != plan.StatusTodo {
		t.Errorf("1.3 is %s", got.Status)
	}
}

// TestReviewsOneAtATime: two answers of one plan are reviewed one after the other, so that the second review sees
// the question the first one filed. A clarify isn't held up.
func TestReviewsOneAtATime(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.answer("1.6", "A", "")
	f.clarify("1.7")
	f.send("1.1", "1.6", "1.7")
	f.wait("1.1 running, 1.6 waiting, 1.7 running")
	f.runOf("1.7").reply(map[string]any{"reply": "So."})
	f.wait("1.1 running, 1.6 waiting")
	f.runOf("1.1").reply(review("concern", question("Which copy?", raised, "1.3")))
	second := f.runOf("1.6")
	if !strings.Contains(second.req.Prompt, "Question B2: Which copy? (open)") {
		t.Errorf("the second review doesn't see the first one's question:\n%s", second.req.Prompt)
	}
	second.reply(review("fine"))
	f.wait("")
}

// TestReviewStarted: a new question doesn't stop a task that has started, and the review says so.
func TestReviewStarted(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.closeIt("1.1")
	f.edit("1.3", func(t *plan.Task) { t.Status = plan.StatusInProgress })
	f.answer("1.2", "", "v2")
	f.send("1.2")
	f.run(0).reply(review("concern", question("Which?", raised, "1.3")))
	f.wait("")
	if got := f.task("1.3"); got.Status != plan.StatusInProgress || len(got.WaitsOn) != 0 {
		t.Errorf("%+v", got)
	}
	if got := f.task("1.2").Question.Replies[0].Replies[0].BodyHTML; !strings.Contains(got, "already started on Task 1.3 (Build it)") {
		t.Errorf("review %s", got)
	}
}

// TestBadReview: a review that gad can't save is refused as a whole, after its agent had the chance to put it right.
func TestBadReview(t *testing.T) {
	for _, tc := range []struct {
		name, detail string
		out          map[string]any
	}{
		{"verdict", "its verdict", review("bad")}, // not a review at all: not asked again
		{"no reply", "no reply", map[string]any{"verdict": "fine", "reply": "", "questions": []string{}}},
		{"a question the plan has", "which is question 1.2", review("concern", question("which Version?", raised))},
		{"twice the same", "twice", review("concern", question("Why?", raised), question("Why?", raised))},
		{"no title", "no title", review("concern", question(" ", raised))},
		{"empty", "is empty", review("concern", question("Why?", " "))},
		{"a heading", "is a heading", review("concern", question("Why?", "x\n## y\n"+raised))},
		{"no such task", "Task 9.9", review("concern", question("Why?", raised, "9.9"))},
		{"too many", "4 questions", review("concern", question("1?", raised), question("2?", raised), question("3?", raised), question("4?", raised))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentFixture(t)
			f.answer("1.1", "B", "")
			n := len(f.doc().Blockers)
			f.send("1.1")
			f.run(0).reply(tc.out)
			if tc.name != "verdict" && tc.name != "no reply" {
				again := f.run(1)
				if !strings.Contains(again.req.Prompt, "<findings>\n- On question ") {
					t.Errorf("the second prompt has no findings:\n%s", again.req.Prompt)
				}
				again.reply(tc.out)
			}
			f.wait("1.1 failed bad_reply")
			if d := f.agents.page(f.doc(), plan.StoredPlan{}, f.agents.Dir).Runs[0].Detail; !strings.Contains(d, tc.detail) {
				t.Errorf("detail %q", d)
			}
			if _, short := f.comments(); short != "answer: B: Really drop it?" || len(f.doc().Blockers) != n || f.task("1.1").Question.Submit != "review" {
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
	f.ask("1.1", func(b *plan.Blocker) { s := "A: Keep `it`"; b.Outcome = &s })
	r.reply(review("concern", question("Why?", raised)))
	f.wait("1.1 changed")
	if _, short := f.comments(); strings.Contains(short, "review") {
		t.Errorf("comments: %s", short)
	}
}

// TestNotReviewed: what was closed without the page isn't sent to be reviewed.
func TestNotReviewed(t *testing.T) {
	f := newAgentFixture(t)
	f.ask("1.1", func(b *plan.Blocker) { s, at := "B", "2026-12-04T09:00:00Z"; b.ResolvedAt, b.Outcome = &at, &s })
	if got := f.task("1.1").Question.Submit; got != "" {
		t.Errorf("saved by a push: %q", got)
	}
}

// TestReviewOvertaken: what the user writes while an answer is being checked wasn't judged, so nothing is closed.
func TestReviewOvertaken(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	r := f.run(0)
	time.Sleep(2 * time.Millisecond) // later than the run's start, whatever the clock's step
	ctx := context.Background()
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Slug == "1.1" })
		_, err = tx.AddComment(ctx, plan.Comment{BlockerID: plan.NullID(doc.Blockers[i].ID), Kind: plan.CommentPlain, Body: "Wait, not that.", Actor: "user"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r.reply(review("fine"))
	f.wait("1.1 failed failed")
	if got := f.task("1.1").Question; got.Status == "done" {
		t.Errorf("closed: %+v", got)
	}
}
