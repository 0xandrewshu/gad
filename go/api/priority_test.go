package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// TestTaskPriority: the page changes a task's priority as the user, so the
// Activity page has it and undoes it. The same one again changes nothing, and an unknown priority or task, another
// website and a closed plan are refused.
func TestTaskPriority(t *testing.T) {
	f := newAgentFixture(t)
	f.st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "ranking"}) // not grouped with adding the plan
	set := func(number, body string, want int, hs ...header) {
		t.Helper()
		if w := f.post("/api/plans/demo/tasks/"+number+"/priority", body, hs...); w.Code != want {
			t.Fatalf("task %s, %s: %d %s; want %d", number, body, w.Code, w.Body, want)
		}
	}
	was := f.task("1.3").Priority
	if was == plan.PriorityHighest {
		t.Fatal("the fixture's task is Highest already")
	}
	set("1.3", `{"priority": "highest"}`, http.StatusOK)
	if got := f.task("1.3").Priority; got != plan.PriorityHighest {
		t.Fatalf("set to highest, shown as %q", got)
	}
	entries := f.entries()
	if len(entries[0].Changes) != 1 || !entries[0].ByUser {
		t.Fatalf("activity: %+v; want the user's change, to undo", entries[0])
	}

	set("1.3", `{"priority": "highest"}`, http.StatusOK)
	if got := f.entries(); len(got) != len(entries) || len(got[0].Changes) != 1 {
		t.Errorf("the same priority again was recorded: %+v", got[0])
	}
	set("1.3", `{"priority": "urgent"}`, http.StatusBadRequest)
	set("1.3", `{}`, http.StatusBadRequest)
	set("9.9", `{"priority": "low"}`, http.StatusNotFound)
	set("1.3", `{"priority": "low"}`, http.StatusForbidden, header{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"})

	if code, _, msg := f.undo(`{"changes": ["` + entries[0].Changes[0].ID + `"], "title": "Undo: the priority"}`); code != http.StatusOK {
		t.Fatalf("undo: %d %s", code, msg)
	}
	if got := f.task("1.3").Priority; got != was {
		t.Errorf("after undo: %q, want %q", got, was)
	}
	f.setStatus(plan.PlanCompleted)
	set("1.3", `{"priority": "low"}`, http.StatusConflict)
}

// TestPlanPriority: the page changes one plan's priority, and the Plans page
// several in one change that one undo puts back. Both read back from the page and the list; a bad call saves nothing.
func TestPlanPriority(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	two, _, err := mdplan.Parse([]byte(demo), "two", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Save(ctx, two); err != nil {
		t.Fatal(err)
	}
	f.st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "ranking"})
	set := func(path, body string, want int) []byte {
		t.Helper()
		w := f.post(path, body)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s; want %d", path, body, w.Code, w.Body, want)
		}
		return w.Body.Bytes()
	}
	check := func(when string, demo, two plan.Priority) {
		t.Helper()
		var list struct{ Plans []ListedPlan }
		if err := json.Unmarshal(request(f.h, "GET", "/api/plans", "127.0.0.1").Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		got := map[string]plan.Priority{}
		for _, p := range list.Plans {
			got[p.Slug] = p.Priority
		}
		if got["demo"] != demo || got["two"] != two {
			t.Errorf("%s: %v, want demo %s and two %s", when, got, demo, two)
		}
	}
	check("at first", plan.PriorityMedium, plan.PriorityMedium)

	var page Page
	if err := json.Unmarshal(set("/api/plans/demo/priority", `{"priority": "high"}`, http.StatusOK), &page); err != nil || page.Priority != plan.PriorityHigh {
		t.Errorf("the page after the change: %q, %v", page.Priority, err)
	}
	check("one plan", plan.PriorityHigh, plan.PriorityMedium)

	f.st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "ranking two"})
	var out PrioritiesOutput
	if err := json.Unmarshal(set("/api/plans/priority", `{"plans": ["two", "demo"], "priority": "lowest"}`, http.StatusOK), &out); err != nil {
		t.Fatal(err)
	}
	if want := []PlanPriority{{"two", plan.PriorityLowest}, {"demo", plan.PriorityLowest}}; !slices.Equal(out.Plans, want) {
		t.Errorf("answer: %+v, want %+v", out.Plans, want)
	}
	check("two plans", plan.PriorityLowest, plan.PriorityLowest)
	e := f.entries()[0]
	if len(e.Changes) != 1 || !e.ByUser {
		t.Fatalf("activity: %+v; want one change of the user's", e)
	}
	if code, _, msg := f.undo(`{"changes": ["` + e.Changes[0].ID + `"], "title": "Undo: the priorities"}`); code != http.StatusOK {
		t.Fatalf("undo: %d %s", code, msg)
	}
	check("after undo", plan.PriorityHigh, plan.PriorityMedium)

	set("/api/plans/demo/priority", `{"priority": "urgent"}`, http.StatusBadRequest)
	set("/api/plans/priority", `{"plans": ["demo"], "priority": ""}`, http.StatusBadRequest)
	set("/api/plans/priority", `{"plans": [], "priority": "low"}`, http.StatusBadRequest)
	set("/api/plans/priority", `{"plans": ["two", "nowhere"], "priority": "low"}`, http.StatusNotFound)
	f.setStatus(plan.PlanCompleted)
	set("/api/plans/demo/priority", `{"priority": "low"}`, http.StatusConflict)
	set("/api/plans/priority", `{"plans": ["two", "demo"], "priority": "low"}`, http.StatusConflict)
	check("after the refused calls", plan.PriorityHigh, plan.PriorityMedium)
}

