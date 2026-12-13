package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gad/internal/agent"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// newReviewedFixture is newAgentFixture with the reviewer on.
func newReviewedFixture(t *testing.T) agentFixture {
	f := newAgentFixture(t)
	f.agents.Reviewer = agent.Model{Name: "claude-opus-5-5", Effort: "high"}
	return f
}

// findings is a reviewer's reply: what it's about, how likely it is sent back, and the problem when there is one.
func findings(items ...map[string]any) map[string]any { return map[string]any{"items": items} }

func judged(item string, sendBack int, why ...string) map[string]any {
	problems := []any{}
	for _, w := range why {
		problems = append(problems, map[string]any{"kind": "unclear", "words": "the hatch", "why": w, "fix": "the export button"})
	}
	return map[string]any{"item": item, "grades": []any{}, "problems": problems, "send_back": sendBack, "verdict": "rewrite"}
}

// reviewerRun waits for the nth run, and checks that it's a reviewer's.
func (f agentFixture) reviewerRun(n int) *fakeRun {
	f.t.Helper()
	r := f.run(n)
	if !r.req.ReadOnly || r.req.Model != f.agents.Reviewer || r.req.Schema != reviewerSchema {
		f.t.Fatalf("run %d isn't the reviewer's: %+v", n, r.req)
	}
	return r
}

