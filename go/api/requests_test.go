package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gad/internal/agent"
	"gad/internal/plan"
	"gad/internal/store"
)

func asking(title string) map[string]any {
	return map[string]any{"title": title, "verdict": "ask", "evidence": "x", "question": map[string]any{
		"why": "It matters.", "options": []any{map[string]any{"key": "A", "text": "Close anyway"}, map[string]any{"key": "B", "text": "Wait."}}, "recommendation": "B",
	}}
}

func (f agentFixture) requestPage(n string) RequestPage {
	f.t.Helper()
	var p RequestPage
	if err := json.Unmarshal(request(f.h, "GET", "/api/requests/"+n, "localhost").Body.Bytes(), &p); err != nil {
		f.t.Fatal(err)
	}
	return p
}

// answerIssue posts an answer and returns the status and the page, or the error.
func (f agentFixture) answerIssue(n, id, body string, hs ...header) (int, RequestPage, string) {
	f.t.Helper()
	w := f.post("/api/requests/"+n+"/issues/"+id+"/answer", body, hs...)
	var p RequestPage
	var e struct{ Error string }
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	_ = json.Unmarshal(w.Body.Bytes(), &e)
	return w.Code, p, e.Error
}

// TestIssues: a check's questions are answered one by one, an answer can change, the request goes back to the agent only
// once each has an answer, the second check gets the answers and can ask something new, and a cancelled request takes
// no answers.
func TestIssues(t *testing.T) {
	f := newAgentFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.checkQueued()
	first := f.runFor("1")
	first.reply(map[string]any{"summary": "", "checks": []any{asking("Dependabot"), asking("Stray files")}, "changes": []any{}})
	f.status("1", "open/questions")
	p := f.requestPage("1")
	if len(p.Issues) != 2 || p.Open != 2 {
		t.Fatalf("issues: %+v", p)
	}
	one, two := p.Issues[0].ID, p.Issues[1].ID
	if w := f.post("/api/requests/1/submit", `{}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "2 are open: B1 Dependabot; B2 Stray files") {
		t.Errorf("submit with none answered: %d %s", w.Code, w.Body)
	}
	if code, p, _ := f.answerIssue("1", one, `{"option": "B", "comment": "Not  yet."}`); code != http.StatusOK || p.Issues[0].Answer.Body != "B: Wait. Not yet." || p.Open != 1 {
		t.Errorf("answer: %d %+v", code, p.Issues[0].Answer)
	}
	if code, p, _ := f.answerIssue("1", one, `{"option": "A"}`); code != http.StatusOK || p.Issues[0].Answer.Body != "A: Close anyway." || len(p.Comments) != 0 || p.Issues[0].Slug != "B1" {
		t.Errorf("a changed answer: %d %+v", code, p)
	}
	for body, want := range map[string]int{`{"option": "C"}`: http.StatusBadRequest, `{"comment": " "}`: http.StatusConflict} {
		if code, _, _ := f.answerIssue("1", two, body); code != want {
			t.Errorf("%s: %d, want %d", body, code, want)
		}
	}
	if code, _, _ := f.answerIssue("1", "nope", `{"comment": "x"}`); code != http.StatusNotFound {
		t.Errorf("no such issue: %d", code)
	}
	if code, _, _ := f.answerIssue("1", two, `{"comment": "Delete them."}`, header{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}); code != http.StatusForbidden {
		t.Errorf("another website: %d", code)
	}
	if code, p, _ := f.answerIssue("1", two, `{"comment": "Delete them."}`); code != http.StatusOK || p.Open != 0 {
		t.Errorf("free answer: %d %+v", code, p)
	}

	if w := f.post("/api/requests/1/submit", `{}`); w.Code != http.StatusOK {
		t.Fatalf("submit: %d %s", w.Code, w.Body)
	}
	f.checkQueued()
	second := f.runFor("1")
	for second == first {
		second = f.runFor("1")
	}
	if !strings.Contains(second.req.Prompt, "The user's answer: A: Close anyway.") || !strings.Contains(second.req.Prompt, "The user's answer: Delete them.") {
		t.Errorf("the second check doesn't have the answers:\n%s", second.req.Prompt)
	}
	second.reply(map[string]any{"summary": "", "checks": []any{fine, asking("A new branch")}, "changes": []any{}})
	f.status("1", "open/questions")
	if p := f.requestPage("1"); len(p.Issues) != 3 || p.Open != 1 || p.Request.Proposal == nil {
		t.Errorf("a new issue: %+v", p)
	}

	// A cancelled request takes no answers, and doesn't go back.
	f.addPlan("two")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "two")
	f.checkQueued()
	f.runFor("2").reply(map[string]any{"summary": "", "checks": []any{asking("Which?")}, "changes": []any{}})
	f.status("2", "open/questions")
	issue := f.requestPage("2").Issues[0].ID
	if err := f.st.Update(t.Context(), func(tx *store.Tx) error {
		_, err := tx.CancelRequest(t.Context(), "2")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if code, _, msg := f.answerIssue("2", issue, `{"option": "A"}`); code != http.StatusConflict || !strings.Contains(msg, "dropped") {
		t.Errorf("cancelled, answer: %d %s", code, msg)
	}
	if w := f.post("/api/requests/2/submit", `{}`); w.Code != http.StatusConflict {
		t.Errorf("cancelled, submit: %d", w.Code)
	}
	// Reopening is by the API, mechanical: only the status moves, back to the user's turn, with nothing queued.
	if w := f.post("/api/requests/2/reopen", `{}`); w.Code != http.StatusOK {
		t.Errorf("reopened: %d %s", w.Code, w.Body)
	}
	f.status("2", "open/reopened")
	if w := f.post("/api/requests/2/reopen", `{}`); w.Code != http.StatusConflict {
		t.Errorf("reopened one that is open: %d", w.Code)
	}
	if w := request(f.h, "GET", "/api/requests/9", "localhost"); w.Code != http.StatusNotFound {
		t.Errorf("no request: %d", w.Code)
	}
}

// TestRequestsFromThePage: the Plans page makes requests, the list counts issues, a failed one is tried again, one is
// cancelled, the plans list shows a plan's open request, and the version changes with a request.
func TestRequestsFromThePage(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	version := func() string {
		var v struct{ Changes string }
		_ = json.Unmarshal(request(f.h, "GET", "/api/version", "localhost").Body.Bytes(), &v)
		return v.Changes
	}
	before := version()
	for _, slug := range []string{"demo", "two"} {
		if w := f.post("/api/requests", `{"kind": "close", "plans": ["`+slug+`"], "body": " Done. ", "check_only": true}`); w.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", slug, w.Code, w.Body)
		}
	}
	if w := f.post("/api/requests", `{"kind": "close", "plans": ["demo"]}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "open request already") {
		t.Errorf("a second request: %d %s", w.Code, w.Body)
	}
	f.addPlan("three")
	for body, want := range map[string]int{
		`{"kind": "close", "plans": ["nope"]}`:                       http.StatusNotFound,
		`{"kind": "spin_off", "plans": ["three"], "tasks": ["9.9"]}`: http.StatusNotFound,
		`{"kind": "fly", "plans": ["three"]}`:                        http.StatusConflict,
	} {
		if w := f.post("/api/requests", body); w.Code != want {
			t.Errorf("%s: %d, want %d: %s", body, w.Code, want, w.Body)
		}
	}
	if w := f.post("/api/requests", `{"kind": "spin_off", "plans": ["three"], "tasks": ["1.3"]}`); w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `Tasks to spin off: 1.3`) {
		t.Errorf("spin off: %d %s", w.Code, w.Body)
	}
	if version() == before {
		t.Error("the version didn't change")
	}
	var plans struct{ Plans []ListedPlan }
	_ = json.Unmarshal(request(f.h, "GET", "/api/plans", "localhost").Body.Bytes(), &plans)
	for _, p := range plans.Plans {
		if p.Slug == "demo" && (p.Request == nil || p.Request.Slug != "1" || p.Request.Status != store.StatusReview) {
			t.Errorf("demo's request: %+v", p.Request)
		}
	}

	f.checkQueued()
	f.runFor("1").fail(agent.Failed)
	f.status("1", "open/failed")
	f.runFor("2").reply(map[string]any{"summary": "", "checks": []any{asking("A"), asking("B")}, "changes": []any{}})
	f.status("2", "open/questions")
	var list struct{ Requests []ListedRequest }
	_ = json.Unmarshal(request(f.h, "GET", "/api/requests", "localhost").Body.Bytes(), &list)
	if r := list.Requests[1]; r.Slug != "2" || r.Issues != 2 || r.Open != 2 || r.UndoneBy != "" {
		t.Errorf("listed: %+v", r)
	}
	was := version()
	if code, _, msg := f.answerIssue("2", f.requestPage("2").Issues[0].ID, `{"option": "A"}`); code != http.StatusOK {
		t.Fatalf("answer: %d %s", code, msg)
	}
	if version() == was {
		t.Error("an answer didn't change the version, so the list on the page wouldn't show it")
	}
	if w := f.post("/api/requests/2/retry", `{}`); w.Code != http.StatusConflict {
		t.Errorf("retry one that didn't fail: %d", w.Code)
	}
	if w := f.post("/api/requests/1/retry", `{}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"review","step":"queued"`) || !strings.Contains(w.Body.String(), `"error":null`) {
		t.Errorf("retry: %d %s", w.Code, w.Body)
	}
	if w := f.post("/api/requests/2/cancel", `{}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"dropped"`) {
		t.Errorf("cancel: %d %s", w.Code, w.Body)
	}
	if w := f.post("/api/requests/2/cancel", `{}`); w.Code != http.StatusConflict {
		t.Errorf("cancel again: %d", w.Code)
	}
	if w := f.post("/api/requests/9/cancel", `{}`); w.Code != http.StatusNotFound {
		t.Errorf("cancel none: %d", w.Code)
	}
	if w := f.post("/api/requests", `{"kind": "close", "plans": ["two"]}`, header{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}); w.Code != http.StatusForbidden {
		t.Errorf("another website: %d", w.Code)
	}
}

