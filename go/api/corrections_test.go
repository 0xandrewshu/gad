package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

// corrected is the review of an answer, settled, with an edit of a task that matches it. more changes the edit.
func corrected(more map[string]any) map[string]any {
	edit := map[string]any{
		"op": "edit", "task": "demo:1.3", "old": "Build it", "new": "Build it without the copy", "answer": "demo:1.1", "asked": "Really drop it",
		"why": "You chose to drop it.", "relies_on": []string{},
	}
	for k, v := range more {
		edit[k] = v
	}
	out := review("fine")
	out["changes"] = []any{edit}
	return out
}

// confirms is a reviewer's reply that finds nothing wrong, and says whether the first change follows from the answer.
func confirms(follows bool) map[string]any {
	out := findings(judged("changes", 5))
	out["corrections"] = []any{map[string]any{"change": 1, "follows": follows, "why": "x"}}
	return out
}

func (f agentFixture) posted(kind plan.CommentKind) (out []plan.Comment) {
	all, _ := f.comments()
	for _, c := range all {
		if c.Kind == kind {
			out = append(out, c)
		}
	}
	return out
}

// TestCorrection: a task that an answer makes wrong is corrected at once, though the user didn't ask, once the reviewer
// confirms that it follows. Undo takes it back.
func TestCorrection(t *testing.T) {
	f := newReviewedFixture(t)
	f.answer("1.1", "B", "")
	f.send("1.1")
	r := f.run(0)
	if !strings.Contains(r.req.Prompt, "There's one more change that gad makes at once") {
		t.Error("the author isn't told")
	}
	r.reply(corrected(nil))
	look := f.reviewerRun(1)
	for _, want := range []string{
		"# How to check the corrections", `- change 1, to demo:1.3, after the answer to demo:1.1: "Really drop it"`,
		"Question demo:1.1, which a correction names:", "The user's answer: B: Really drop it",
	} {
		if !strings.Contains(look.req.Prompt, want) {
			t.Errorf("the reviewer's prompt has no %q", want)
		}
	}
	look.reply(confirms(true))
	f.settled()
	made := f.posted(plan.CommentChanged)
	if f.title("1.3") != "Build it without the copy" || len(made) != 1 || !strings.Contains(made[0].Body, "You didn’t ask for this: it matches your answer to 1.1 (“Really drop it”).") {
		t.Fatalf("1.3 is %q, entries %+v", f.title("1.3"), made)
	}
	if n := len(f.posted(plan.CommentProposed)); n != 0 {
		t.Errorf("%d proposals", n)
	}
	_, id := plan.EntryRef(made[0].Body)
	if w := f.post("/api/undo", `{"changes": ["`+id+`"]}`); w.Code != http.StatusOK || f.title("1.3") != "Build it" {
		t.Errorf("undo: %d %s; 1.3 is %q", w.Code, w.Body, f.title("1.3"))
	}
}

// TestCorrectionProposed: anything less certain waits for Apply.
func TestCorrectionProposed(t *testing.T) {
	for name, c := range map[string]struct {
		edit   map[string]any
		look   map[string]any // nil: the reviewer is off
		before func(f agentFixture)
		author func(out map[string]any)
	}{
		"not confirmed":    {look: confirms(false)},
		"nothing said":     {look: findings(judged("changes", 5))},
		"reviewer off":     {},
		"not their words":  {look: confirms(true), edit: map[string]any{"asked": "Drop the copy"}},
		"no question":      {look: confirms(true), edit: map[string]any{"answer": ""}},
		"another's answer": {look: confirms(true), edit: map[string]any{"answer": "demo:1.6"}},
		"another plan's":   {look: confirms(true), edit: map[string]any{"answer": "other:1.1"}},
		"finished task": {look: confirms(true), edit: map[string]any{"task": "demo:1.5", "old": "Ship it", "new": "Ship it now"}, before: func(f agentFixture) {
			f.meanwhile(func(d *plan.Document) {
				d.Tasks[slices.IndexFunc(d.Tasks, func(t plan.Task) bool { return t.Slug == "1.5" })].Status = plan.StatusSkipped
			})
		}},
		"answer not settled": {look: confirms(true), author: func(out map[string]any) { out["settled"] = false }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentFixture(t)
			if c.look != nil {
				f = newReviewedFixture(t)
			}
			if c.before != nil {
				c.before(f)
			}
			f.answer("1.1", "B", "")
			f.send("1.1")
			out := corrected(c.edit)
			if c.author != nil {
				c.author(out)
			}
			f.run(0).reply(out)
			if c.look != nil {
				f.reviewerRun(1).reply(c.look)
			}
			f.settled()
			if f.title("1.3") != "Build it" || f.title("1.5") != "Ship it" || len(f.posted(plan.CommentChanged)) != 0 || len(f.posted(plan.CommentProposed)) != 1 {
				_, short := f.comments()
				t.Errorf("1.3 is %q:\n%s", f.title("1.3"), short)
			}
		})
	}
}

