package api

import (
	"net/http"
	"strings"
	"testing"

	"gad/internal/plan"
)

// instead is a clarify run's reply with a question to ask in place of the one that was sent back.
func instead(title, body string, more ...any) map[string]any {
	out := map[string]any{"reply": "It now says which copy.", "question": map[string]any{"title": title, "body": body, "why": "it didn't say which copy"}}
	if len(more) > 0 {
		out["changes"] = more
	}
	return out
}

// unclear sends question n back with a note.
func (f agentFixture) unclear(n, note string) {
	f.t.Helper()
	if w := f.answer(n, "clarify", note); w.Code != http.StatusOK {
		f.t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.send(n)
}

// outcome is a question's outcome, and the IDs of what it holds up.
func (f agentFixture) outcome(n string) (outcome string, holds []string) {
	f.t.Helper()
	doc := f.load("demo")
	for _, b := range doc.Blockers {
		if b.Slug != n {
			continue
		}
		for _, w := range doc.Waits {
			if string(w.BlockingBlockerID) == b.ID {
				holds = append(holds, w.On()+string(w.TaskID))
			}
		}
		if b.Outcome != nil {
			outcome = *b.Outcome
		}
		return outcome, holds
	}
	f.t.Fatalf("no question %s", n)
	return "", nil
}

// TestReplaceUnclear: a question whose words were the problem is closed, and the new one takes over what it holds up, with
// the reply and what the user wrote in its thread. Both are read first, the question as any new one.
func TestReplaceUnclear(t *testing.T) {
	f := newReviewedFixture(t)
	_, held := f.outcome("1.1")
	if len(held) == 0 {
		t.Fatal("1.1 holds up nothing")
	}
	f.unclear("1.1", "This is unclear.\nWhich copy?")
	r := f.run(0)
	for _, want := range []string{"- question: the question to ask in place of this one.", "<rules>"} {
		if !strings.Contains(r.req.Prompt, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	r.reply(instead("Keep the hatch's copy?", raised))
	look := f.reviewerRun(1)
	for _, want := range []string{"Question 1, a question, in place of demo:1.1:", "What gad does by itself: gad closes the question"} {
		if !strings.Contains(look.req.Prompt, want) {
			t.Errorf("the reviewer's prompt has no %q", want)
		}
	}
	look.reply(findings(judged("question 1", 90, "Nobody knows what the hatch is.")))
	f.run(2).reply(instead("Keep the old copy?", raised))
	f.reviewerRun(3).reply(findings(judged("question 1", 5)))
	f.wait("")

	if got, holds := f.outcome("1.1"); got != "Dropped: replaced by B2: it didn't say which copy" || len(holds) != 0 {
		t.Errorf("1.1 is %q, and holds up %q", got, holds)
	}
	if got, holds := f.outcome("B2"); got != "" || len(holds) != len(held) {
		t.Errorf("B2 is %q, and holds up %q, want %q", got, holds, held)
	}
	if got := f.task("B2"); got.Title != "Keep the old copy?" || got.Question.Status != "open" || f.task("1.3").Status != plan.StatusBlocked {
		t.Errorf("%+v", got)
	}
	all, short := f.comments()
	if want := "> This is unclear. Which copy?\n\nIt now says which copy."; !strings.Contains(short, "You wrote on 1.1:\n\n"+want) ||
		!strings.Contains(short, "Replaces 1.1 (Keep it?): it didn't say which copy") {
		t.Errorf("comments:\n%s", short)
	}
	// The page shows the run's steps under that reply, though the run was on 1.1.
	reviews := f.reviews()
	if len(reviews) != 1 || reviews[0].Task != "1.1" || reviews[0].Review != "rewritten" || reviews[0].Reply != all[1].ID {
		t.Errorf("%+v; comments %+v", reviews, all)
	}
}

// TestReplaceUnclearChanges: the changes that came with it are made or proposed as ever, but for one to the question
// that's gone.
func TestReplaceUnclearChanges(t *testing.T) {
	f := newAgentFixture(t)
	f.unclear("1.1", "Unclear. Skip 1.3 anyway")
	f.run(0).reply(instead("Keep the old copy?", raised,
		map[string]any{"op": "drop_question", "question": "demo:1.1", "asked": "", "why": "It's replaced.", "relies_on": []string{}},
		map[string]any{"op": "note", "plan": "demo", "title": "Copies", "body": "There are two.", "asked": "", "why": "So it's written down.", "relies_on": []string{}},
	))
	f.wait("")
	if got, _ := f.outcome("1.1"); !strings.HasPrefix(got, "Dropped: replaced by B2") {
		t.Errorf("1.1 is %q", got)
	}
	_, short := f.comments()
	if !strings.Contains(short, "Add the section “Copies” to demo") || strings.Contains(short, "Drop the question") {
		t.Errorf("comments:\n%s", short)
	}
}

// TestAnsweredMeanwhile: a question that the user answers while the agent works isn't replaced.
func TestAnsweredMeanwhile(t *testing.T) {
	f := newAgentFixture(t)
	f.unclear("1.1", "This is unclear")
	r := f.run(0)
	if w := f.answer("1.1", "B", ""); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r.reply(instead("Keep the old copy?", raised))
	f.settled()
	if got, _ := f.outcome("1.1"); got != "B: Really drop it?" {
		t.Errorf("1.1 is %q", got)
	}
	if n := len(f.load("demo").Blockers); n != len(newAgentFixture(t).load("demo").Blockers) {
		t.Errorf("%d blockers", n)
	}
}

// TestTwoReplaced: two questions of a plan are replaced side by side, each once.
func TestTwoReplaced(t *testing.T) {
	f := newAgentFixture(t)
	for _, n := range []string{"1.1", "1.6"} {
		if w := f.answer(n, "clarify", "This is unclear"); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	f.send("1.1", "1.6")
	one, two := f.runOf("1.1"), f.runOf("1.6")
	go one.reply(instead("Keep the old copy?", raised))
	go two.reply(instead("Keep the new copy?", raised))
	f.wait("")
	a, _ := f.outcome("1.1")
	b, _ := f.outcome("1.6")
	if !strings.HasPrefix(a, "Dropped: replaced by B") || !strings.HasPrefix(b, "Dropped: replaced by B") || a == b {
		t.Errorf("%q, %q", a, b)
	}
}

// TestNotReplaced: a new question that can't be filed leaves the old one as it was, with the reply, which says so.
func TestNotReplaced(t *testing.T) {
	f := newAgentFixture(t)
	f.unclear("1.1", "This is unclear")
	f.run(0).reply(instead(" ", raised))
	again := f.run(1)
	if !strings.Contains(again.req.Prompt, "- On question 1: The question has no title.") {
		t.Errorf("the second prompt:\n%s", again.req.Prompt)
	}
	again.reply(instead("", raised))
	f.wait("")
	if got, holds := f.outcome("1.1"); got != "" || len(holds) == 0 || f.task("1.1").Question.Status != "open" {
		t.Errorf("1.1 is %q, and holds up %q", got, holds)
	}
	if _, short := f.comments(); !strings.HasSuffix(short, "> comment: It now says which copy.\n\n**Not replaced:** the new question couldn't be filed (it has no title).") {
		t.Errorf("comments:\n%s", short)
	}
}

// TestNotReplacedByAnEmptyOne: nor does one with no body take its place.
func TestNotReplacedByAnEmptyOne(t *testing.T) {
	f := newAgentFixture(t)
	f.unclear("1.1", "This is unclear")
	f.run(0).reply(instead("Keep which copy?", " "))
	f.run(1).reply(instead("Keep which copy?", ""))
	f.wait("")
	if got, holds := f.outcome("1.1"); got != "" || len(holds) == 0 {
		t.Errorf("1.1 is %q, and holds up %q", got, holds)
	}
	if _, short := f.comments(); !strings.Contains(short, "(it has no body). It would have asked: Keep which copy?") {
		t.Errorf("comments:\n%s", short)
	}
}
