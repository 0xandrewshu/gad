package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

const demo = `# Demo

Do it.

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------------|
|| **Phase 1: First** ||||
| 1.1 | **Decision:** Keep it? | ⬜ TODO | High | |
| 1.2 | **Decision:** Which version? | ⬜ TODO | High | |
| 1.3 | Build it | 🚫 Blocked | Medium | |
| 1.4 | **Decision:** Approve it? | 🚫 Blocked | High | |
| 1.5 | Ship it | 🚫 Blocked | Medium | |

## Task Breakdown

### Task 1.1 — Keep it?

**Design**: Why.

- A: Keep ` + "`it`" + ` | all. It stays. Cost: space.
- B: Really drop it?

Recommendation: A.

### Task 1.4 — Approve it?

**Design**: Look at it.

- Approve: it ships.
- Request changes: say what.

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|
| 1.3 | 1.1 | task | | open |
| 1.4 | 1.3 | task | | open |
| 1.5 | user | user | say ` + "`yes`" + ` | open |

## Links

| From | Kind | To | Note |
|------|------|----|------|
`

type fixture struct {
	t  *testing.T
	st *store.Store
	h  http.Handler
}

func newFixture(t *testing.T) fixture {
	st := newStore(t)
	st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "human"})
	doc, _, err := mdplan.Parse([]byte(demo), "demo", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Save(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	return fixture{t, st, New(Config{Store: st})}
}

func (f fixture) page() mdplan.Page {
	f.t.Helper()
	var p mdplan.Page
	if err := json.Unmarshal(request(f.h, "GET", "/api/plans/demo", "localhost").Body.Bytes(), &p); err != nil {
		f.t.Fatal(err)
	}
	return p
}

// stored is the question with the number.
func stored(doc plan.Document, number string) plan.Blocker {
	return doc.Blockers[slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Slug == number })]
}

func (f fixture) task(number string) mdplan.PageTask { f.t.Helper(); return findTask(f.page(), number) }

type header map[string]string