// TestRequestBlockers: a request's blockers are answered, sent back and commented on like a plan's; the next check takes
// up the ones sent back; and gad carries nothing out while one is open.
func TestRequestBlockers(t *testing.T) {
	f := newAgentFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.checkQueued()
	first := f.runFor("1")
	first.reply(map[string]any{
		"summary": "", "checks": []any{asking("Dependabot"), asking("Stray files")},
		"changes": []any{map[string]any{"op": "plan_status", "plan": "demo", "status": "completed"}},
	})
	f.status("1", "open/questions")
	page := func(w *httptest.ResponseRecorder) RequestPage {
		t.Helper()
		var p RequestPage
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := page(f.post("/api/requests/1/blockers/B1/comments", `{"body": "Which alerts?"}`))
	if b := p.Blockers[0]; b.Slug != "B1" || b.Kind != "user_question" || len(b.Thread) != 1 || b.Thread[0].Body != "Which alerts?" || b.Status != store.StatusOpen {
		t.Errorf("a comment: %+v", b)
	}
	p = page(f.post("/api/requests/1/blockers/B2/send_back", `{"comment": "What files?"}`))
	if b := p.Blockers[1]; b.Status != store.StatusReady || b.ResolvedAt != nil {
		t.Errorf("sent back: %+v", b)
	}
	p = page(f.post("/api/requests/1/blockers/B1/answer", `{"option": "A"}`))
	if b := p.Blockers[0]; b.Status != store.StatusReady || b.Outcome == nil || *b.Outcome != "A: Close anyway." {
		t.Errorf("answered: %+v", b)
	}
	for path, want := range map[string]int{
		"/api/requests/1/blockers/B9/answer":    http.StatusNotFound,
		"/api/requests/9/blockers/B1/answer":    http.StatusNotFound,
		"/api/requests/1/blockers/B2/send_back": http.StatusConflict, // no words
		"/api/requests/1/blockers/B2/comments":  http.StatusBadRequest,
	} {
		if w := f.post(path, `{}`); w.Code != want {
			t.Errorf("%s: %d, want %d: %s", path, w.Code, want, w.Body)
		}
	}
	// B2 was sent back, so the request can go back: the next check takes B2 up, and asks again if it must.
	if w := f.post("/api/requests/1/submit", `{}`); w.Code != http.StatusOK {
		t.Fatalf("submit: %d %s", w.Code, w.Body)
	}
	f.checkQueued()
	run := f.runFor("1")
	for run == first {
		run = f.runFor("1")
	}
	// The agent files an action of its own as it checks: the request waits for it, and nothing is carried out.
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		_, err := tx.AddRequestBlocker(context.Background(), "1", store.NewRequestBlocker{Kind: plan.BlockerAction, Title: "Merge PR #12"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	run.reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{map[string]any{"op": "plan_status", "plan": "demo", "status": "completed"}}})
	f.status("1", "open/questions")
	p = f.requestPage("1")
	if p.Blockers[1].Status != store.StatusDone || p.Blockers[2].Slug != "B3" || p.Blockers[2].Status != store.StatusOpen {
		t.Errorf("after the second check: %+v", p.Blockers)
	}
	err = f.st.Update(context.Background(), func(tx *store.Tx) error { _, err := tx.CarryOut(context.Background(), "1"); return err })
	if err == nil || !strings.Contains(err.Error(), "with nothing to carry out") {
		t.Errorf("carried out while B3 is open: %v", err)
	}
}

// TestConversation: the user's message on a request gets an agent's answer, as a reply to it; one that comes during a
// check waits for the check to end; and the agent gets the conversation so far.
func TestConversation(t *testing.T) {
	f := newAgentFixture(t)
	f.agents.Author = agent.Model{Name: "claude-opus-5-5", Effort: "high"}
	f.newRequest(store.NewRequest{Kind: store.RequestClose, CheckOnly: true}, "demo")
	f.checkQueued()
	check := f.runFor("1")
	f.status("1", "review/checking")
	if w := f.post("/api/requests/1/comments", `{"body": "Is 1.2 really done?"}`); w.Code != http.StatusCreated {
		t.Fatalf("comment: %d %s", w.Code, w.Body)
	}
	f.checkQueued() // the check isn't stopped, and no reply starts during it
	f.runner.mu.Lock()
	runs := len(f.runner.runs)
	f.runner.mu.Unlock()
	if runs != 1 {
		t.Errorf("%d runs during the check, want 1", runs)
	}
	check.reply(map[string]any{"summary": "Done.", "checks": []any{fine}, "changes": []any{}})
	f.status("1", "done/unchanged")

	f.checkQueued()
	var reply *fakeRun
	for range 300 {
		f.runner.mu.Lock()
		if len(f.runner.runs) > 1 {
			reply = f.runner.runs[1]
		}
		f.runner.mu.Unlock()
		if reply != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if reply == nil {
		t.Fatal("no reply started")
	}
	if want := (agent.Model{Name: "claude-opus-5-5", Effort: "high"}); reply.req.Model != want {
		t.Errorf("the reply runs as %+v", reply.req.Model)
	}
	if reply.req.Schema != replySchema || !strings.Contains(reply.req.Prompt, "The user, ") || !strings.Contains(reply.req.Prompt, "Is 1.2 really done?") ||
		!strings.Contains(reply.req.Prompt, "# Plan demo") {
		t.Errorf("prompt:\n%s", reply.req.Prompt)
	}
	reply.reply(map[string]any{"reply": "Yes: abc123 has it."})
	var said []plan.Comment
	for range 300 {
		said = f.requestPage("1").Comments
		if n := len(said); n > 0 && said[n-1].Actor == "agent" && said[n-1].Kind == plan.CommentPlain {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	n := len(said)
	if n < 2 || said[n-1].Body != "Yes: abc123 has it." || string(said[n-1].ParentID) != said[0].ID || said[0].Actor != "user" {
		t.Fatalf("conversation: %+v", said)
	}
	f.checkQueued() // answered: nothing more
	f.runner.mu.Lock()
	runs = len(f.runner.runs)
	f.runner.mu.Unlock()
	if runs != 2 {
		t.Errorf("%d runs after the answer, want 2", runs)
	}
	for body, want := range map[string]int{`{"body": " "}`: http.StatusBadRequest, `{}`: http.StatusBadRequest} {
		if w := f.post("/api/requests/1/comments", body); w.Code != want {
			t.Errorf("%s: %d, want %d", body, w.Code, want)
		}
	}
	if w := f.post("/api/requests/9/comments", `{"body": "x"}`); w.Code != http.StatusNotFound {
		t.Errorf("no request: %d", w.Code)
	}
}

// TestDrafts: a draft keeps the agent's changes until the user applies or discards them, and one whose plan changed since
// the check is applied by checking it again.
func TestDrafts(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.addPlan("three")
	// seen is the body that applies or discards the drafts a page showed: the request's updated_at.
	seen := func(slug string) string {
		r, _ := f.requestNow(slug)
		return `{"updated_at": "` + r.UpdatedAt + `"}`
	}
	draft := func(slug, plan string) {
		t.Helper()
		f.newRequest(store.NewRequest{Kind: store.RequestUpdate, CheckOnly: true, Body: new("Mark 1.3 done.")}, plan)
		f.checkQueued()
		f.runFor(slug).reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{change("task_status", "task", plan+":1.3", "status", "completed")}})
		if r := f.status(slug, "open/draft"); !r.Drafted() {
			t.Fatalf("not a draft: %+v", r)
		}
	}
	draft("1", "demo")
	if taskStatus(f.load("demo"), "1.3") == plan.StatusCompleted {
		t.Fatal("a draft changed the plan")
	}
	// Apply, discard and cancel act on the drafts the page showed: without its updated_at, or with an older one (another
	// check put new drafts in their place), nothing changes.
	for body, want := range map[string]int{`{}`: http.StatusBadRequest, `{"updated_at": "2000-01-01T00:00:00.000000Z"}`: http.StatusConflict} {
		for _, what := range []string{"apply", "discard", "cancel"} {
			if w := f.post("/api/requests/1/"+what, body); w.Code != want {
				t.Errorf("%s %s: %d %s, want %d", what, body, w.Code, w.Body, want)
			}
		}
	}
	if r := f.status("1", "open/draft"); !r.Drafted() || taskStatus(f.load("demo"), "1.3") == plan.StatusCompleted {
		t.Fatalf("a refused apply, discard or cancel changed something: %+v", r)
	}
	if w := f.post("/api/requests/1/apply", seen("1")); w.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	if r := f.status("1", store.StatusDone); r.Drafted() || taskStatus(f.load("demo"), "1.3") != plan.StatusCompleted {
		t.Errorf("after apply: %+v", r)
	}
	if w := f.post("/api/requests/1/apply", seen("1")); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "no drafts to apply") {
		t.Errorf("apply again: %d %s", w.Code, w.Body)
	}

	draft("2", "two")
	if w := f.post("/api/requests/2/discard", seen("2")); w.Code != http.StatusOK {
		t.Fatalf("discard: %d %s", w.Code, w.Body)
	}
	r, said := f.requestNow("2")
	if r.Status != store.StatusDropped || r.Proposal != nil || taskStatus(f.load("two"), "1.3") == plan.StatusCompleted ||
		!strings.Contains(strings.Join(said, "\n"), "The drafts were discarded") {
		t.Errorf("after discard: %+v %q", r, said)
	}
	if w := f.post("/api/requests/2/discard", seen("2")); w.Code != http.StatusConflict {
		t.Errorf("discard again: %d", w.Code)
	}

	draft("3", "three")
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		doc, err := tx.Load(context.Background(), "three")
		if err != nil {
			return err
		}
		doc.Tasks[0].Title += " (edited)"
		_, err = tx.SaveByID(context.Background(), doc)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if w := f.post("/api/requests/3/apply", seen("3")); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "check it again") {
		t.Errorf("apply after a change: %d %s", w.Code, w.Body)
	}
	if r := f.status("3", "open/draft"); !r.Drafted() || taskStatus(f.load("three"), "1.3") == plan.StatusCompleted {
		t.Errorf("a refused apply changed something: %+v", r)
	}
	if w := f.post("/api/requests/3/retry", `{}`); w.Code != http.StatusOK {
		t.Errorf("check again: %d %s", w.Code, w.Body)
	}
	f.status("3", "review/queued")
}

