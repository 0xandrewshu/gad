package api

import (
	"testing"

	"gad/internal/agent"
	"gad/internal/store"
)

// TestParallel: agents.parallel is how many runs work at a time, and each runs as agents.author.
func TestParallel(t *testing.T) {
	f := newAgentFixture(t)
	f.agents.Parallel, f.agents.Author = 3, agent.Model{Name: "claude-opus-5-5", Effort: "high"}
	f.clarify("1.1", "1.6", "1.7", "1.8")
	f.send("1.1", "1.6", "1.7", "1.8")
	f.wait("1.1 running, 1.6 running, 1.7 running, 1.8 waiting")
	for _, n := range []string{"1.1", "1.6", "1.7"} {
		if got := f.runOf(n).req.Model; got != f.agents.Author {
			t.Errorf("%s runs as %+v", n, got)
		}
	}
}

// TestAuthorOfRequests: a request's check and a reply to the user run as agents.author too.
func TestAuthorOfRequests(t *testing.T) {
	f := newAgentFixture(t)
	f.agents.Author = agent.Model{Name: "claude-opus-5-5", Effort: "high"}
	r := f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.checkQueued()
	if got := f.runFor(r.Slug).req.Model; got != f.agents.Author {
		t.Errorf("a check runs as %+v", got)
	}
}