// stages are the stages of all runs about a question or request, oldest first, as "drafting done".
func (f agentFixture) stages() []string {
	f.t.Helper()
	rows, err := f.st.DB().Query("SELECT kind || ' ' || stage || ' ' || coalesce(outcome, 'live') || coalesce(': ' || note, '') FROM run_stages ORDER BY id")
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // a read's
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f agentFixture) wantStages(want ...string) {
	f.t.Helper()
	if got := f.stages(); !slices.Equal(got, want) {
		f.t.Errorf("stages\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// raisedNote is what the question says about where it comes from.
func (f agentFixture) raisedNote(number string) string {
	f.t.Helper()
	q := f.task(number).Question
	if q == nil || len(q.Replies) != 1 || q.Replies[0].Kind != plan.CommentRaised {
		f.t.Fatalf("%s: %+v", number, q)
	}
	return q.Replies[0].BodyHTML
}

// asksWhich has 1.1 answered, sent, and its review raise a question.
func (f agentFixture) asksWhich(title string) {
	f.t.Helper()
	f.answer("1.1", "B", "But keep a copy.")
	f.send("1.1")
	f.run(0).reply(review("concern", question(title, raised, "1.3")))
}

// TestReviewed: a good draft is saved after one look, and the reviewer gets what it judges by.
func TestReviewed(t *testing.T) {
	f := newReviewedFixture(t)
	f.answer("1.6", "A", "")
	f.asksWhich("Which copy?")
	r := f.reviewerRun(1)
	for _, want := range []string{
		`Return one entry in "items" for each of these, by this name in "item": question 1.`, "Question 1, a question:\n\n<question>\nTitle: Which copy?",
		"<reply>\nSee `a.go`.\n</reply>", "<user>\nB: Really drop it? But keep a copy.\n</user>", "Question 1.6: Keep it? (answered: A: Keep it)", "<plan>",
	} {
		if !strings.Contains(r.req.Prompt, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	if strings.Contains(r.req.Prompt, "# How to check the changes") || r.req.Dir != f.agents.Dir {
		t.Errorf("in %s:\n%s", r.req.Dir, r.req.Prompt)
	}
	if all, _ := f.comments(); len(all) != 2 {
		t.Errorf("%d comments before it's read", len(all))
	}
	r.reply(findings(judged("question 1", sendBackAt-1, "It's a small thing.")))
	f.wait("")
	if note := f.raisedNote("B2"); strings.Contains(note, "Not reviewed") || strings.Contains(note, "Still not right") || f.ran() != 2 {
		t.Errorf("%d runs, note %s", f.ran(), note)
	}
	f.wantStages("review queued done", "review drafting done", "review checking passed")
}

// TestRewritten: what the reviewer finds goes back to the author once, with its draft, and the second draft is read too.
func TestRewritten(t *testing.T) {
	f := newReviewedFixture(t)
	f.asksWhich("Which hatch?")
	f.reviewerRun(1).reply(findings(judged("question 1", sendBackAt, "The hatch is a word of the plan's.")))
	again := f.run(2)
	for _, want := range []string{
		"You've written your answer to this once already.", `- On question 1: "the hatch": The hatch is a word of the plan's. Instead: the export button`,
		"<first_answer>", "Which hatch?", "The work that waits for",
	} {
		if !strings.Contains(again.req.Prompt, want) {
			t.Errorf("the second prompt has no %q", want)
		}
	}
	if again.req.ReadOnly || again.req.Schema != reviewSchema || again.req.Model != f.agents.Author {
		t.Errorf("rewritten by %+v", again.req)
	}
	again.reply(review("concern", question("Which export button?", raised, "1.3")))
	f.reviewerRun(3).reply(findings(judged("question 1", 5)))
	f.wait("")
	if got := f.task("B2"); got.Title != "Which export button?" || strings.Contains(f.raisedNote("B2"), "Still not right") || f.ran() != 4 {
		t.Errorf("%d runs, %+v", f.ran(), got)
	}
	f.wantStages("review queued done", "review drafting done", "review checking flagged: The hatch is a word of the plan's.", "review rewriting done", "review checking passed")
}

// TestStaysBad: after one rewrite it's saved, with what's still wrong.
func TestStaysBad(t *testing.T) {
	f := newReviewedFixture(t)
	f.asksWhich("Which hatch?")
	for _, n := range []int{1, 3} {
		f.reviewerRun(n).reply(findings(judged("question 1", 90, "The hatch is a word of the plan's.")))
		if n == 1 {
			f.run(2).reply(review("concern", question("Which hatch then?", raised, "1.3")))
		}
	}
	f.wait("")
	if note := f.raisedNote("B2"); f.task("B2").Title != "Which hatch then?" || !strings.Contains(note, "Still not right.") ||
		!strings.Contains(note, "<li>“the hatch”: The hatch is a word of the plan") || f.ran() != 4 {
		t.Errorf("%d runs, note %s", f.ran(), note)
	}
}

// TestStaysBadForCode: what code finds is rewritten once without any reviewer, and then saved with the note.
func TestStaysBadForCode(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	out := review("concern", question("Why?", "Say it."))
	f.run(0).reply(out)
	again := f.run(1)
	if !strings.Contains(again.req.Prompt, "- On question 1: The question has no options to pick from.") {
		t.Errorf("the second prompt:\n%s", again.req.Prompt)
	}
	again.reply(out)
	f.wait("")
	if note := f.raisedNote("B2"); !strings.Contains(note, "no options") || f.ran() != 2 {
		t.Errorf("%d runs, note %s", f.ran(), note)
	}
}

// TestFlaggedByCode: a draft that the reviewer passes and code doesn't is sent back all the same, and its check says so.
func TestFlaggedByCode(t *testing.T) {
	f := newReviewedFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	f.run(0).reply(review("concern", question("Why?", "Say it.")))
	f.reviewerRun(1).reply(findings(judged("question 1", 5)))
	f.run(2).reply(review("concern", question("Which copy?", raised)))
	f.reviewerRun(3).reply(findings(judged("question 1", 5)))
	f.wait("")
	f.wantStages("review queued done", "review drafting done", "review checking flagged: The question has no options to pick from.", "review rewriting done", "review checking passed")
}

// TestReviewerFails: the draft is saved all the same, and says that it wasn't read.
func TestReviewerFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(*fakeRun)
		want string
	}{
		{"too slow", func(r *fakeRun) { r.fail(agent.TooSlow) }, "Not reviewed:</strong> the agent took too long"},
		{"limit", func(r *fakeRun) { r.fail(agent.UsageLimit) }, "Not reviewed:</strong> the Claude usage limit was reached"},
		{"sent back for nothing", func(r *fakeRun) { r.reply(findings(judged("question 1", 90))) }, "Not reviewed:</strong> the agent gave no usable reply"},
		{"about nothing", func(r *fakeRun) { r.reply(findings()) }, "Not reviewed:</strong> the agent gave no usable reply"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReviewedFixture(t)
			f.asksWhich("Which copy?")
			tc.end(f.reviewerRun(1))
			f.wait("")
			if note := f.raisedNote("B2"); !strings.Contains(note, tc.want) || f.ran() != 2 {
				t.Errorf("%d runs, note %s", f.ran(), note)
			}
			if s := f.stages(); !strings.HasPrefix(s[len(s)-1], "review checking failed: ") {
				t.Errorf("stages %q", s)
			}
		})
	}
}

// TestRewriteFails: the first draft is saved, with what was found and why it wasn't put right.
func TestRewriteFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(*fakeRun)
	}{
		{"fails", func(r *fakeRun) { r.fail(agent.TooSlow) }},
		{"no reply", func(r *fakeRun) { r.reply(map[string]any{"verdict": "fine", "reply": " "}) }},
		{"can't be saved, with no body", func(r *fakeRun) { r.reply(review("concern", question("Which button?", " ", "1.3"))) }},
		{"can't be saved, with a task that isn't there", func(r *fakeRun) { r.reply(review("concern", question("Which button?", raised, "9.9"))) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReviewedFixture(t)
			f.asksWhich("Which hatch?")
			f.reviewerRun(1).reply(findings(judged("question 1", 90, "It's a word of the plan's.")))
			tc.end(f.run(2))
			f.wait("")
			if note := f.raisedNote("B2"); !strings.Contains(note, "a word of the plan") || !strings.Contains(note, "Not rewritten:") || f.task("B2").Title != "Which hatch?" {
				t.Errorf("note %s", note)
			}
		})
	}
}