// TestRequestPageSummary: the page has the Summary's counts and lead line, the messages newest first, the blockers by
// group with the open ones of its plan outside it, and the artifacts with its plan.
func TestRequestPageSummary(t *testing.T) {
	f := newAgentFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestUpdate, CheckOnly: true, Body: new("Mark 1.3 done.")}, "demo")
	f.checkQueued()
	f.runFor("1").reply(map[string]any{
		"summary": "Drafted one change.", "checks": []any{
			map[string]any{"title": "Keep 1.5?", "verdict": "ask", "evidence": "x", "question": map[string]any{
				"why": "W.", "options": []any{map[string]any{"key": "A", "text": "Keep"}, map[string]any{"key": "B", "text": "Drop"}}, "recommendation": "A",
			}},
		}, "changes": []any{change("task_status", "task", "demo:1.3", "status", "completed")},
		"notes": []any{map[string]any{"title": "What changes, plan by plan", "text": "x"}},
	})
	f.status("1", "open/questions")
	if w := f.post("/api/requests/1/comments", `{"body": "Why?"}`); w.Code != http.StatusCreated {
		t.Fatalf("comment: %d", w.Code)
	}
	p := f.requestPage("1")
	if p.Counts != (RequestCounts{DraftPlans: 1, Blockers: 1, Messages: 3, Artifacts: 2}) {
		t.Errorf("counts: %+v", p.Counts)
	}
	if p.Lead != "The drafts are ready. Answer the 1 blocker, then apply them." {
		t.Errorf("lead: %q", p.Lead)
	}
	var said []string
	for _, m := range p.Messages {
		said = append(said, m.Title+": "+m.Body)
	}
	if strings.Join(said, " | ") != "You wrote: Why? | An agent wrote: Drafted one change. | You asked: Mark 1.3 done." {
		t.Errorf("messages: %q", said)
	}
	var groups []string
	for _, g := range p.Groups {
		var bs []string
		for _, b := range g.Blockers {
			bs = append(bs, strings.TrimPrefix(b.Plan+":", ":")+b.Slug)
		}
		groups = append(groups, g.Title+" "+strings.Join(bs, ","))
	}
	if len(groups) != 2 || groups[0] != "Ready for you B1" || !strings.HasPrefix(groups[1], "Outside this request demo:") {
		t.Errorf("groups: %q", groups)
	}
	if len(p.Artifacts) != 2 || p.Artifacts[0].Label != "Note 1" || p.Artifacts[1].Kind != "plan" || p.Artifacts[1].About != "The request is about it. Draft: 1 change" {
		t.Errorf("artifacts: %+v", p.Artifacts)
	}
	// A plan renamed since opens at its new slug.
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		doc, err := tx.LoadByID(context.Background(), f.docID())
		if err != nil {
			return err
		}
		doc.Plan.Slug = "demo-renamed"
		_, err = tx.SaveByID(context.Background(), doc)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if a := f.requestPage("1").Artifacts; a[1].Target != "demo-renamed" {
		t.Errorf("renamed: %+v", a[1])
	}
}

