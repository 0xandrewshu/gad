package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gad/internal/agent"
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
	f.status("1", store.RequestWaiting)
	p := f.requestPage("1")
	if len(p.Issues) != 2 || p.Open != 2 {
		t.Fatalf("issues: %+v", p)
	}
	one, two := p.Issues[0].ID, p.Issues[1].ID
	if w := f.post("/api/requests/1/submit", `{}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "2 are open: Dependabot; Stray files") {
		t.Errorf("submit with none answered: %d %s", w.Code, w.Body)
	}
	if code, p, _ := f.answerIssue("1", one, `{"option": "B", "comment": "Not  yet."}`); code != http.StatusOK || p.Issues[0].Answer.Body != "B: Wait. Not yet." || p.Open != 1 {
		t.Errorf("answer: %d %+v", code, p.Issues[0].Answer)
	}
	if code, p, _ := f.answerIssue("1", one, `{"option": "A"}`); code != http.StatusOK || p.Issues[0].Answer.Body != "A: Close anyway." || len(p.Comments) != 3 {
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
	f.status("1", store.RequestWaiting)
	if p := f.requestPage("1"); len(p.Issues) != 3 || p.Open != 1 || p.Request.Proposal == nil {
		t.Errorf("a new issue: %+v", p)
	}

	// A cancelled request takes no answers, and doesn't go back.
	f.addPlan("two")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "two")
	f.checkQueued()
	f.runFor("2").reply(map[string]any{"summary": "", "checks": []any{asking("Which?")}, "changes": []any{}})
	f.status("2", store.RequestWaiting)
	issue := f.requestPage("2").Issues[0].ID
	if err := f.st.Update(t.Context(), func(tx *store.Tx) error {
		_, err := tx.SetRequestStatus(t.Context(), "2", store.RequestCancelled, "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if code, _, msg := f.answerIssue("2", issue, `{"option": "A"}`); code != http.StatusConflict || !strings.Contains(msg, "cancelled") {
		t.Errorf("cancelled, answer: %d %s", code, msg)
	}
	if w := f.post("/api/requests/2/submit", `{}`); w.Code != http.StatusConflict {
		t.Errorf("cancelled, submit: %d", w.Code)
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
	if w := f.post("/api/requests", `{"kind": "spin_off", "plans": ["three"], "tasks": ["1.3"]}`); w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"task_slug":"1.3"`) {
		t.Errorf("spin off: %d %s", w.Code, w.Body)
	}
	if version() == before {
		t.Error("the version didn't change")
	}
	var plans struct{ Plans []ListedPlan }
	_ = json.Unmarshal(request(f.h, "GET", "/api/plans", "localhost").Body.Bytes(), &plans)
	for _, p := range plans.Plans {
		if p.Slug == "demo" && (p.Request == nil || p.Request.Slug != "1" || p.Request.Status != store.RequestQueued) {
			t.Errorf("demo's request: %+v", p.Request)
		}
	}

	f.checkQueued()
	f.runFor("1").fail(agent.Failed)
	f.status("1", store.RequestFailed)
	f.runFor("2").reply(map[string]any{"summary": "", "checks": []any{asking("A"), asking("B")}, "changes": []any{}})
	f.status("2", store.RequestWaiting)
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
	if w := f.post("/api/requests/1/retry", `{}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"queued"`) || !strings.Contains(w.Body.String(), `"error":null`) {
		t.Errorf("retry: %d %s", w.Code, w.Body)
	}
	if w := f.post("/api/requests/2/cancel", `{}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"cancelled"`) {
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