func (f fixture) post(path, body string, hs ...header) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Host = "127.0.0.1:8989"
	r.Header.Set("Content-Type", "application/json")
	for _, h := range hs {
		for k, v := range h {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

// answer sends an answer to a decision, as read now.
func (f fixture) answer(number, option, note string) *httptest.ResponseRecorder {
	f.t.Helper()
	at := ""
	if q := f.task(number).Question; q != nil {
		at = q.UpdatedAt
	}
	body, _ := json.Marshal(map[string]string{"option": option, "note": note, "updated_at": at})
	return f.post("/api/plans/demo/questions/"+number+"/answer", string(body))
}

// closeIt resolves a replied question or action, as its review would.
func (f fixture) closeIt(number string) {
	f.t.Helper()
	ctx := context.Background()
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		for i := range doc.Blockers {
			if b := &doc.Blockers[i]; b.Slug == number && b.Kind.OnUser() {
				now := tx.Now()
				b.ResolvedAt = &now
			}
		}
		_, err = tx.SaveByID(ctx, doc)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

func TestAnswer(t *testing.T) {
	for _, tc := range []struct{ name, number, option, note, want string }{
		{"an option", "1.1", "A", "", "A: Keep `it` | all"},
		{"with a note", "1.1", "A", " but\n\nonly  <b>now</b> ", "A: Keep `it` | all. but only <b>now</b>"},
		{"a name that ends itself", "1.1", "B", "Yes", "B: Really drop it? Yes"},
		{"another option", "1.1", "new", "Rename it", "New option: Rename it"},
		{"no options", "1.2", "", "Done, v1.2", "Done, v1.2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			w := f.answer(tc.number, tc.option, tc.note)
			var sent mdplan.Page
			if err := json.Unmarshal(w.Body.Bytes(), &sent); err != nil || w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			doc, err := f.st.Load(context.Background(), "demo")
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range doc.Blockers {
				if b.Slug == tc.number && (b.ResolvedAt != nil || b.Outcome == nil || *b.Outcome != tc.want) {
					t.Errorf("stored %+v; want %q", b, tc.want)
				}
			}
			if got := findTask(sent, tc.number); got.Status != plan.StatusCompleted || got.Question.Status != "ready" || strings.Contains(got.CommentsHTML, "<b>") {
				t.Errorf("sent %s, %s", got.Status, got.CommentsHTML)
			}
			saved := findTask(sent, tc.number).Question.Answer
			if note := strings.Join(strings.Fields(tc.note), " "); saved == nil || *saved != (mdplan.PageAnswer{Option: tc.option, Note: note}) {
				t.Errorf("read back as %+v", saved)
			}
			if got := findTask(sent, "1.3").Status; got != plan.StatusBlocked { // until a review closes it
				t.Errorf("1.3 is %s, want blocked", got)
			}
		})
	}
}

// TestAnswerKeepsComments: the page that a save sends back has the question's comments too.
func TestAnswerKeepsComments(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	doc, _, err := f.st.LoadUpdated(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.AddComment(ctx, plan.Comment{BlockerID: plan.NullID(stored(doc, "1.1").ID), Kind: plan.CommentPlain, Actor: "agent", Body: "Hi"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.task("1.1").Question.Replies; len(got) != 1 || got[0].BodyHTML != "<p>Hi</p>\n" && got[0].BodyHTML != "<p>Hi</p>" {
		t.Fatalf("GET: %+v", got)
	}
	var p mdplan.Page
	if err := json.Unmarshal(f.answer("1.1", "A", "").Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if got := findTask(p, "1.1").Question.Replies; len(got) != 2 || got[0].Kind != plan.CommentPlain {
		t.Errorf("after an answer: %+v", got)
	}
}

// TestAnswerChange: a second answer replaces the first, and both are recorded as the user's.
func TestAnswerChange(t *testing.T) {
	f := newFixture(t)
	for _, option := range []string{"A", "B"} {
		if w := f.answer("1.1", option, ""); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if got := f.task("1.1"); got.Status != plan.StatusCompleted || got.CommentsHTML != "B: Really drop it?" {
		t.Errorf("%s, %s", got.Status, got.CommentsHTML)
	}
	err := f.st.View(context.Background(), func(tx *store.Tx) error {
		doc, err := tx.Load(context.Background(), "demo")
		if err != nil {
			return err
		}
		changes, _, err := tx.Changes(context.Background(), doc.Plan.ID)
		last := changes[len(changes)-1]
		if len(changes) != 3 || last.Actor != "user" || last.Command != "serve" || last.Session == nil || *last.Session != "human" {
			t.Errorf("%d changes, the last %+v", len(changes), last)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// An answer that a task has started on is only replaced by someone who knows that it has.
func TestAnswerStarted(t *testing.T) {
	for _, status := range []plan.Status{plan.StatusInProgress, plan.StatusCompleted} {
		f := newFixture(t)
		f.answer("1.1", "A", "")
		f.closeIt("1.1")
		err := f.st.Update(context.Background(), func(tx *store.Tx) error {
			doc, err := tx.Load(context.Background(), "demo")
			if err != nil {
				return err
			}
			for i := range doc.Tasks {
				if doc.Tasks[i].Slug == "1.3" {
					doc.Tasks[i].Status = status
				}
			}
			_, err = tx.SaveByID(context.Background(), doc)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, option := range []string{"B", "clarify", "reset"} {
			if w := f.answer("1.1", option, ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Task 1.3 relies on the answer") {
				t.Errorf("%s, %s: %d %.200s", status, option, w.Code, w.Body)
			}
		}
		if got := f.task("1.1"); got.CommentsHTML != "A: Keep <code>it</code> | all" {
			t.Errorf("%s: %s", status, got.CommentsHTML)
		}
		body := `{"option": "B", "updated_at": "` + f.task("1.1").Question.UpdatedAt + `", "started": ["1.3"]}`
		if w := f.post("/api/plans/demo/questions/1.1/answer", body); w.Code != http.StatusOK {
			t.Errorf("%s, known: %d %.200s", status, w.Code, w.Body)
		}
	}
}

// TestReset: the question is open again, as if it had never been answered, and holds up its tasks.
func TestReset(t *testing.T) {
	for _, tc := range []struct{ name, option, note string }{{"an answer", "A", "now"}, {"sent back", "clarify", ""}, {"nothing saved", "", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if tc.option != "" {
				f.answer("1.1", tc.option, tc.note)
			}
			if w := f.answer("1.1", "reset", "ignored"); w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			got, held := f.task("1.1"), f.task("1.3")
			if got.Status != plan.StatusTodo || got.CommentsHTML != "" || got.Question.Answer != nil || got.Question.SentBack != "" {
				t.Errorf("%+v %+v", got, got.Question)
			}
			if held.Status != plan.StatusBlocked || len(held.WaitsOn) != 1 {
				t.Errorf("1.3: %s, %+v", held.Status, held.WaitsOn)
			}
		})
	}
}

// TestRefusals: each one says why, and leaves the database as it was.
func TestRefusals(t *testing.T) {
	f := newFixture(t)
	at, bl := f.task("1.1").Question.UpdatedAt, f.task("1.5").WaitsOn[0]
	const q = "/api/plans/demo/questions/1.1/answer"
	ok := `{"option": "A", "updated_at": "` + at + `"}`
	outcome := "/api/plans/demo/blockers/" + bl.ID + "/outcome"
	for _, tc := range []struct {
		name, path, body string
		header           header
		code             int
		want             string
	}{
		{"stale", q, `{"option": "A", "updated_at": "2026-01-01T00:00:00Z"}`, nil, 409, "the question changed since this page showed it"},
		{"no updated_at", q, `{"option": "A"}`, nil, 400, "updated_at is required"},
		{"no option", q, `{"note": "x", "updated_at": "` + at + `"}`, nil, 400, "pick an option"},
		{"unknown option", q, `{"option": "C", "updated_at": "` + at + `"}`, nil, 400, `no option \"C\"`},
		{"new with no note", q, `{"option": "new", "note": " \n", "updated_at": "` + at + `"}`, nil, 400, "describe your option"},
		{"blocked", "/api/plans/demo/questions/1.4/answer", `{"option": "Approve", "updated_at": "` + f.task("1.4").Question.UpdatedAt + `"}`, nil, 409, "can't be answered yet"},
		{"no options and no note", "/api/plans/demo/questions/1.2/answer", `{"updated_at": "` + f.task("1.2").Question.UpdatedAt + `"}`, nil, 400, "write an answer"},
		{"not a question", "/api/plans/demo/questions/1.3/answer", ok, nil, 404, "no question 1.3"},
		{"no plan", "/api/plans/nope/questions/1.1/answer", ok, nil, 404, "no plan"},
		{"not JSON", q, "option=A", nil, 400, "invalid body"},
		{"two values", q, ok + ok, nil, 400, "invalid body"},
		{"unknown field", q, `{"status": "completed"}`, nil, 400, "invalid body"},
		{"too long", q, `{"note": "` + strings.Repeat("x", maxBody) + `"}`, nil, 413, "at most 64 KB"},
		{"a form", q, ok, header{"Content-Type": "text/plain"}, 415, "application/json"},
		{"another site", q, ok, header{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, 403, "its own page"},
		{"another port", q, ok, header{"Sec-Fetch-Site": "same-site", "Origin": "http://127.0.0.1:9999"}, 403, "its own page"},
		{"an old browser on another site", q, ok, header{"Origin": "https://evil.example"}, 403, "its own page"},
		{"a sandboxed page", q, ok, header{"Origin": "null"}, 403, "its own page"},
		{"stale blocker", outcome, `{"outcome": "yes", "updated_at": "x"}`, nil, 409, "the blocker changed"},
		{"no outcome", outcome, `{"updated_at": "` + bl.UpdatedAt + `"}`, nil, 400, "write an answer"},
		{"a blocker on a task", "/api/plans/demo/blockers/" + f.task("1.3").WaitsOn[0].ID + "/outcome", `{"outcome": "yes", "updated_at": "x"}`, nil, 404, "that waits on you"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := request(f.h, "GET", "/api/plans/demo", "localhost").Body.String()
			w := f.post(tc.path, tc.body, tc.header)
			if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.want) {
				t.Errorf("%d %.300s; want %d with %q", w.Code, w.Body, tc.code, tc.want)
			}
			if tc.code == 409 && !strings.Contains(w.Body.String(), `"slug":"demo","title":"Demo","title_html":`) {
				t.Errorf("a conflict without the page: %.200s", w.Body)
			}
			if after := request(f.h, "GET", "/api/plans/demo", "localhost").Body.String(); after != before {
				t.Error("the plan changed")
			}
		})
	}
}

// TestConflictPage: a conflict's page is the plan as it is, with its agents' state, created_time and updated_at as a
// read gives them.
func TestConflictPage(t *testing.T) {
	f := newAgentFixture(t)
	f.agents.Checkout = func(context.Context, *store.Tx, plan.StoredPlan) string { return f.agents.Dir }
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		return tx.SetPlanOrigin(context.Background(), f.docID(), "github.com/acme/other", "main", "~/code/other")
	}); err != nil {
		t.Fatal(err)
	}
	var read Page
	if err := json.Unmarshal(request(f.h, "GET", "/api/plans/demo", "localhost").Body.Bytes(), &read); err != nil {
		t.Fatal(err)
	}
	w := f.post("/api/plans/demo/questions/1.1/answer", `{"option": "A", "updated_at": "2026-01-01T00:00:00Z"}`)
	var got struct{ Page Page }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusConflict {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got.Page.Agent.Off != "" || read.Agent.Off != "" {
		t.Errorf("off %q, a read's %q: want one that can start", got.Page.Agent.Off, read.Agent.Off)
	}
	if read.CreatedTime == nil || got.Page.CreatedTime == nil || *got.Page.CreatedTime != *read.CreatedTime || got.Page.UpdatedAt != read.UpdatedAt {
		t.Errorf("created %v updated %s, a read's %v %s", got.Page.CreatedTime, got.Page.UpdatedAt, read.CreatedTime, read.UpdatedAt)
	}
}

// TestSavePageUpdated: a save's page has the time of that change as updated_at.
func TestSavePageUpdated(t *testing.T) {
	f := newFixture(t)
	var before, after Page
	if err := json.Unmarshal(request(f.h, "GET", "/api/plans/demo", "localhost").Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	w := f.answer("1.1", "A", "")
	if err := json.Unmarshal(w.Body.Bytes(), &after); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if after.UpdatedAt <= before.UpdatedAt {
		t.Errorf("updated_at %s, before %s", after.UpdatedAt, before.UpdatedAt)
	}
}

// TestProxy: the proxy of ui/dev.js sends gad its own Host, but the browser's Origin.
func TestProxy(t *testing.T) {
	f := newFixture(t)
	w := f.post("/api/plans/demo/questions/1.1/answer", `{"option": "A", "updated_at": "`+f.task("1.1").Question.UpdatedAt+`"}`,
		header{"Origin": "http://127.0.0.1:5000", "Sec-Fetch-Site": "same-origin"})
	if w.Code != http.StatusOK {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestOutcome(t *testing.T) {
	f := newFixture(t)
	bl := f.task("1.5").WaitsOn[0]
	body := `{"outcome": "Yes,\nship it", "updated_at": "` + bl.UpdatedAt + `"}`
	w := f.post("/api/plans/demo/blockers/"+bl.ID+"/outcome", body)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	task := f.task("1.5")
	if task.Status != plan.StatusBlocked || len(task.Log) != 0 || f.page().Actions[0].Status != "ready" {
		t.Errorf("%+v", task)
	}
	if all, got := f.comments(); got != "answer: Yes, ship it" || string(all[0].BlockerID) != bl.ID {
		t.Errorf("comments: %s", got)
	}
	if w := f.post("/api/plans/demo/blockers/"+bl.ID+"/outcome", body); w.Code != http.StatusConflict {
		t.Errorf("twice: %d %s", w.Code, w.Body)
	}
}

// TestActionTakenBack: a finished action stays on the page, and can be taken back until a task has started on it.
func TestActionTakenBack(t *testing.T) {
	f := newFixture(t)
	id := f.task("1.5").WaitsOn[0].ID
	action := func() mdplan.PageAction { return f.page().Actions[0] }
	send := func(body string) *httptest.ResponseRecorder {
		return f.post("/api/plans/demo/blockers/"+id+"/outcome", body+`, "updated_at": "`+action().UpdatedAt+`"}`)
	}
	if w := send(`{"reset": true`); w.Code != http.StatusConflict || action().State != mdplan.ActionOpen {
		t.Errorf("an open one: %d %s", w.Code, action().State)
	}
	// Twice, since a Work Log line that stays would make the task look started the second time.
	for range 2 {
		if w := send(`{"outcome": "Released as ` + "`1.4`" + `"`); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if a := action(); a.State != mdplan.ActionDone || a.OutcomeHTML != "Released as <code>1.4</code>" || a.DoneAt == "" || len(a.Holds) != 1 || a.Status != "ready" || a.Submit != "review" || f.task("1.5").Status != plan.StatusBlocked {
			t.Fatalf("done: %+v, and 1.5 is %s", a, f.task("1.5").Status)
		}
		if w := send(`{"reset": true`); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		held := f.task("1.5")
		if _, short := f.comments(); action().State != mdplan.ActionOpen || held.Status != plan.StatusBlocked || len(held.Log) != 0 || short != "" {
			t.Fatalf("taken back: %+v, comments %q, %+v", action(), short, held)
		}
	}
	send(`{"outcome": "yes"`)
	f.closeIt(action().Number)
	f.edit("1.5", func(t *plan.Task) { t.Status = plan.StatusInProgress })
	if w := send(`{"reset": true`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Task 1.5 waited for this, and has started") {
		t.Errorf("after a start: %d %.200s", w.Code, w.Body)
	}
}

// TestActionDropped: one that nobody needs anymore says why, and isn't the user's to take back.
func TestActionDropped(t *testing.T) {
	f := newFixture(t)
	id := f.task("1.5").WaitsOn[0].ID
	f.ask(f.page().Actions[0].Number, func(b *plan.Blocker) {
		why, at := "Dropped: no release", "2026-12-04T10:00:00.000000Z"
		b.Outcome, b.ResolvedAt = &why, &at
	})
	a := f.page().Actions[0]
	if a.State != mdplan.ActionDropped || a.OutcomeHTML != "no release" {
		t.Errorf("%+v", a)
	}
	if w := f.post("/api/plans/demo/blockers/"+id+"/outcome", `{"reset": true, "updated_at": "`+a.UpdatedAt+`"}`); w.Code != http.StatusConflict {
		t.Errorf("%d", w.Code)
	}
}

// TestSendBack: a question sent back stays open, with why in its comments, until it's answered.
func TestSendBack(t *testing.T) {
	for _, tc := range []struct{ name, option, note, kind, want string }{
		{"with a comment", "clarify", "What's `it`?\nWaits on 1.2", "clarify", "What's <code>it</code>? Waits on 1.2"},
		{"without", "clarify", "", "clarify", "the question is unclear"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if w := f.answer("1.1", tc.option, tc.note); w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			got := f.task("1.1")
			if got.Status != plan.StatusTodo || got.Question.SentBack != tc.kind || got.Question.SentBackHTML != tc.want {
				t.Errorf("%s, %s %q", got.Status, got.Question.SentBack, got.Question.SentBackHTML)
			}
			if held := f.task("1.3"); held.Status != plan.StatusBlocked || len(held.WaitsOn) != 1 {
				t.Errorf("1.3: %s, %+v", held.Status, held.WaitsOn)
			}
			if w := f.answer("1.1", "A", ""); w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if got := f.task("1.1"); got.Status != plan.StatusCompleted || got.Question.SentBack != "" || got.Question.Status != "ready" {
				t.Errorf("answered: %+v", got)
			}
		})
	}
}

// TestRequestChanges: an approval that asks for changes isn't given yet, so what waits on it waits.
func TestRequestChanges(t *testing.T) {
	f := newFixture(t)
	f.answer("1.1", "A", "")
	f.closeIt("1.1")
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		doc, err := tx.Load(context.Background(), "demo")
		if err != nil {
			return err
		}
		for i := range doc.Tasks {
			if doc.Tasks[i].Slug == "1.3" {
				doc.Tasks[i].Status = plan.StatusCompleted
			}
		}
		_, err = tx.SaveByID(context.Background(), doc)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if w := f.answer("1.4", "Request changes", ""); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "say what to change") {
		t.Errorf("no comment: %d %s", w.Code, w.Body)
	}
	if w := f.answer("1.4", "Request changes", "Bigger"); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := f.task("1.4"); got.Status != plan.StatusTodo || got.Question.SentBack != "changes" || got.Question.SentBackHTML != "Bigger" {
		t.Errorf("%s %+v", got.Status, got.Question)
	}
	if w := f.answer("1.4", "Approve", ""); w.Code != http.StatusOK || f.task("1.4").CommentsHTML != "Approve" {
		t.Errorf("approved: %d, %s", w.Code, f.task("1.4").CommentsHTML)
	}
}

// TestRequest: what the user asks for about a blocker outside the plan is a task for an agent, one for
// each thing waited for, until they take it back.
func TestRequest(t *testing.T) {
	f := newFixture(t)
	outside := func() mdplan.PageWaitOn {
		for _, w := range f.task("1.3").WaitsOn {
			if w.Kind == plan.BlockerExternal {
				return w
			}
		}
		t.Fatal("no external blocker")
		return mdplan.PageWaitOn{}
	}
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		doc, err := tx.Load(context.Background(), "demo")
		if err != nil {
			return err
		}
		for _, number := range []string{"1.3", "1.5"} {
			for _, task := range doc.Tasks {
				if task.Slug == number {
					doc.Blockers = append(doc.Blockers, plan.Blocker{ID: plan.NewID(), PlanID: doc.Plan.ID, TaskID: plan.NullID(task.ID), Kind: plan.BlockerExternal, Title: "`v2` | out"})
				}
			}
		}
		_, err = tx.SaveByID(context.Background(), doc)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	askFrom := func(w mdplan.PageWaitOn, option, note string) *httptest.ResponseRecorder {
		in := map[string]string{"option": option, "note": note, "updated_at": w.UpdatedAt}
		if w.Request != nil {
			in["request_updated_at"] = w.Request.UpdatedAt
		}
		body, _ := json.Marshal(in)
		return f.post("/api/plans/demo/blockers/"+w.ID+"/request", string(body))
	}
	ask := func(option, note string) *httptest.ResponseRecorder { return askFrom(outside(), option, note) }
	tasks := len(pageTasks(f.page()))

	for _, tc := range []struct{ option, note, title string }{
		{"check", "", "Check now: v2 | out"},
		{"clarify", "what's\n v2?", "Clarify: v2 | out"},
		{"new", "Use v1", "New option: v2 | out"},
	} {
		if w := ask(tc.option, tc.note); w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", tc.option, w.Code, w.Body)
		}
		want := mdplan.PageRequest{Task: "1.6", Status: plan.StatusTodo, Option: tc.option, Note: strings.Join(strings.Fields(tc.note), " ")}
		got := outside().Request
		if got != nil && got.UpdatedAt != "" {
			want.UpdatedAt = got.UpdatedAt
		}
		if got == nil || got.UpdatedAt == "" || *got != want {
			t.Errorf("%s: read back as %+v", tc.option, got)
		}
		if got := f.task("1.6"); got.Title != tc.title || got.Priority != plan.PriorityHigh || len(got.Breakdown) != 1 || len(pageTasks(f.page())) != tasks+1 {
			t.Errorf("%s: %+v", tc.option, got)
		}
		if f.task("1.5").WaitsOn[1].Request == nil {
			t.Errorf("%s: 1.5 waits for the same, and has no request", tc.option)
		}
	}
	doc, err := f.st.Load(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	md := mdplan.Render(doc)
	for _, want := range []string{"Task 1.3 (Build it), Task 1.5 (Ship it)", "The user wrote: Use v1", "Task 1.6 — New option: `v2` | out"} {
		if !strings.Contains(string(md), want) {
			t.Errorf("no %q in the markdown", want)
		}
	}
	if strings.Contains(string(md), "Check now") {
		t.Error("an old title is left in the markdown")
	}

	// A page from before the request, or from before it changed, can't add a second one or undo the change.
	none, old := outside(), outside()
	none.Request = nil
	ask("new", "Use v1.1")
	for _, stale := range []mdplan.PageWaitOn{none, old} {
		for _, option := range []string{"check", "reset"} {
			if w := askFrom(stale, option, ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "what you asked an agent") {
				t.Errorf("stale %s: %d %.200s", option, w.Code, w.Body)
			}
		}
	}
	if got := outside().Request; got == nil || got.Note != "Use v1.1" || len(pageTasks(f.page())) != tasks+1 {
		t.Errorf("after the stale ones: %+v", got)
	}

	if w := ask("new", " "); w.Code != http.StatusBadRequest {
		t.Errorf("no note: %d %s", w.Code, w.Body)
	}
	if w := ask("other", ""); w.Code != http.StatusBadRequest {
		t.Errorf("unknown: %d %s", w.Code, w.Body)
	}
	if w := f.post("/api/plans/demo/blockers/"+f.task("1.3").WaitsOn[0].ID+"/request", `{"option": "check", "updated_at": "x"}`); w.Code != http.StatusNotFound {
		t.Errorf("a blocker inside the plan: %d %s", w.Code, w.Body)
	}
	// A file linked to the request stays in the plan without it.
	err = f.st.Update(context.Background(), func(tx *store.Tx) error {
		doc, err := tx.Load(context.Background(), "demo")
		if err != nil {
			return err
		}
		for _, task := range doc.Tasks {
			if task.Slug == "1.6" {
				doc.Artifacts = append(doc.Artifacts, plan.Artifact{ID: plan.NewID(), PlanID: doc.Plan.ID, Slug: "note-1", Kind: plan.ArtifactNote, Title: "A note", Target: "notes/a.md", TaskIDs: []string{task.ID}})
			}
		}
		_, err = tx.SaveByID(context.Background(), doc)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if w := ask("reset", ""); w.Code != http.StatusOK || outside().Request != nil || len(pageTasks(f.page())) != tasks || len(f.page().Artifacts) != 1 {
		t.Errorf("reset: %d %s", w.Code, w.Body)
	}

	// One that an agent has started on stays as it is, and one that's done makes way for the next.
	set := func(status plan.Status) {
		err := f.st.Update(context.Background(), func(tx *store.Tx) error {
			doc, err := tx.Load(context.Background(), "demo")
			if err != nil {
				return err
			}
			for i := range doc.Tasks {
				if doc.Tasks[i].Slug == "1.6" {
					doc.Tasks[i].Status = status
				}
			}
			_, err = tx.SaveByID(context.Background(), doc)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	ask("check", "")
	set(plan.StatusInProgress)
	if w := ask("reset", ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "started") {
		t.Errorf("started: %d %s", w.Code, w.Body)
	}
	set(plan.StatusCompleted)
	if got := outside().Request; got == nil || got.Status != plan.StatusCompleted {
		t.Errorf("done: %+v", got)
	}
	if w := ask("check", "again"); w.Code != http.StatusOK || outside().Request.Task != "1.7" {
		t.Errorf("again: %d %+v", w.Code, outside().Request)
	}
}

// comments are the plan's, as "kind: body", with ">" before a reply.
func (f fixture) comments() (all []plan.Comment, short string) {
	f.t.Helper()
	ctx := context.Background()
	if err := f.st.View(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err == nil {
			all, err = tx.Comments(ctx, doc.Plan.ID)
		}
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	var s []string
	for _, c := range all {
		line := string(c.Kind) + ": " + c.Body
		if c.ParentID != "" {
			line = "> " + line
		}
		s = append(s, line)
	}
	return all, strings.Join(s, "\n")
}

// TestAnswerThread: what the user writes on a question is a comment, which changes with the answer until
// someone replies to it, and stays after that.
func TestAnswerThread(t *testing.T) {
	fine := plan.VerdictFine
	for _, tc := range []struct {
		name  string
		steps string // options to send, in order; "reply" is an agent's reply to the newest comment
		want  string
		shown int // the comments that the page shows at the top level
	}{
		{"a first answer", "A", "answer: A: Keep `it` | all", 1},
		{"changed", "A B", "answer: B: Really drop it?", 1},
		{"sent back after an answer", "A clarify", "send_back: Clarify: the question is unclear", 1},
		{"answered after sending it back", "clarify A", "answer: A: Keep `it` | all", 1},
		{"reset", "A reset", "", 0},
		{"reset with nothing saved", "reset", "", 0},
		{"changed after a reply", "A reply B", "answer: A: Keep `it` | all\n> review: ok\nanswer: B: Really drop it?", 2},
		{"changed twice after a reply", "A reply B clarify", "answer: A: Keep `it` | all\n> review: ok\nsend_back: Clarify: the question is unclear", 2},
		{"reset after a reply", "A reply reset", "answer: A: Keep `it` | all\n> review: ok", 1},
		{"the same again after a reply", "A reply reset A", "answer: A: Keep `it` | all\n> review: ok", 1},
		{"back to the first after a reply", "A reply B A", "answer: A: Keep `it` | all\n> review: ok\nanswer: A: Keep `it` | all", 2},
		{"sent back twice", "clarify reply reset clarify", "send_back: Clarify: the question is unclear\n> review: ok\nsend_back: Clarify: the question is unclear", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			for _, step := range strings.Fields(tc.steps) {
				if step != "reply" {
					if w := f.answer("1.1", step, ""); w.Code != http.StatusOK {
						t.Fatalf("%s: %d %s", step, w.Code, w.Body)
					}
					continue
				}
				all, _ := f.comments()
				if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
					_, err := tx.AddComment(context.Background(), plan.Comment{ParentID: plan.NullID(all[len(all)-1].ID), Kind: plan.CommentReview, Verdict: &fine, Body: "ok", Actor: "agent"})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			all, got := f.comments()
			if got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
			for _, c := range all {
				if c.ParentID == "" && c.Actor != "user" {
					t.Errorf("%s is from %s", c.Body, c.Actor)
				}
			}
			if shown := f.task("1.1").Question.Replies; len(shown) != tc.shown {
				t.Errorf("the page shows %+v", shown)
			}
		})
	}
}

// TestAnswerOtherwise: an answer that a push or an agent saved has no comment. The page shows it, and the next one
// doesn't overwrite an older comment.
func TestAnswerOtherwise(t *testing.T) {
	f := newFixture(t)
	f.answer("1.1", "A", "")
	ctx := context.Background()
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		said := "Neither: *drop* both"
		for i := range doc.Blockers {
			if doc.Blockers[i].Slug == "1.1" {
				doc.Blockers[i].Outcome = &said
			}
		}
		_, err = tx.SaveByID(ctx, doc)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, got := f.comments(); got != "answer: A: Keep `it` | all" {
		t.Errorf("the save changed the comments: %s", got)
	}
	got := f.task("1.1").Question.Replies
	if len(got) != 2 || got[1].ID != "" || got[1].Actor != "user" || got[1].BodyHTML != "<p>Neither: <em>drop</em> both</p>" {
		t.Errorf("the page shows %+v", got)
	}
	f.answer("1.1", "B", "")
	if _, got := f.comments(); got != "answer: A: Keep `it` | all\nanswer: B: Really drop it?" {
		t.Errorf("after the next answer: %s", got)
	}
}

// TestSentBackReplyPlace: after the page sends a question back, tasks next tells the agent to reply under the comment
// that holds why, by its ID (it named only "the newest send_back").
func TestSentBackReplyPlace(t *testing.T) {
	f := newFixture(t)
	if w := f.answer("1.1", "clarify", ""); w.Code != http.StatusOK {
		t.Fatalf("clarify: %d %s", w.Code, w.Body)
	}
	all, _ := f.comments()
	var warns []string
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		doc, err := tx.Load(context.Background(), "demo")
		if err != nil {
			return err
		}
		if err := tx.SetBlockerState(context.Background(), stored(doc, "1.1").ID, store.StatusReview, ""); err != nil { // sent
			return err
		}
		if _, err := ops.Pick(context.Background(), tx, doc); err != nil {
			return err
		}
		warns = tx.Warnings()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := `"parent_id": "` + all[len(all)-1].ID + `"`
	if !strings.Contains(strings.Join(warns, "\n"), want) {
		t.Errorf("warnings %q; want %s", warns, want)
	}
}