// TestNeitherReadNorRewritten: the user is told both.
func TestNeitherReadNorRewritten(t *testing.T) {
	f := newReviewedFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	f.run(0).reply(review("concern", question("Why?", "Say it.")))
	f.reviewerRun(1).fail(agent.TooSlow)
	f.run(2).fail(agent.UsageLimit)
	f.wait("")
	if note := f.raisedNote("B2"); !strings.Contains(note, "Not reviewed:") || !strings.Contains(note, "Not rewritten:") || !strings.Contains(note, "no options") {
		t.Errorf("note %s", note)
	}
}

// TestPlainReply: an answer with nothing to review is saved at once.
func TestPlainReply(t *testing.T) {
	f := newReviewedFixture(t)
	f.clarify("1.1")
	f.send("1.1")
	f.run(0).reply(map[string]any{"reply": "It's the thing."})
	f.wait("")
	if _, short := f.comments(); !strings.HasSuffix(short, "comment: It's the thing.") || f.ran() != 1 {
		t.Errorf("%d runs:\n%s", f.ran(), short)
	}
	f.wantStages("clarify queued done", "clarify drafting done")
}

// TestChangesReviewed: the changes of a reply are read together, and what's left is said where they're listed.
func TestChangesReviewed(t *testing.T) {
	f := newReviewedFixture(t)
	f.answer("1.1", "clarify", askRename)
	f.send("1.1")
	f.run(0).reply(renameReply("I renamed 1.3 and 1.4.", "Build all of it"))
	r := f.reviewerRun(1)
	for _, want := range []string{"# How to check the changes", `"op": "edit"`, "<reply>\nI renamed 1.3 and 1.4.", `by this name in "item": changes.`} {
		if !strings.Contains(r.req.Prompt, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	r.reply(findings(judged("changes", 80, "The reply says 1.4 was renamed.")))
	f.run(2).reply(renameReply("I renamed 1.3.", "Build all of it"))
	f.reviewerRun(3).reply(findings(judged("changes", 80, "1.5 still says the old name.")))
	all := f.settled()
	last := all[len(all)-1]
	if last.Kind != plan.CommentChanged || !strings.Contains(last.Body, "* “the hatch”: 1.5 still says the old name.") || f.title("1.3") != "Build all of it" {
		t.Errorf("1.3 is %q, entry:\n%s", f.title("1.3"), last.Body)
	}
	if e := mdplan.EntryOf(last); e == nil || e.Count != 1 || e.ID == "" {
		t.Errorf("the entry counts as %+v", e)
	}
}

// TestReplacementReviewed: a question that replaces another is read as a question, also by code.
func TestReplacementReviewed(t *testing.T) {
	f := newReviewedFixture(t)
	if w := f.answer("1.1", "other", "Ask me whether to keep the copy instead"); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.send("1.1")
	replace := func(body string) map[string]any {
		return map[string]any{"reply": "I replaced it.", "result": "done", "changes": []any{map[string]any{
			"op": "replace_question", "question": "demo:1.1", "title": "Keep the copy?", "body": body, "asked": "Ask me whether to keep the copy", "why": "your note",
		}}}
	}
	f.run(0).reply(replace("Say it.\n\n- A: Yes."))
	r := f.reviewerRun(1)
	if !strings.Contains(r.req.Prompt, "What gad does by itself: gad lets the question go") ||
		!strings.Contains(r.req.Prompt, "Replacement 1, a question, in place of demo:1.1:") || !strings.Contains(r.req.Prompt, "replacement 1, changes.") {
		t.Errorf("the prompt:\n%s", r.req.Prompt)
	}
	r.reply(findings(judged("replacement 1", 0), judged("changes", 0))) // what code finds is enough
	again := f.run(2)
	if !strings.Contains(again.req.Prompt, "- On replacement 1: The question has only one option") {
		t.Errorf("the second prompt:\n%s", again.req.Prompt)
	}
	again.reply(replace(raised))
	f.reviewerRun(3).reply(findings(judged("replacement 1", 80, "It's a word of the plan's."), judged("changes", 0)))
	all := f.settled()
	last := all[len(all)-1]
	if got := f.task("B2"); got.Title != "Keep the copy?" || last.Kind != plan.CommentChanged || !strings.Contains(last.Body, "* “the hatch”: It's a word") {
		t.Errorf("%+v, entry:\n%s", got, last.Body)
	}
}

// TestStopEndsIt: Stop ends the run in any stage, and nothing is saved.
func TestStopEndsIt(t *testing.T) {
	for _, stage := range []string{"checking", "rewriting"} {
		t.Run(stage, func(t *testing.T) {
			f := newReviewedFixture(t)
			f.asksWhich("Which hatch?")
			r := f.reviewerRun(1)
			if stage == "rewriting" {
				r.reply(findings(judged("question 1", 90, "It's a word of the plan's.")))
				r = f.run(2)
			}
			n := f.ran()
			request(f.h, "DELETE", "/api/plans/demo/agent/1.1", "localhost")
			<-r.ended
			f.agents.wg.Wait()
			if all, short := f.comments(); len(all) != 1 || f.ran() != n || f.task("1.1").Question.Status != "ready" {
				t.Errorf("%d runs, %s:\n%s", f.ran(), f.task("1.1").Question.Status, short)
			}
			if s := f.stages(); s[len(s)-1] != "review "+stage+" stopped" {
				t.Errorf("stages %q", s)
			}
		})
	}
}

// TestChangedInReview: a question that changes while its draft is read isn't rewritten.
func TestChangedInReview(t *testing.T) {
	f := newReviewedFixture(t)
	f.asksWhich("Which hatch?")
	r := f.reviewerRun(1)
	f.ask("1.1", func(b *plan.Blocker) { b.Outcome = nil })
	r.reply(findings(judged("question 1", 90, "It's a word of the plan's.")))
	f.wait("1.1 changed")
	if f.ran() != 2 {
		t.Errorf("%d runs", f.ran())
	}
	if s := f.stages(); s[len(s)-1] != "review checking changed" {
		t.Errorf("stages %q", s)
	}
}

// TestMovedInReview: when the plan moved while a draft was read, the author is asked again, and that counts for the one
// rewrite no more than the first draft did.
func TestMovedInReview(t *testing.T) {
	f := newReviewedFixture(t)
	f.answer("1.1", "clarify", askRename)
	f.send("1.1")
	f.run(0).reply(renameReply("First try.", "Build all of it", "demo:1.5"))
	r := f.reviewerRun(1)
	f.meanwhile(retitle("1.5", "Ship all of it"))
	r.reply(findings(judged("changes", 0)))
	again := f.run(2)
	if !strings.Contains(again.req.Prompt, "You've answered this once already") || !strings.Contains(again.req.Prompt, "Ship all of it") {
		t.Errorf("asked again with:\n%s", again.req.Prompt)
	}
	again.reply(renameReply("I renamed 1.3.", "Build all of it", "demo:1.5"))
	f.reviewerRun(3).reply(findings(judged("changes", 0)))
	f.settled()
	if f.title("1.3") != "Build all of it" || f.ran() != 4 {
		t.Errorf("%d runs, 1.3 is %q", f.ran(), f.title("1.3"))
	}
}

// TestQueuedStage: what's sent waits in the database too, as one batch, also what never gets its turn.
func TestQueuedStage(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1", "1.6", "1.7")
	f.send("1.1", "1.6", "1.7")
	f.run(1)
	f.wantStages("clarify queued done", "clarify queued done", "clarify queued live", "clarify drafting live", "clarify drafting live")
	var batches, plans int
	if err := f.st.DB().QueryRow("SELECT count(DISTINCT batch), count(DISTINCT plan_id) FROM run_stages").Scan(&batches, &plans); err != nil || batches != 1 || plans != 1 {
		t.Errorf("%d batches, %d plans, %v", batches, plans, err)
	}
	request(f.h, "DELETE", "/api/plans/demo/agent/1.7", "localhost")
	for range 100 {
		if f.stages()[2] == "clarify queued stopped" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("stages %q", f.stages())
}

// TestCheckReviewed: a check's questions and changes are read before they're filed. What's left is with what was checked.
func TestCheckReviewed(t *testing.T) {
	f := newReviewedFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.checkQueued()
	out := map[string]any{"summary": "Nearly done.", "checks": []any{fine, asking("Which hatch?")}, "changes": []any{change("task_status", "task", "demo:1.3", "status", "completed")}}
	f.run(0).reply(out)
	r := f.reviewerRun(1)
	for _, want := range []string{"Title: Which hatch?", "question 1, changes.", "<reply>\nNearly done.", "The plan demo as it is now:", "request 1 to gad"} {
		if !strings.Contains(r.req.Prompt, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	r.reply(findings(judged("question 1", 70, "It's a word of the plan's."), judged("changes", 0)))
	again := f.run(2)
	if again.req.Schema != checkSchema || !strings.Contains(again.req.Prompt, "- On question 1:") {
		t.Errorf("the second prompt:\n%s", again.req.Prompt)
	}
	again.reply(out)
	f.reviewerRun(3).reply(findings(judged("question 1", 70, "It's still that word."), judged("changes", 0)))
	f.status("1", "open/questions")
	if _, said := f.requestNow("1"); !slices.Contains(said, "check fix: **What gad's review of this check left**") {
		t.Errorf("comments %q", said)
	}
	f.agents.wg.Wait()
	f.wantStages("check queued done", "check drafting done", "check checking flagged: It's a word of the plan's.", "check rewriting done", "check checking flagged: It's still that word.")
}

// TestReplyReviewed: an answer on a request that changes a plan is read, one that doesn't isn't; and only one server answers.
func TestReplyReviewed(t *testing.T) {
	f := newReviewedFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestClose, CheckOnly: true}, "demo")
	f.checkQueued()
	f.run(0).reply(map[string]any{"summary": "", "checks": []any{}, "changes": []any{}})
	f.status("1", "done/unchanged")
	f.agents.wg.Wait()
	if w := f.post("/api/requests/1/comments", `{"body": "Please rename 1.3 to Build all of it"}`); w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.checkQueued()
	f.run(1).reply(renameReply("Renamed.", "Build all of it"))
	r := f.reviewerRun(2)
	if !strings.Contains(r.req.Prompt, "user:\nPlease rename 1.3 to Build all of it") {
		t.Errorf("the prompt:\n%s", r.req.Prompt)
	}

	// Another server sees the same message.
	other := NewAgents(f.agents.AgentConfig)
	defer other.Close()
	if err := other.checkQueued(context.Background(), f.st); err != nil {
		t.Fatal(err)
	}
	if n := len(other.runs); n != 0 {
		t.Errorf("%d runs on the other server", n)
	}
	var q asked
	f.agents.mu.Lock()
	for k, run := range f.agents.runs {
		if k.plan == replyRuns {
			q = run.asked
		}
	}
	f.agents.mu.Unlock()
	q.request = "other"
	if err := other.reply(context.Background(), f.st, q); !errors.Is(err, errChanged) {
		t.Errorf("the other server's reply: %v", err)
	}

	r.reply(findings(judged("changes", 0)))
	f.agents.wg.Wait()
	if f.title("1.3") != "Build all of it" || f.ran() != 3 {
		t.Errorf("%d runs, 1.3 is %q", f.ran(), f.title("1.3"))
	}
	// The page knows what came of both, and which message the reply is.
	var a RequestAgent
	f.read("/api/requests/1/agent", &a)
	if len(a.Work) != 0 || len(a.Reviews) != 2 || a.Reviews[0].Task != "check" || a.Reviews[1].Task != "reply" || a.Reviews[1].Review != "passed" {
		t.Fatalf("the request's runs: %+v", a)
	}
	reply := ""
	for _, m := range f.requestPage("1").Messages {
		if strings.Contains(m.Body, "Renamed.") {
			reply = m.ID
		}
	}
	if reply == "" || a.Reviews[1].Reply != reply || a.Reviews[0].Reply != "" {
		t.Errorf("the reply is %q, and the runs left %q and %q", reply, a.Reviews[0].Reply, a.Reviews[1].Reply)
	}
}

// TestReplyToTheLastMessage: what an agent wrote isn't saved as the answer to a message that the user has followed with
// another one, which gets an answer of its own.
func TestReplyToTheLastMessage(t *testing.T) {
	f := newAgentFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestClose, CheckOnly: true}, "demo")
	f.checkQueued()
	f.run(0).reply(map[string]any{"summary": "", "checks": []any{}, "changes": []any{}})
	f.status("1", "done/unchanged")
	f.agents.wg.Wait()
	f.post("/api/requests/1/comments", `{"body": "Please rename 1.3 to Build all of it"}`)
	f.checkQueued()
	r := f.run(1)
	f.post("/api/requests/1/comments", `{"body": "No, leave it"}`)
	r.reply(renameReply("Renamed.", "Build all of it"))
	f.agents.wg.Wait()
	if f.title("1.3") != "Build it" {
		t.Errorf("1.3 is %q", f.title("1.3"))
	}
	f.checkQueued()
	again := f.run(2)
	if !strings.Contains(again.req.Prompt, "No, leave it") {
		t.Errorf("the second prompt:\n%s", again.req.Prompt)
	}
	again.reply(map[string]any{"reply": "Left as it was."})
	f.agents.wg.Wait()
	for _, m := range f.requestPage("1").Messages {
		if strings.Contains(m.Body, "Renamed.") {
			t.Errorf("the first reply was saved: %+v", m)
		}
	}
}

// TestReadFindings: the score decides, not the verdict; hard words stand in for a problem that isn't named.
func TestReadFindings(t *testing.T) {
	w := written{questions: []newQuestion{{on: "question 1"}, {on: "question 2"}}}
	hard := judged("Question 2 ", sendBackAt)
	hard["grades"] = []any{map[string]any{"part": "title", "grade": 4, "hard_words": "the hatch"}, map[string]any{"part": "option A", "grade": 3, "hard_words": "a slot"}}
	out, _ := json.Marshal(findings(judged("question 1", sendBackAt-1, "Small."), hard))
	found, scores, err := readFindings(w, out)
	if err != nil || len(found) != 1 || found[0].On != "question 2" || found[0].Words != "the hatch" || !slices.Equal(scores, []string{"39", "40"}) {
		t.Errorf("%+v %v %v", found, scores, err)
	}
	if !json.Valid([]byte(reviewerSchema)) {
		t.Error("the schema isn't JSON")
	}
}
