package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gad/internal/agent"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

const rewritten = "More background.\n\n- A: Keep `it` | all. It stays. Cost: space.\n- B: Really drop it?\n\nRecommendation: A, because it's small."

// fakeRunner answers each run when the test says so.
type fakeRunner struct {
	none bool // not installed
	mu   sync.Mutex
	runs []*fakeRun // in the order they started
}

type fakeRun struct {
	req  agent.Request
	done chan struct {
		out string
		err error
	}
	ended chan struct{}
}

func (f *fakeRunner) Installed() bool { return !f.none }

func (f *fakeRunner) Run(ctx context.Context, r agent.Request) (agent.Reply, error) {
	run := &fakeRun{req: r, done: make(chan struct {
		out string
		err error
	}, 1), ended: make(chan struct{})}
	defer close(run.ended)
	f.mu.Lock()
	f.runs = append(f.runs, run)
	f.mu.Unlock()
	select {
	case <-ctx.Done():
		return agent.Reply{}, &agent.Error{Problem: agent.Stopped}
	case d := <-run.done:
		return agent.Reply{Output: json.RawMessage(d.out), Session: "run-session"}, d.err
	}
}

func (r *fakeRun) reply(out map[string]any) {
	b, _ := json.Marshal(out)
	r.done <- struct {
		out string
		err error
	}{string(b), nil}
}

func (r *fakeRun) fail(p agent.Problem) {
	r.done <- struct {
		out string
		err error
	}{"", &agent.Error{Problem: p, Detail: "why"}}
}

type agentFixture struct {
	fixture
	runner *fakeRunner
	agents *Agents
}

// newAgentFixture has the demo plan with four more questions, 1.6 to 1.9, like 1.1.
func newAgentFixture(t *testing.T) agentFixture {
	md := demo
	for _, n := range []string{"1.6", "1.7", "1.8", "1.9"} {
		md = strings.Replace(md, "\n## Task Breakdown\n", "| "+n+" | **Decision:** Keep it? | ⬜ TODO | High | |\n\n## Task Breakdown\n", 1)
		md = strings.Replace(md, "\n## Blockers\n", "\n### Task "+n+" — Keep it?\n\n**Design**: Why.\n\n- A: Keep it. It stays.\n- B: Drop it. It goes.\n\nRecommendation: A.\n\n## Blockers\n", 1)
	}
	md = strings.Replace(md, "|\n\n| 1.6", "|\n| 1.6", 1)
	for _, n := range []string{"1.7", "1.8", "1.9"} {
		md = strings.Replace(md, "|\n\n| "+n, "|\n| "+n, 1)
	}
	st := newStore(t)
	st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "human"})
	doc, _, err := mdplan.Parse([]byte(md), "demo", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Save(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	f := &fakeRunner{}
	name := "claude-code"
	a := NewAgents(AgentConfig{
		Runner: f, Dir: t.TempDir(), Repos: []string{"github.com/acme/shop"},
		Change: store.Change{Actor: "agent", Agent: name, Command: "serve"}, By: plan.Comment{Actor: "agent", Agent: &name},
	})
	t.Cleanup(a.Close)
	return agentFixture{fixture{t, st, New(Config{Store: st, Agents: a})}, f, a}
}

func (f agentFixture) send(numbers ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	var qs []map[string]string
	for _, n := range numbers {
		qs = append(qs, map[string]string{"task": n, "updated_at": f.task(n).Question.UpdatedAt})
	}
	return f.sendBody(qs)
}

func (f agentFixture) sendBody(qs []map[string]string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"questions": qs})
	return f.post("/api/plans/demo/agent", string(body))
}