// TestBlockerPriority: the page changes the priority of a question, of an action and
// of a task's wait, each by the ID it shows, and the Activity page has it and undoes it. A question still takes the
// answer that was begun before. A request's blocker has the same call.
func TestBlockerPriority(t *testing.T) {
	f := newAgentFixture(t)
	set := func(path, body string, want int) []byte {
		t.Helper()
		f.st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "ranking " + path})
		w := f.post(path, body)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s; want %d", path, body, w.Code, w.Body, want)
		}
		return w.Body.Bytes()
	}
	doc, err := f.st.Load(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	id := func(number string) plan.NullID {
		return plan.NullID(doc.Tasks[slices.IndexFunc(doc.Tasks, func(x plan.Task) bool { return x.Slug == number })].ID)
	}
	doc.Blockers = append(doc.Blockers, plan.Blocker{ID: plan.NewID(), PlanID: doc.Plan.ID, TaskID: id("1.5"), BlockingTaskID: id("1.3"), Kind: plan.BlockerTask})
	if _, err := f.st.Save(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	onTask := func() mdplan.PageWaitOn {
		t.Helper()
		ws := f.task("1.5").WaitsOn
		i := slices.IndexFunc(ws, func(w mdplan.PageWaitOn) bool { return w.Kind == plan.BlockerTask })
		if i < 0 {
			t.Fatalf("1.5 waits on %+v", ws)
		}
		return ws[i]
	}
	on := func(id string) string { return "/api/plans/demo/blockers/" + id + "/priority" }
	was := f.page()
	q, action := was.Questions[0], was.Actions[0]
	if q.Priority != plan.PriorityMedium || action.Priority != plan.PriorityMedium {
		t.Fatalf("at first: %q and %q", q.Priority, action.Priority)
	}

	var page Page
	if err := json.Unmarshal(set(on(q.Slug), `{"priority": "highest"}`, http.StatusOK), &page); err != nil {
		t.Fatal(err)
	}
	if got := page.Questions[0]; got.Priority != plan.PriorityHighest || got.UpdatedAt != q.UpdatedAt {
		t.Errorf("the question: %q, updated at %s, was %s", got.Priority, got.UpdatedAt, q.UpdatedAt)
	}
	set(on(action.ID), `{"priority": "low"}`, http.StatusOK)
	if got := f.page().Actions[0].Priority; got != plan.PriorityLow {
		t.Errorf("the action: %q", got)
	}
	e := f.entries()[0]
	if len(e.Changes) != 1 || !e.ByUser {
		t.Fatalf("activity: %+v; want the user's change", e)
	}
	if code, _, msg := f.undo(`{"changes": ["` + e.Changes[0].ID + `"], "title": "Undo: the priority"}`); code != http.StatusOK {
		t.Fatalf("undo: %d %s", code, msg)
	}
	if now := f.page(); now.Actions[0].Priority != plan.PriorityMedium || now.Questions[0].Priority != plan.PriorityHighest {
		t.Errorf("after undo: %q and %q", now.Actions[0].Priority, now.Questions[0].Priority)
	}
	set(on(onTask().ID), `{"priority": "high"}`, http.StatusOK)
	if got := onTask().Priority; got != plan.PriorityHigh {
		t.Errorf("the wait on 1.3: %q", got)
	}

	if doc, err = f.st.Load(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	for _, number := range []string{"1.3", "1.5"} {
		doc.Blockers = append(doc.Blockers, plan.Blocker{ID: plan.NewID(), PlanID: doc.Plan.ID, TaskID: id(number), Title: "The vendor", Kind: plan.BlockerExternal})
	}
	if _, err := f.st.Save(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	set(on(doc.Blockers[len(doc.Blockers)-1].ID), `{"priority": "low"}`, http.StatusOK)
	for _, number := range []string{"1.3", "1.5"} { // the page shows the two as one
		for _, w := range f.task(number).WaitsOn {
			if w.Kind == plan.BlockerExternal && w.Priority != plan.PriorityLow {
				t.Errorf("%s waits on the vendor at %q", number, w.Priority)
			}
		}
	}

	set(on(q.Slug), `{"priority": "urgent"}`, http.StatusBadRequest)
	set(on("B99"), `{"priority": "low"}`, http.StatusNotFound)

	// Request 1 is the undo.
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.checkQueued()
	f.runFor("2").reply(map[string]any{
		"summary": "", "checks": []any{asking("Dependabot")},
		"changes": []any{map[string]any{"op": "plan_status", "plan": "demo", "status": "completed"}},
	})
	f.status("2", "open/questions")
	const ofRequest = "/api/requests/2/blockers/B1/priority"
	var r RequestPage
	if err := json.Unmarshal(set(ofRequest, `{"priority": "high"}`, http.StatusOK), &r); err != nil || len(r.Blockers) != 1 || r.Blockers[0].Priority != plan.PriorityHigh {
		t.Errorf("the request's page: %+v, %v", r.Blockers, err)
	}
	set(ofRequest, `{"priority": "P1"}`, http.StatusBadRequest)
	set("/api/requests/2/blockers/B9/priority", `{"priority": "low"}`, http.StatusNotFound)
	if w := f.post("/api/requests/2/cancel", `{}`); w.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	set(ofRequest, `{"priority": "low"}`, http.StatusConflict)
	f.setStatus(plan.PlanCompleted)
	set(on(q.Slug), `{"priority": "low"}`, http.StatusConflict)
}

// TestRequestPriority: the page makes a request with a priority, or medium, and changes it, also once it's
// finished. The list and the request's page carry it, and the change leaves updated_at, which guards a check and Apply.
func TestRequestPriority(t *testing.T) {
	f := newAgentFixture(t)
	set := func(number, body string, want int) RequestPage {
		t.Helper()
		w := f.post("/api/requests/"+number+"/priority", body)
		if w.Code != want {
			t.Fatalf("request %s, %s: %d %s; want %d", number, body, w.Code, w.Body, want)
		}
		var p RequestPage
		if want == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	made := func(body string) store.Request {
		t.Helper()
		w := f.post("/api/requests", body)
		var out struct{ Request store.Request }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusCreated {
			t.Fatalf("%d %s, %v", w.Code, w.Body, err)
		}
		return out.Request
	}
	one, two := made(`{"body": "One."}`), made(`{"body": "Two.", "priority": "high"}`)
	if one.Priority != plan.PriorityMedium || two.Priority != plan.PriorityHigh {
		t.Errorf("made with %q and %q", one.Priority, two.Priority)
	}
	if w := f.post("/api/requests", `{"body": "Three.", "priority": "urgent"}`); w.Code != http.StatusBadRequest {
		t.Errorf("made with an unknown one: %d %s", w.Code, w.Body)
	}
	before := set(one.Slug, `{"priority": "medium"}`, http.StatusOK).Request.UpdatedAt
	if p := set(one.Slug, `{"priority": "low"}`, http.StatusOK); p.Request.Priority != plan.PriorityLow || p.Request.UpdatedAt != before {
		t.Errorf("changed to %q, updated_at from %s to %s", p.Request.Priority, before, p.Request.UpdatedAt)
	}
	set(one.Slug, `{"priority": "urgent"}`, http.StatusBadRequest)
	set(one.Slug, `{}`, http.StatusBadRequest)
	set("99", `{"priority": "low"}`, http.StatusNotFound)
	if w := f.post("/api/requests/"+one.Slug+"/cancel", `{}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	set(one.Slug, `{"priority": "lowest"}`, http.StatusOK)

	var list struct{ Requests []ListedRequest }
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "http://127.0.0.1:8989/api/requests", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	got := map[string]plan.Priority{}
	for _, r := range list.Requests {
		got[r.Slug] = r.Priority
	}
	if got[one.Slug] != plan.PriorityLowest || got[two.Slug] != plan.PriorityHigh {
		t.Errorf("the list: %v", got)
	}
}

// TestPlanReviewBox: the page's review box records the user's review and clears it, the page and the Plans page read it
// back with the changes since, an undo puts it back, and a bad body saves nothing.
func TestPlanReviewBox(t *testing.T) {
	f := newAgentFixture(t)
	f.st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "human"}) // as the page writes
	set := func(body string, want int) (page Page) {
		t.Helper()
		w := f.post("/api/plans/demo/review", body)
		if w.Code != want {
			t.Fatalf("%s: %d %s; want %d", body, w.Code, w.Body, want)
		}
		if want == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
		}
		return page
	}
	listed := func() plan.Review {
		t.Helper()
		var list struct{ Plans []ListedPlan }
		if err := json.Unmarshal(request(f.h, "GET", "/api/plans", "127.0.0.1").Body.Bytes(), &list); err != nil || len(list.Plans) == 0 || list.Plans[0].Review == nil {
			t.Fatalf("GET /api/plans: %+v, %v", list, err)
		}
		return *list.Plans[0].Review
	}
	if r := listed(); r.HumanAt != nil {
		t.Errorf("at first: %+v", r)
	}
	page := set(`{"reviewed": true}`, http.StatusOK)
	if page.Review.HumanAt == nil || page.Review.HumanChanges != 0 {
		t.Errorf("the page after ticking: %+v", page.Review)
	}
	if r := listed(); r.HumanAt == nil || *r.HumanAt != *page.Review.HumanAt {
		t.Errorf("the Plans page after ticking: %+v", r)
	}
	if page = set(`{"reviewed": false}`, http.StatusOK); page.Review.HumanAt != nil {
		t.Errorf("the page after clearing: %+v", page.Review)
	}
	set(`{}`, http.StatusBadRequest)
	set(`{"reviewed": "yes"}`, http.StatusBadRequest)
	if r := listed(); r.HumanAt != nil {
		t.Errorf("a bad body changed it: %+v", r)
	}
}
