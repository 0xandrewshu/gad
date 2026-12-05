package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

// startedOn are the questions that the page says another agent has.
func (f agentFixture) startedOn() string {
	f.t.Helper()
	var p Page
	if err := json.Unmarshal(request(f.h, "GET", "/api/plans/demo", "localhost").Body.Bytes(), &p); err != nil {
		f.t.Fatal(err)
	}
	s := []string{}
	for _, r := range p.Started {
		s = append(s, r.Task)
	}
	return strings.Join(s, " ")
}

// log is what was logged about a question, oldest first: "serve started, serve ended".
func (f agentFixture) log(number string) string {
	f.t.Helper()
	var s []string
	if err := f.st.View(context.Background(), func(tx *store.Tx) error {
		all, err := tx.Runs(context.Background())
		for _, r := range all {
			if r.Ref != nil && *r.Ref == "demo:"+number {
				who, _, _ := strings.Cut(r.Session, "-")
				s = append([]string{who + " " + r.Action}, s...)
			}
		}
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return strings.Join(s, ", ")
}

// otherStarts is an agent in a terminal that starts on a question.
func (f agentFixture) otherStarts(number string) { f.otherStartsOver(number, false) }

// otherStartsOver is otherStarts, taking the question over from a run that has it when takeOver is set.
func (f agentFixture) otherStartsOver(number string, takeOver bool) {
	f.t.Helper()
	doc := f.doc()
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		tx.As(store.Change{Actor: "agent", Command: "runs start", Session: "terminal"})
		for _, b := range doc.Blockers {
			if b.Slug == number {
				return tx.StartRun(context.Background(), store.RunQuestion, b.ID, doc.Plan, takeOver)
			}
		}
		return store.ErrNotFound
	}); err != nil {
		f.t.Fatal(err)
	}
}

// TestRunsLogged: each run logs its start and its end, also when it fails or is stopped.
func TestRunsLogged(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1", "1.6")
	f.send("1.1")
	r := f.run(0)
	if got := f.log("1.1"); got != "serve started" || f.startedOn() != "" {
		t.Errorf("log %q, page %q", got, f.startedOn())
	}
	r.reply(map[string]any{"design": rewritten, "reply": "ok"})
	f.wait("")
	if got := f.log("1.1"); got != "serve started, serve ended" {
		t.Errorf("after the reply: %q", got)
	}
	f.send("1.6")
	f.runOf("1.6").fail("failed")
	f.wait("1.6 failed failed")
	f.send("1.6") // again at once
	f.run(2)
	request(f.h, "DELETE", "/api/plans/demo/agent/1.6", "localhost")
	f.agents.Close()
	if got := f.log("1.6"); got != "serve started, serve ended, serve started, serve ended" {
		t.Errorf("after a failure and a stop: %q", got)
	}
}

// TestStartedElsewhere: no agent is started on a question that another session has, until the user says so.
func TestStartedElsewhere(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1")
	before := request(f.h, "GET", "/api/version", "localhost").Body.String()
	f.otherStarts("1.1")
	if request(f.h, "GET", "/api/version", "localhost").Body.String() == before {
		t.Error("an open page doesn't hear of it")
	}
	if got := f.startedOn(); got != "1.1" {
		t.Errorf("the page has %q", got)
	}
	if w := f.send("1.1"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "another agent has started on it") || f.states() != "" {
		t.Fatalf("%d, runs %q", w.Code, f.states())
	}
	body := `{"questions": [{"task": "1.1", "take_over": true, "updated_at": "` + f.task("1.1").Question.UpdatedAt + `"}]}`
	if w := f.post("/api/plans/demo/agent", body); !strings.Contains(w.Body.String(), `"refused":[]`) {
		t.Fatal(w.Body)
	}
	r := f.run(0)
	if f.startedOn() != "" {
		t.Error("the page says that another agent has its own run's question")
	}
	r.reply(map[string]any{"design": rewritten, "reply": "ok"})
	f.wait("")
	if got := f.log("1.1"); got != "terminal started, serve started, serve ended" {
		t.Error(got)
	}
}

// TestStartedWhileQueued: another session starts on a question that waits for an agent to be free.
func TestStartedWhileQueued(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1", "1.6", "1.7")
	f.send("1.1", "1.6", "1.7")
	f.runOf("1.1")
	f.runOf("1.6")
	f.otherStarts("1.7")
	f.runOf("1.1").fail("failed")
	f.wait("1.1 failed failed, 1.6 running, 1.7 failed taken")
}

// TestTwoServers: two servers on one database don't run an agent on the same question.
func TestTwoServers(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1")
	name := "claude-code"
	a := NewAgents(AgentConfig{
		Runner: f.runner, Dir: t.TempDir(), Repos: []string{"github.com/acme/shop"},
		Change: store.Change{Actor: "agent", Agent: name, Command: "serve"}, By: plan.Comment{Actor: "agent", Agent: &name},
	})
	t.Cleanup(a.Close)
	second := agentFixture{fixture{t, f.st, New(Config{Store: f.st, UI: builtUI, Agents: a})}, f.runner, a}
	f.send("1.1")
	f.run(0)
	if got := second.startedOn(); got != "1.1" {
		t.Errorf("the second server's page has %q", got)
	}
	if w := second.send("1.1"); !strings.Contains(w.Body.String(), "another agent has started on it") {
		t.Error(w.Body)
	}
}

// TestTakenOverWhileRunning: a run whose question was taken over since it started doesn't save its reply.
func TestTakenOverWhileRunning(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1")
	before := f.task("1.1").Question.UpdatedAt
	f.send("1.1")
	r := f.run(0)
	f.otherStartsOver("1.1", true)
	r.reply(map[string]any{"design": rewritten, "reply": "ok"})
	f.wait("1.1 changed")
	if got := f.task("1.1").Question.UpdatedAt; got != before {
		t.Errorf("the superseded run rewrote the question: %s, was %s", got, before)
	}
}