func (f agentFixture) clarify(numbers ...string) {
	f.t.Helper()
	for _, n := range numbers {
		if w := f.answer(n, "clarify", "What's it?"); w.Code != http.StatusOK {
			f.t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
}

// states are the plan's runs: "1.1 running, 1.6 waiting".
func (f agentFixture) states() string {
	f.t.Helper()
	var p PageAgent
	if err := json.Unmarshal(request(f.h, "GET", "/api/plans/demo/agent", "localhost").Body.Bytes(), &p); err != nil {
		f.t.Fatal(err)
	}
	var s []string
	for _, r := range p.Runs {
		line := r.Task + " " + r.State
		if r.Problem != "" {
			line += " " + string(r.Problem)
		}
		s = append(s, line)
	}
	return strings.Join(s, ", ")
}

func (f agentFixture) wait(want string) {
	f.t.Helper()
	got := ""
	for i := 0; i < 300; i++ {
		if got = f.states(); got == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("runs: %q, want %q", got, want)
}

// run waits for the nth run to start.
func (f agentFixture) run(n int) *fakeRun {
	f.t.Helper()
	for i := 0; i < 300; i++ {
		f.runner.mu.Lock()
		if len(f.runner.runs) > n {
			defer f.runner.mu.Unlock()
			return f.runner.runs[n]
		}
		f.runner.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("run %d didn't start", n)
	return nil
}

// runOf waits for the run of a question to start. Two start at once, in either order.
func (f agentFixture) runOf(number string) *fakeRun {
	f.t.Helper()
	for i := 0; i < 300; i++ {
		f.runner.mu.Lock()
		for _, r := range f.runner.runs {
			if strings.Contains(r.req.Prompt, "question "+number+" of") {
				f.runner.mu.Unlock()
				return r
			}
		}
		f.runner.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("no run for %s", number)
	return nil
}

// TestClarifyReadsFolders: a question's agent may read the folders of agents.read_dirs too, as every agent may
func TestClarifyReadsFolders(t *testing.T) {
	f := newAgentFixture(t)
	folder := t.TempDir()
	f.agents.ReadDirs = []string{folder}
	f.clarify("1.1")
	f.send("1.1")
	r := f.run(0)
	if !slices.Equal(r.req.Folders, []string{folder}) || !strings.Contains(r.req.Prompt, "# More folders you can read") {
		t.Errorf("Folders %v, prompt:\n%s", r.req.Folders, r.req.Prompt)
	}
	r.reply(map[string]any{"reply": "It's **the thing**."})
	f.wait("")
}

// TestMaterialChecksTheRunsCheckout: the plan's file is looked for in the checkout the agent reads, which for a plan of
// another repo isn't the server's.
func TestMaterialChecksTheRunsCheckout(t *testing.T) {
	doc, _, err := mdplan.Parse([]byte(demo), "demo", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	q := &doc.Blockers[0]
	other := t.TempDir()
	if err := os.MkdirAll(filepath.Join(other, "plans"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "plans", "demo.md"), []byte(demo), 0o600); err != nil {
		t.Fatal(err)
	}
	c := Config{Files: Files{Plans: "plans"}, Agents: &Agents{AgentConfig: AgentConfig{Dir: t.TempDir()}}}
	var b strings.Builder
	c.material(&b, doc, q, other)
	if !strings.Contains(b.String(), "The plan is in `plans/demo.md`") {
		t.Errorf("in the other checkout:\n%s", b.String())
	}
	b.Reset()
	c.material(&b, doc, q, c.Agents.Dir)
	if !strings.Contains(b.String(), "isn't in this checkout as a file") {
		t.Errorf("in the server's:\n%s", b.String())
	}
}

// TestClarify: the question stays as it was asked, stays the user's, and has the reply under what they wrote.
func TestClarify(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1")
	if got := f.task("1.1").Question.Submit; got != "clarify" {
		t.Errorf("submit %q", got)
	}
	w := f.send("1.1")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"refused":[]`) || !strings.Contains(w.Body.String(), `"state":"running"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r := f.run(0)
	for _, want := range []string{"What's it?", "Title: Keep it?", "- A: Keep `it` | all.", "Task 1.3: Build it (blocked)", "isn't in this checkout as a file", "This one stays, in the words it was asked in"} {
		if !strings.Contains(r.req.Prompt, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	if r.req.Dir != f.agents.Dir || !json.Valid([]byte(r.req.Schema)) {
		t.Errorf("dir %s, schema %s", r.req.Dir, r.req.Schema)
	}
	r.reply(map[string]any{"reply": "It's **the thing**."})
	f.wait("")

	// The stage names the agent's transcript.
	var kept string
	if err := f.st.DB().QueryRow(`SELECT claude_session FROM run_stages WHERE stage = 'drafting'`).Scan(&kept); err != nil || kept == "" || kept != r.req.ClaudeSession {
		t.Errorf("the stage's Claude session is %q, the agent's %q, %v", kept, r.req.ClaudeSession, err)
	}
	got := f.task("1.1")
	if got.Status != plan.StatusTodo || got.CommentsHTML != "" || got.Question.SentBack != "" || got.Question.Submit != "" || got.Question.BackgroundHTML != "<p>Why.</p>" {
		t.Errorf("%s %+v", got.Status, got.Question)
	}
	if held := f.task("1.3"); held.Status != plan.StatusBlocked {
		t.Errorf("1.3 is %s", held.Status)
	}
	all, short := f.comments()
	if short != "send_back: Clarify: What's it?\n> comment: It's **the thing**." {
		t.Fatalf("comments:\n%s", short)
	}
	if c := all[1]; c.Actor != "agent" || c.Agent == nil || *c.Agent != "claude-code" || c.Session == nil || *c.Session != "run-session" || c.StartedAt == nil || *c.StartedAt > c.CreatedAt {
		t.Errorf("the reply is from %+v", c)
	}
	if err := f.st.View(context.Background(), func(tx *store.Tx) error {
		changes, _, err := tx.Changes(context.Background(), string(all[0].PlanID))
		last, before := changes[len(changes)-1], changes[len(changes)-2]
		if last.Actor != "agent" || last.Command != "serve" || last.Session == nil || *last.Session != "run-session" || before.Actor != "user" {
			t.Errorf("the last changes: %+v, %+v", before, last)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.answer("1.1", "B", "")
	if _, short := f.comments(); !strings.HasSuffix(short, "\nanswer: B: Really drop it?") {
		t.Errorf("after the answer:\n%s", short)
	}
}

// TestClarifyAgain: sent back again, the next agent sees the first one's reply.
func TestClarifyAgain(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1")
	f.send("1.1")
	r := f.run(0)
	for _, want := range []string{"ask them whether to drop it", "posted under their comment"} {
		if !strings.Contains(r.req.Prompt, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	if strings.Contains(r.req.Prompt, "<thread>") {
		t.Error("a first send-back has no thread before it")
	}
	r.reply(map[string]any{"reply": "It's **the thing**."})
	f.wait("")

	got := f.task("1.1")
	if got.Question.SentBack != "" || got.Question.Submit != "" || got.Question.BackgroundHTML != "<p>Why.</p>" {
		t.Errorf("%+v", got.Question)
	}
	if _, short := f.comments(); short != "send_back: Clarify: What's it?\n> comment: It's **the thing**." {
		t.Fatalf("comments:\n%s", short)
	}

	if w := f.answer("1.1", "clarify", "And why?"); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.send("1.1")
	again := f.run(1)
	if !strings.Contains(again.req.Prompt, "<thread>") || !strings.Contains(again.req.Prompt, "It's **the thing**.") || !strings.Contains(again.req.Prompt, "And why?") {
		t.Errorf("the second prompt has no thread with the first reply:\n%s", again.req.Prompt)
	}
}

// TestBadReply: an agent that gives no reply changes nothing.
func TestBadReply(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1")
	f.send("1.1")
	f.run(0).reply(map[string]any{"reply": " "})
	f.wait("1.1 failed bad_reply")
	if d := f.agents.page(f.doc(), plan.StoredPlan{}, f.agents.Dir).Runs[0].Detail; !strings.Contains(d, "it has no reply") {
		t.Errorf("detail %q", d)
	}
	if got := f.task("1.1").Question; got.SentBack != "clarify" || got.Submit != "clarify" {
		t.Errorf("%+v", got)
	}
}

func (f fixture) doc() plan.Document {
	f.t.Helper()
	doc, err := f.st.Load(context.Background(), "demo")
	if err != nil {
		f.t.Fatal(err)
	}
	return doc
}

// edit changes a task as another command would.
func (f fixture) edit(number string, fn func(*plan.Task)) {
	f.t.Helper()
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		doc, err := tx.Load(context.Background(), "demo")
		if err != nil {
			return err
		}
		for i := range doc.Tasks {
			if doc.Tasks[i].Slug == number {
				fn(&doc.Tasks[i])
			}
		}
		_, err = tx.SaveByID(context.Background(), doc)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

// ask edits a question, as an agent would.
func (f fixture) ask(number string, fn func(*plan.Blocker)) {
	f.t.Helper()
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		doc, err := tx.Load(context.Background(), "demo")
		if err != nil {
			return err
		}
		fn(&doc.Blockers[slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Slug == number })])
		_, err = tx.SaveByID(context.Background(), doc)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

// TestChangedMeanwhile: what the user or another agent does during a run stays, and the reply isn't used.
func TestChangedMeanwhile(t *testing.T) {
	t.Run("answered on the page", func(t *testing.T) {
		f := newAgentFixture(t)
		f.clarify("1.1")
		f.send("1.1")
		r := f.run(0)
		w := f.answer("1.1", "B", "")
		if !strings.Contains(w.Body.String(), `"runs":[]`) {
			t.Error("the page still has the run")
		}
		<-r.ended // stopped
		f.wait("")
		if got := f.task("1.1"); got.CommentsHTML != "B: Really drop it?" || got.Question.BackgroundHTML != "<p>Why.</p>" {
			t.Errorf("%+v", got)
		}
		if _, short := f.comments(); short != "answer: B: Really drop it?" {
			t.Errorf("comments: %s", short)
		}
	})
	t.Run("put back by another agent", func(t *testing.T) {
		f := newAgentFixture(t)
		f.clarify("1.1")
		f.send("1.1")
		r := f.run(0)
		f.ask("1.1", func(b *plan.Blocker) { b.Outcome = nil })
		r.reply(map[string]any{"reply": "x"})
		f.wait("1.1 changed")
		if got := f.task("1.1").Question; got.BackgroundHTML != "<p>Why.</p>" || len(got.Replies) != 1 {
			t.Errorf("%+v", got)
		}
	})
	t.Run("changed while it waits", func(t *testing.T) {
		f := newAgentFixture(t)
		f.clarify("1.1", "1.6", "1.7")
		f.send("1.1", "1.6", "1.7")
		f.run(1)
		f.ask("1.7", func(b *plan.Blocker) { b.Outcome = nil })
		f.runOf("1.1").fail(agent.TooSlow)
		f.wait("1.1 failed too_slow, 1.6 running, 1.7 changed")
	})
}

// TestBatch: at most two at a time, and each question is refused, stopped or failed by itself.
func TestBatch(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1", "1.6", "1.7", "1.8")
	w := f.sendBody([]map[string]string{
		{"task": "1.1", "updated_at": f.task("1.1").Question.UpdatedAt},
		{"task": "1.6", "updated_at": "2026-01-01T00:00:00Z"},
		{"task": "1.7", "updated_at": f.task("1.7").Question.UpdatedAt},
		{"task": "1.8", "updated_at": f.task("1.8").Question.UpdatedAt},
		{"task": "1.9", "updated_at": f.task("1.9").Question.UpdatedAt},
		{"task": "1.3", "updated_at": "x"},
	})
	var sent struct {
		Refused []refused
		Page    Page
	}
	if err := json.Unmarshal(w.Body.Bytes(), &sent); err != nil || w.Code != http.StatusOK || len(sent.Refused) != 3 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for i, want := range []refused{{"1.6", "the question changed since this page showed it"}, {"1.9", "there's nothing here for an agent to do"}, {"1.3", "there's no question 1.3"}} {
		if sent.Refused[i] != want {
			t.Errorf("refused %+v, want %+v", sent.Refused[i], want)
		}
	}
	f.wait("1.1 running, 1.7 running, 1.8 waiting")
	f.run(1)

	f.send("1.1", "1.6") // 1.1 is under way, so it isn't started again
	f.wait("1.1 running, 1.6 waiting, 1.7 running, 1.8 waiting")

	stop := func(path string) {
		t.Helper()
		if w := request(f.h, "DELETE", "/api/plans/demo/agent"+path, "localhost"); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	stop("/1.6")
	stop("/1.1")
	f.wait("1.1 stopped, 1.6 stopped, 1.7 running, 1.8 running")
	if n := len(f.comments2()); n != 4 {
		t.Errorf("%d comments, want one for each question", n)
	}
	stop("")
	f.wait("1.1 stopped, 1.6 stopped, 1.7 stopped, 1.8 stopped")
	f.send("1.1")
	f.wait("1.1 running, 1.6 stopped, 1.7 stopped, 1.8 stopped")
	if w := request(f.h, "DELETE", "/api/plans/demo/agent/9.9", "localhost"); w.Code != http.StatusNotFound {
		t.Errorf("no such task: %d", w.Code)
	}
	if w := request(f.h, "DELETE", "/api/plans/nope/agent", "localhost"); w.Code != http.StatusNotFound {
		t.Errorf("no such plan: %d", w.Code)
	}
	if w := request(f.h, "GET", "/api/plans/nope/agent", "localhost"); w.Code != http.StatusNotFound {
		t.Errorf("no such plan: %d", w.Code)
	}
}

func (f fixture) comments2() []plan.Comment { all, _ := f.comments(); return all }

// TestSentAgain: a question that changed in some other way while an agent works on it gets a new run when it's
// sent again, and the old one ends.
func TestSentAgain(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1")
	f.send("1.1")
	old := f.run(0)
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		doc, _, err := tx.LoadUpdated(context.Background(), "demo")
		if err != nil {
			return err
		}
		for i := range doc.Blockers {
			if doc.Blockers[i].Slug == "1.1" {
				why := "Clarify: something else"
				doc.Blockers[i].Outcome = &why
			}
		}
		_, err = tx.SaveByID(context.Background(), doc)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.send("1.1")
	if again := f.run(1); again == old || !strings.Contains(again.req.Prompt, "something else") {
		t.Errorf("the new run: %q", again.req.Prompt)
	}
	f.wait("1.1 running")
}

// TestWholeBatchFails: not logged in and the usage limit are no better for the next question.
func TestWholeBatchFails(t *testing.T) {
	for _, p := range []agent.Problem{agent.NotLoggedIn, agent.UsageLimit} {
		f := newAgentFixture(t)
		f.clarify("1.1", "1.6", "1.7", "1.8")
		f.send("1.1", "1.6", "1.7", "1.8")
		f.runOf("1.6")
		f.runOf("1.1").fail(p)
		f.wait("1.1 failed " + string(p) + ", 1.6 running, 1.7 failed " + string(p) + ", 1.8 failed " + string(p))
	}
}

// TestAgentsOff: where no agent can be started, the page says why, and what's sent comes back to the user as failed,
// with the reason, so that nothing waits for an owner that doesn't exist.
func TestAgentsOff(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1")
	off := func(why, where string) {
		t.Helper()
		var p Page
		if err := json.Unmarshal(request(f.h, "GET", "/api/plans/demo", "localhost").Body.Bytes(), &p); err != nil || p.Agent.Off != why || p.Agent.Where != where {
			t.Errorf("off %q %q, %v; want %q %q", p.Agent.Off, p.Agent.Where, err, why, where)
		}
		if w := f.send("1.1"); why != "" && (w.Code != http.StatusOK || f.task("1.1").Question.Status != "open" || f.task("1.1").Question.Step != "failed") {
			t.Errorf("%s: %d %s", why, w.Code, w.Body)
		}
	}
	f.runner.none = true
	off("not_installed", "")
	f.runner.none = false
	f.agents.Dir = ""
	off("no_checkout", "")
	f.runner.none = true
	off("no_checkout", "")
	f.runner.none = false
	f.agents.Dir = t.TempDir()
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		return tx.SetPlanOrigin(context.Background(), f.docID(), "github.com/acme/other", "main", "~/code/other")
	}); err != nil {
		t.Fatal(err)
	}
	off("other_repo", "~/code/other")
	if f.states() != "1.1 failed machine" {
		t.Errorf("runs: %s", f.states())
	}
	f.h = New(Config{Store: f.st})
	off("not_installed", "")
}

func (f fixture) docID() string { return f.doc().Plan.ID }

// TestAgentRefusals: what isn't a batch from gad's own page starts nothing.
func TestAgentRefusals(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1")
	body := `{"questions": [{"task": "1.1", "updated_at": "` + f.task("1.1").Question.UpdatedAt + `"}]}`
	other := header{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}
	if w := f.post("/api/plans/demo/agent", body, other); w.Code != http.StatusForbidden {
		t.Errorf("another site: %d", w.Code)
	}
	if w := f.post("/api/plans/demo/agent", `{"questions": []}`); w.Code != http.StatusBadRequest {
		t.Errorf("empty: %d", w.Code)
	}
	if w := f.post("/api/plans/nope/agent", body); w.Code != http.StatusNotFound {
		t.Errorf("no plan: %d %s", w.Code, w.Body)
	}
	r := httptest.NewRequest("DELETE", "/api/plans/demo/agent", nil)
	r.Host = "localhost"
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("another site stops: %d", w.Code)
	}
	if f.states() != "" {
		t.Errorf("runs: %s", f.states())
	}
	// An approval that needs changes is for an agent that can make them: sending it starts none here.
	f.ask("1.1", func(b *plan.Blocker) { s := plan.MarkChanges + " Bigger"; b.Outcome = &s })
	if got := f.task("1.1").Question.Submit; got != "changes" {
		t.Errorf("changes: submit %q", got)
	}
}

// TestClarifyOtherwise: a question that was sent back some other way than on the page gets its comment with the batch.
func TestClarifyOtherwise(t *testing.T) {
	f := newAgentFixture(t)
	f.ask("1.1", func(b *plan.Blocker) { s := plan.MarkClarify + " Why?"; b.Outcome = &s })
	if w := f.send("1.1"); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.run(0).reply(map[string]any{"reply": "So."})
	f.wait("")
	if _, short := f.comments(); short != "send_back: Clarify: Why?\n> comment: So." {
		t.Errorf("comments:\n%s", short)
	}
}

// TestClose stops what runs, and starts nothing more.
func TestClose(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1", "1.6", "1.7")
	f.send("1.1", "1.6", "1.7")
	a, b := f.run(0), f.run(1)
	f.agents.Close()
	<-a.ended
	<-b.ended
	f.agents.start(asked{plan: "p", id: "t"}, func(context.Context, string) error { t.Error("started"); return errors.New("x") })
	if n := len(f.runner.runs); n != 2 {
		t.Errorf("%d runs", n)
	}
}

// TestClarifyWaiting: a question that can't be answered yet can be sent back, and is answered while it waits.
func TestClarifyWaiting(t *testing.T) {
	f := newAgentFixture(t)
	if w := f.answer("1.4", "reset", ""); w.Code != http.StatusConflict {
		t.Errorf("nothing to reset: %d", w.Code)
	}
	f.clarify("1.4")
	if got := f.task("1.4"); got.Status != plan.StatusBlocked || got.Question.SentBack != "clarify" || got.Question.Submit != "clarify" {
		t.Fatalf("%s %+v", got.Status, got.Question)
	}
	for _, option := range []string{"Approve", "new", "Request changes"} {
		if w := f.answer("1.4", option, "x"); w.Code != http.StatusConflict {
			t.Errorf("%s: %d", option, w.Code)
		}
	}
	if w := f.answer("1.4", "reset", ""); w.Code != http.StatusOK || f.task("1.4").Status != plan.StatusBlocked || f.task("1.4").CommentsHTML != "" {
		t.Errorf("reset: %d %+v", w.Code, f.task("1.4"))
	}
	f.clarify("1.4")
	f.send("1.4")
	f.run(0).reply(map[string]any{"reply": "So."})
	f.wait("")
	if got := f.task("1.4"); got.Status != plan.StatusBlocked || got.CommentsHTML != "" || got.Question.BackgroundHTML != "<p>Look at it.</p>" || len(got.WaitsOn) != 1 {
		t.Errorf("%s %+v", got.Status, got.Question)
	}
}

// TestAgentLog: a batch is logged with its number of blockers, and each of its runs when it starts and when it
// ends, whichever way, all with the ID of the request that sent it.
func TestAgentLog(t *testing.T) {
	f := newAgentFixture(t)
	var buf bytes.Buffer // slog writes one line at a time, and it's read only after Close
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	f.agents.Log = log
	f.h = New(Config{Store: f.st, Agents: f.agents, Log: log})
	f.clarify("1.1", "1.6", "1.7", "1.8")
	ids := map[string]string{}
	sent := func(name string, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		ids[w.Header().Get("X-Request-Id")] = name
	}
	sent("first", f.send("1.1", "1.6", "1.7", "1.8", "1.9")) // 1.9 has nothing to send
	ok, bad := f.runOf("1.1"), f.runOf("1.6")
	sent("second", f.send("1.1"))
	request(f.h, "DELETE", "/api/plans/demo/agent/1.8", "localhost") // it never started
	ok.reply(map[string]any{"reply": "So."})
	f.wait("1.6 running, 1.7 running, 1.8 stopped")
	bad.fail(agent.TooSlow)
	f.wait("1.6 failed too_slow, 1.7 running, 1.8 stopped")
	f.runOf("1.7")
	f.agents.Close()

	got := map[string]int{}
	for _, text := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var l map[string]any
		if err := json.Unmarshal([]byte(text), &l); err != nil {
			t.Fatal(err)
		}
		id, _ := l["request_id"].(string)
		under, _ := l["under_way"].(string)
		_, timed := l["duration_ms"]
		switch l["msg"] {
		case "Blockers submitted":
			got[fmt.Sprintf("%s: %v blockers, %v sent (%v), %v refused", ids[id], l["blockers"], l["sent"], l["tasks"], l["refused"])]++
		case "Agent request sent":
			got[fmt.Sprintf("%s: %v %v started", ids[id], l["kind"], l["task"])]++
		case "Agent request skipped":
			got[fmt.Sprintf("%s: %v skipped for %s", ids[id], l["task"], ids[under])]++
		case "Agent response received", "Agent request failed", "Agent request stopped":
			got[fmt.Sprintf("%s: %v: %v %v %v %v %v %v", ids[id], l["msg"], l["task"], l["level"], l["state"], l["problem"], l["detail"], timed)]++
		}
	}
	want := []string{
		"first: 5 blockers, 4 sent (1.1,1.6,1.7,1.8), 1 refused",
		"first: clarify 1.1 started", "first: clarify 1.6 started", "first: clarify 1.7 started",
		"second: 1 blockers, 1 sent (1.1), 0 refused", "second: 1.1 skipped for first",
		"first: Agent request stopped: 1.8 INFO stopped <nil> <nil> false", "first: Agent response received: 1.1 INFO done <nil> <nil> true",
		"first: Agent request failed: 1.6 ERROR failed too_slow why true", "first: Agent request stopped: 1.7 INFO stopped <nil> <nil> true",
	}
	for _, w := range want {
		if got[w] != 1 {
			t.Errorf("%d lines for %q", got[w], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("logged %v", got)
	}
}

// TestAgentsDrain: before a restart, what's running finishes and is saved, and nothing else starts.
func TestAgentsDrain(t *testing.T) {
	f := newAgentFixture(t)
	f.clarify("1.1", "1.6", "1.7", "1.8")
	f.send("1.1", "1.6", "1.7")
	f.agents.Drain()
	f.send("1.8")
	if got := f.states(); !strings.Contains(got, "1.1 running") || !strings.Contains(got, "1.6 running") || !strings.Contains(got, "1.7 failed") || !strings.Contains(got, "1.8 failed") {
		t.Errorf("drained: %s", got)
	}
	if n := f.agents.Running(); n != 2 {
		t.Errorf("%d running, want 2", n)
	}
	f.agents.Resume()
	f.send("1.8")
	if got := f.states(); !strings.Contains(got, "1.8 waiting") {
		t.Errorf("resumed: %s", got)
	}
}

// TestUpgradedMeanwhile: a server whose database a newer gad has upgraded saves nothing, and says why.
func TestUpgradedMeanwhile(t *testing.T) {
	f := newAgentFixture(t)
	if _, err := f.st.DB().Exec(`INSERT INTO goose_db_version (version_id, is_applied) VALUES (999, 1)`); err != nil {
		t.Fatal(err)
	}
	if w := f.answer("1.1", "clarify", "What's it?"); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "A newer gad has upgraded the database") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if got := f.task("1.1"); got.Question.Submit != "" {
		t.Errorf("saved it all the same: %+v", got.Question)
	}
}

// TestRunsWaitForADaemonsOnThePlan: a review or Other run here waits while a client daemon has one of its plan, and
// a daemon's waits for one here (Config.poll); a clarify run waits for neither.
func TestRunsWaitForADaemonsOnThePlan(t *testing.T) {
	a := &Agents{runs: map[runKey]*run{}}
	review := &run{asked: asked{plan: "p", id: "b1", what: mdplan.SubmitReview}}
	clarify := &run{asked: asked{plan: "p", id: "b2", what: mdplan.SubmitClarify}}
	a.setRemote(map[string]bool{"p": true})
	if !a.reviewing(review) || a.reviewing(clarify) {
		t.Errorf("with the daemon's: review waits %v, clarify waits %v", a.reviewing(review), a.reviewing(clarify))
	}
	a.setRemote(nil)
	if a.reviewing(review) {
		t.Error("the review still waits after the daemon's ended")
	}
	if a.busyOn("p") {
		t.Error("busy with nothing running")
	}
	review.state = runRunning
	a.runs[review.key()] = review
	if !a.busyOn("p") || a.busyOn("q") {
		t.Errorf("busy on p %v, on q %v", a.busyOn("p"), a.busyOn("q"))
	}
}
