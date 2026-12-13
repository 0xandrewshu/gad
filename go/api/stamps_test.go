package api

import (
	"testing"
	"time"
)

// TestPageStamps checks that a plan's page says when each task last changed and when each question and action was
// asked, which the Blockers page sorts by.
func TestPageStamps(t *testing.T) {
	p := newFixture(t).page()
	stamp := func(what, s string) {
		t.Helper()
		if _, err := time.Parse(time.RFC3339Nano, s); err != nil {
			t.Errorf("%s: %q isn't a time: %v", what, s, err)
		}
	}
	n := 0
	for _, ph := range p.Phases {
		for _, task := range ph.Tasks {
			stamp("task "+task.Slug+" updated_at", task.UpdatedAt)
			n++
		}
	}
	for _, q := range p.Questions {
		stamp("question "+q.Slug+" updated_at", q.UpdatedAt)
		if q.Question != nil {
			stamp("question "+q.Slug+" asked_at", q.Question.AskedAt)
		}
		n++
	}
	for _, a := range p.Actions {
		stamp("action "+a.Number+" asked_at", a.AskedAt)
		n++
	}
	if n == 0 || len(p.Questions)+len(p.Actions) == 0 {
		t.Fatalf("the demo plan has %d items and %d questions and actions: the test checks nothing", n, len(p.Questions)+len(p.Actions))
	}
}