// TestDraftPlans: a new_plan counts for the plan it makes, and a move_task for both its plans.
func TestDraftPlans(t *testing.T) {
	for _, tc := range []struct {
		changes string
		want    map[string]int
	}{
		{`[{"op":"new_plan","slug":"next","title":"Next"}]`, map[string]int{"next": 1}},
		{`[{"op":"new_plan","title":"Next steps"}]`, map[string]int{"next-steps": 1}},
		{`[{"op":"move_task","task":"demo:1.2","to_plan":"next"}]`, map[string]int{"demo": 1, "next": 1}},
		{`[{"op":"task_status","task":"demo:1.2"},{"op":"note","plan":"demo"}]`, map[string]int{"demo": 2}},
	} {
		if got := draftPlans(json.RawMessage(`{"changes":` + tc.changes + `}`)); !maps.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.changes, got, tc.want)
		}
	}
}

// TestRequestNote: a request's note is served with its text as HTML, and the messages have theirs.
func TestRequestNote(t *testing.T) {
	f := newAgentFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestGeneral, CheckOnly: true, Body: new("Explain **1.3**.")}, "demo")
	f.checkQueued()
	f.runFor("1").reply(map[string]any{
		"summary": "", "checks": []any{fine}, "changes": []any{},
		"notes": []any{map[string]any{"title": "Why", "text": "## demo\n\n```diff\n-old\n+new\n```"}},
	})
	f.status("1", "done/unchanged")
	w := request(f.h, "GET", "/api/requests/1/artifacts/note-1", "localhost")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `\u003ch2\u003edemo`) || !strings.Contains(w.Body.String(), "language-diff") {
		t.Errorf("note: %d %s", w.Code, w.Body)
	}
	if w := request(f.h, "GET", "/api/requests/1/artifacts/Note%201", "localhost"); w.Code != http.StatusOK {
		t.Errorf("by label: %d", w.Code)
	}
	if w := request(f.h, "GET", "/api/requests/1/artifacts/note-9", "localhost"); w.Code != http.StatusNotFound {
		t.Errorf("no note: %d", w.Code)
	}
	if m := f.requestPage("1").Messages; !strings.Contains(m[len(m)-1].HTML, "<strong>1.3</strong>") {
		t.Errorf("message html: %+v", m)
	}
	// The agent that answers a message reads the note's text.
	if w := f.post("/api/requests/1/comments", `{"body": "What does Note 1 change?"}`); w.Code != http.StatusCreated {
		t.Fatalf("comment: %d %s", w.Code, w.Body)
	}
	f.checkQueued()
	if r := f.run(1); !strings.Contains(r.req.Prompt, "## Note 1: Why\n\n<note>\n## demo") || !strings.Contains(r.req.Prompt, "+new") {
		t.Errorf("prompt:\n%s", r.req.Prompt)
	}
}