// TestCorrectionCant: a correction that can't be made loses neither the reply nor what the user did ask for.
func TestCorrectionCant(t *testing.T) {
	f := newReviewedFixture(t)
	f.answer("1.1", "B", "Skip 1.5.")
	f.send("1.1")
	out := corrected(map[string]any{"old": "not there"})
	out["changes"] = append([]any{map[string]any{"op": "task_status", "task": "demo:1.5", "status": "skipped", "asked": "Skip 1.5", "why": "x", "relies_on": []string{}}}, out["changes"].([]any)...)
	f.run(0).reply(out)
	look := confirms(true)
	look["corrections"] = []any{map[string]any{"change": 2, "follows": true, "why": "x"}}
	f.reviewerRun(1).reply(look)
	f.settled()
	made := f.posted(plan.CommentChanged)
	if f.task("1.5").Status != plan.StatusSkipped || len(made) != 1 || !strings.Contains(made[0].Body, "- Not made: Change text in demo:1.3: ") {
		_, short := f.comments()
		t.Errorf("1.5 is %s:\n%s", f.task("1.5").Status, short)
	}
}

// TestCorrectionOfAFinishedTask: a task that the same reply finishes, as the user asked, isn't corrected without them.
func TestCorrectionOfAFinishedTask(t *testing.T) {
	f := newReviewedFixture(t)
	f.answer("1.1", "B", "Skip 1.5.")
	f.send("1.1")
	out := corrected(map[string]any{"task": "demo:1.5", "old": "Ship it", "new": "Ship it without the copy"})
	out["changes"] = append([]any{map[string]any{"op": "task_status", "task": "demo:1.5", "status": "skipped", "asked": "Skip 1.5", "why": "x", "relies_on": []string{}}}, out["changes"].([]any)...)
	f.run(0).reply(out)
	look := confirms(true)
	look["corrections"] = []any{map[string]any{"change": 2, "follows": true, "why": "x"}}
	f.reviewerRun(1).reply(look)
	f.settled()
	if f.task("1.5").Status != plan.StatusSkipped || f.title("1.5") != "Ship it" || len(f.posted(plan.CommentChanged)) != 1 || len(f.posted(plan.CommentProposed)) != 1 {
		_, short := f.comments()
		t.Errorf("1.5 is %s, %q:\n%s", f.task("1.5").Status, f.title("1.5"), short)
	}
}

// TestReadConfirmed: a correction that the reviewer names twice, or not at all, isn't confirmed unless it always is.
func TestReadConfirmed(t *testing.T) {
	a, b := store.Proposed{Op: "edit", Task: "p:1.1", Answer: "p:B1"}, store.Proposed{Op: "edit", Task: "p:1.2", Answer: "p:B1"}
	w := written{corrections: map[int]store.Proposed{0: a, 2: b}}
	for out, want := range map[string][]string{
		`{"corrections":[{"change":1,"follows":true},{"change":3,"follows":false}]}`: {changeKey(a)},
		`{"corrections":[{"change":1,"follows":false},{"change":1,"follows":true}]}`: nil,
		`{"corrections":[{"change":1,"follows":true},{"change":1,"follows":false}]}`: nil,
		`{"corrections":[{"change":2,"follows":true}]}`:                              nil,
		`{}`: nil,
	} {
		if got := readConfirmed(w, []byte(out)); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", out, got, want)
		}
	}
}
