package mdplan

import (
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestPageThread: a question has the comments on it, each under the one it replies to.
func TestPageThread(t *testing.T) {
	src := "# Demo\n\nDo it.\n\n## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|---|---|---|---|\n" +
		"|| **Phase 1: First** ||||\n| 1.1 | **Decision:** Keep it? | ⬜ TODO | High | |\n| 1.2 | **Decision:** Ship it? | ⬜ TODO | High | |\n"
	doc, _, err := parseOpts([]byte(src), "demo", plan.NewID, true)
	if err != nil {
		t.Fatal(err)
	}
	concern := plan.VerdictConcern
	one, two := plan.NullID(doc.Blockers[0].ID), plan.NullID(doc.Blockers[1].ID)
	p, err := NewPage(doc, nil, []plan.Comment{
		{ID: "a", BlockerID: one, Kind: plan.CommentAnswer, Actor: "user", Body: "A: `yes`"},
		{ID: "b", BlockerID: one, ParentID: "a", Kind: plan.CommentReview, Verdict: &concern, Actor: "agent", Body: "<script>alert(1)</script>"},
		{ID: "c", BlockerID: two, ParentID: "b", Kind: plan.CommentRaised, Actor: "agent", Body: "Left open."},
		{ID: "d", BlockerID: one, Kind: plan.CommentAnswer, Actor: "user", Body: "B"},
		{ID: "e", BlockerID: "x", Kind: plan.CommentPlain, Body: "On a blocker."},
	}, allHere)
	if err != nil {
		t.Fatal(err)
	}
	var shape func(cs []PageComment) string
	shape = func(cs []PageComment) string {
		if cs == nil {
			t.Error("replies is null in JSON")
		}
		var s []string
		for _, c := range cs {
			s = append(s, c.ID+"("+shape(c.Replies)+")")
		}
		return strings.Join(s, " ")
	}
	tasks := p.Questions
	if got := shape(tasks[0].Question.Replies); got != "a(b()) d()" {
		t.Errorf("1.1: %s", got)
	}
	if got := shape(tasks[1].Question.Replies); got != "c()" {
		t.Errorf("1.2: %s", got)
	}
	a := tasks[0].Question.Replies[0]
	if !strings.Contains(a.BodyHTML, "<code>yes</code>") || a.Replies[0].Verdict != "concern" {
		t.Errorf("%+v", a)
	}
	if strings.Contains(a.Replies[0].BodyHTML, "<script") {
		t.Errorf("a comment's HTML is in the page: %s", a.Replies[0].BodyHTML)
	}
}