// TestRemoveRequestPlan: the page takes a plan off a request, and then neither the request's page nor the Plans page has
// the link.
func TestRemoveRequestPlan(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	if w := f.post("/api/requests", `{"kind": "update", "plans": ["demo", "two"], "body": "Tidy up."}`); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := f.post("/api/requests/1/plans/demo/remove", `{}`); w.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
	p := f.requestPage("1")
	if len(p.Request.Plans) != 1 || p.Request.Plans[0].PlanSlug != "two" {
		t.Errorf("the request's plans: %+v", p.Request.Plans)
	}
	for _, a := range p.Artifacts {
		if a.Kind == "plan" && a.Target == "demo" {
			t.Errorf("the page still lists demo: %+v", a)
		}
	}
	var plans struct{ Plans []ListedPlan }
	_ = json.Unmarshal(request(f.h, "GET", "/api/plans", "localhost").Body.Bytes(), &plans)
	for _, x := range plans.Plans {
		if x.Slug == "demo" && x.Request != nil {
			t.Errorf("demo still has a request: %+v", x.Request)
		}
	}
	for path, want := range map[string]int{
		"/api/requests/1/plans/demo/remove": http.StatusConflict,
		"/api/requests/9/plans/two/remove":  http.StatusNotFound,
	} {
		if w := f.post(path, `{}`); w.Code != want {
			t.Errorf("%s: %d, want %d: %s", path, w.Code, want, w.Body)
		}
	}
}
