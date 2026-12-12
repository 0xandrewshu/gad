package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// "Something else instead": the Other: mark on a plan's question, an
// approval, a plan's action and a request's blocker. It isn't an answer: the blocker stays open, with the user's note.

// TestOtherOnAQuestion: picked on a question, the note is required, it reads back as the pick, and the question stays
// open and holds its tasks. It's taken while the question waits on something too, as Clarify is.
func TestOtherOnAQuestion(t *testing.T) {
	f := newFixture(t)
	if w := f.answer("1.1", mdplan.OptionOther, " \n"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "say what to do instead") {
		t.Errorf("no note: %d %s", w.Code, w.Body)
	}
	if w := f.answer("1.1", mdplan.OptionOther, "Drop it:\n`B2` covers it"); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got := f.task("1.1")
	q := got.Question
	if got.Status != plan.StatusTodo || q.SentBack != mdplan.OptionOther || q.SentBackHTML != "Drop it: <code>B2</code> covers it" || q.Submit != mdplan.SubmitOther || q.Status != store.StatusReady {
		t.Errorf("%s %+v", got.Status, q)
	}
	if q.Answer == nil || q.Answer.Option != mdplan.OptionOther || q.Answer.Note != "Drop it: `B2` covers it" {
		t.Errorf("saved answer: %+v", q.Answer)
	}
	if held := f.task("1.3"); held.Status != plan.StatusBlocked {
		t.Errorf("1.3 is %s", held.Status)
	}
	doc, _, err := f.st.LoadUpdated(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if b := stored(doc, "1.1"); b.Outcome == nil || *b.Outcome != "Other: Drop it: `B2` covers it" || !b.SentBack() {
		t.Errorf("stored: %+v", b)
	}
	// 1.4 waits on something: it can't be answered yet, but it can be let go.
	if w := f.answer("1.4", mdplan.OptionOther, "Not needed"); w.Code != http.StatusOK || f.task("1.4").Question.SentBack != mdplan.OptionOther {
		t.Errorf("while it waits: %d %s", w.Code, w.Body)
	}
}

// TestOtherOnAnAction: an action takes "Something else instead" beside It's done: it stays open, with the note, and
// is sent back, not said done.
func TestOtherOnAnAction(t *testing.T) {
	f := newFixture(t)
	bl := f.task("1.5").WaitsOn[0]
	path := "/api/plans/demo/blockers/" + bl.ID + "/outcome"
	if w := f.post(path, `{"other": true, "outcome": " ", "updated_at": "`+bl.UpdatedAt+`"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "say what to do instead") {
		t.Errorf("no note: %d %s", w.Code, w.Body)
	}
	if w := f.post(path, `{"other": true, "outcome": "We release by hand now", "updated_at": "`+bl.UpdatedAt+`"}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	a := f.page().Actions[0]
	if a.State != mdplan.ActionOpen || a.SentBack != mdplan.OptionOther || a.SentBackHTML != "We release by hand now" || a.Submit != mdplan.SubmitOther || a.Status != store.StatusReady || a.DoneAt != "" {
		t.Errorf("%+v", a)
	}
	if _, got := f.comments(); got != "send_back: Other: We release by hand now" {
		t.Errorf("comments: %s", got)
	}
	if f.task("1.5").Status != plan.StatusBlocked {
		t.Errorf("1.5 is %s", f.task("1.5").Status)
	}
	// Taken back before anyone replied, the note goes with it, as a question's does.
	if w := f.post(path, `{"reset": true, "updated_at": "`+a.UpdatedAt+`"}`); w.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	if a := f.page().Actions[0]; a.SentBack != "" || a.Status != store.StatusOpen {
		t.Errorf("after the reset: %+v", a)
	}
	if _, got := f.comments(); got != "" {
		t.Errorf("comments after the reset: %s", got)
	}
}

// otherRun sends question n back with note, and has the agent reply out.
func (f agentFixture) otherRun(n, note string, out map[string]any) {
	f.t.Helper()
	if w := f.answer(n, mdplan.OptionOther, note); w.Code != http.StatusOK {
		f.t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.runner.mu.Lock()
	runs := len(f.runner.runs)
	f.runner.mu.Unlock()
	if w := f.send(n); w.Code != http.StatusOK {
		f.t.Fatalf("send: %d %s", w.Code, w.Body)
	}
	r := f.run(runs)
	if !strings.Contains(r.req.Prompt, "instead of deciding it they wrote what to do instead") || r.req.Schema != otherSchema {
		f.t.Fatalf("not an Other run: %s", r.req.Prompt)
	}
	r.reply(out)
	f.wait("")
}

// TestOtherRunDone: the run makes the note's changes and lets the question go "for your note", in one
// change of the agent's, listed in a Changed entry. Undoing it gives the question back with the note, not sent.
func TestOtherRunDone(t *testing.T) {
	f := newAgentFixture(t)
	f.otherRun("1.1", "Add a to-do to check the cache instead; 1.6 goes too", map[string]any{
		"reply": "I added the to-do and let 1.6 go.", "result": "done", "changes": []any{
			map[string]any{"op": "todo", "plan": "demo", "title": "Check the cache", "asked": "add a to-do to check the cache instead", "why": "your note"},
			map[string]any{"op": "drop_question", "question": "demo:1.6", "asked": "1.6 goes too", "why": "your note names it"},
		},
	})
	all, short := f.comments()
	last := all[len(all)-1]
	if len(all) != 3 || all[1].Body != "I added the to-do and let 1.6 go." || last.Kind != plan.CommentChanged ||
		!strings.Contains(last.Body, "Check the cache") || !strings.Contains(last.Body, "demo:1.6") || !strings.Contains(last.Body, "Why: for your note") {
		t.Fatalf("comments:\n%s", short)
	}
	doc := demoDoc(t, f.st)
	for _, n := range []string{"1.1", "1.6"} {
		if b := stored(doc, n); b.ResolvedAt == nil {
			t.Errorf("%s is still open: %+v", n, b)
		}
	}
	if !strings.Contains(string(mustJSON(t, doc.Tasks)), "Check the cache") {
		t.Error("the to-do wasn't made")
	}
	_, changeID := plan.EntryRef(last.Body)
	if w := f.post("/api/undo", `{"changes": ["`+changeID+`"]}`); w.Code != http.StatusOK {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	q := f.task("1.1").Question
	if q.SentBack != mdplan.OptionOther || q.Status != store.StatusReady || q.Submit != mdplan.SubmitOther {
		t.Errorf("after the undo: sent back %q, status %s, submit %q; want other, ready, other", q.SentBack, q.Status, q.Submit)
	}
	if f.states() != "" {
		t.Errorf("a run started after the undo: %s", f.states())
	}
	if b := stored(demoDoc(t, f.st), "1.6"); b.ResolvedAt != nil {
		t.Error("1.6 is still dropped")
	}
}

// TestOtherRunKeepsAndDrops: a run that keeps its question open can still drop one the user answered that the note
// names: the consent is the note's, checked before the question gives it up.
func TestOtherRunKeepsAndDrops(t *testing.T) {
	f := newAgentFixture(t)
	if w := f.answer("1.6", "A", ""); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.otherRun("1.1", "Keep this open but 1.6 goes", map[string]any{
		"reply": "I let 1.6 go and left this with you.", "result": "keep", "changes": []any{
			map[string]any{"op": "drop_question", "question": "demo:1.6", "asked": "1.6 goes", "why": "your note names it"},
		},
	})
	all, short := f.comments()
	if last := all[len(all)-1]; last.Kind != plan.CommentChanged {
		t.Fatalf("comments:\n%s", short)
	}
	doc := demoDoc(t, f.st)
	if b := stored(doc, "1.6"); b.ResolvedAt == nil {
		t.Errorf("1.6 is still open: %+v", b)
	}
	if b := stored(doc, "1.1"); b.ResolvedAt != nil || b.Outcome != nil {
		t.Errorf("1.1: %+v; want open, the user's again", b)
	}
}

// TestOtherRunHandsBack: all or nothing. A change the note doesn't ask for, one that fails, and an agent that can't
// do it each make nothing: the question is the user's again, with the reply and a No change entry saying why.
func TestOtherRunHandsBack(t *testing.T) {
	for _, c := range []struct {
		name string
		out  map[string]any
		why  string
	}{
		{"not asked", map[string]any{"reply": "Done.", "result": "done", "changes": []any{
			map[string]any{"op": "todo", "plan": "demo", "title": "Check the cache", "asked": "add a to-do to check the cache instead", "why": "your note"},
			map[string]any{"op": "todo", "plan": "demo", "title": "Tidy up", "asked": "", "why": "while I'm here"},
		}}, "no words of your note ask for it"},
		{"fails", map[string]any{"reply": "Done.", "result": "done", "changes": []any{
			map[string]any{"op": "todo", "plan": "demo", "title": "Check the cache", "asked": "add a to-do to check the cache instead", "why": "your note"},
			map[string]any{"op": "note", "plan": "demo", "title": "Cache", "body": "", "asked": "add a to-do to check the cache instead", "why": "x"},
		}}, "a change couldn't be made"},
		{"back", map[string]any{"reply": "Which cache?", "result": "back"}, "the agent couldn't do what your note asks"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAgentFixture(t)
			f.otherRun("1.1", "Add a to-do to check the cache instead", c.out)
			all, short := f.comments()
			last := all[len(all)-1]
			if len(all) != 3 || last.Kind != plan.CommentUnchanged || !strings.Contains(last.Body, c.why) {
				t.Fatalf("comments:\n%s", short)
			}
			if strings.Contains(string(mustJSON(t, demoDoc(t, f.st).Tasks)), "Check the cache") {
				t.Error("a change was made")
			}
			q := f.task("1.1").Question
			if q.SentBack != "" || q.Status != store.StatusOpen {
				t.Errorf("sent back %q, status %s: want the user's again", q.SentBack, q.Status)
			}
		})
	}
}

// TestOtherOnARequestBlocker: on a request, the send-back's body starts with the mark, and its step is other.
func TestOtherOnARequestBlocker(t *testing.T) {
	f := newAgentFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.checkQueued()
	f.runFor("1").reply(map[string]any{"summary": "", "checks": []any{asking("Dependabot")}, "changes": []any{}})
	f.status("1", "open/questions")
	if w := f.post("/api/requests/1/blockers/B1/send_back", `{"other": true, "comment": ""}`); w.Code != http.StatusBadRequest {
		t.Errorf("no note: %d %s", w.Code, w.Body)
	}
	w := f.post("/api/requests/1/blockers/B1/send_back", `{"other": true, "comment": "Leave the alerts to plan two"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var p RequestPage
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	b := p.Blockers[0]
	if b.Status != store.StatusReady || b.Step == nil || *b.Step != store.StepOther || b.Outcome != nil {
		t.Errorf("%+v", b)
	}
	if n := len(b.Thread); n != 1 || b.Thread[0].Kind != plan.CommentSendBack || b.Thread[0].Body != "Other: Leave the alerts to plan two" {
		t.Errorf("thread: %+v", b.Thread)
	}
}

// TestOtherOnARequestDropsAPlanQuestion: a request blocker's Other note that names a plan question lets the
// next check drop it, though the user answered it, and the check's other changes are made with it. A note that names
// none doesn't: gad makes nothing, and says why.
func TestOtherOnARequestDropsAPlanQuestion(t *testing.T) {
	for _, c := range []struct {
		note string
		made bool
	}{
		{"Drop demo:1.6 and skip 1.3 instead", true},
		{"Skip 1.3 instead", false},
	} {
		t.Run(c.note, func(t *testing.T) {
			f := newAgentFixture(t)
			if w := f.answer("1.6", "A", ""); w.Code != http.StatusOK { // the user's answer: no agent may let it go alone
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			f.newRequest(store.NewRequest{Kind: store.RequestUpdate, Body: new("Tidy up 1.3")}, "demo")
			f.checkQueued()
			f.runFor("1").reply(map[string]any{"summary": "", "checks": []any{asking("Keep 1.3?")}, "changes": []any{}})
			f.status("1", "open/questions")
			if w := f.post("/api/requests/1/blockers/B1/send_back", `{"other": true, "comment": "`+c.note+`"}`); w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if w := f.post("/api/requests/1/submit", `{}`); w.Code != http.StatusOK {
				t.Fatalf("submit: %d %s", w.Code, w.Body)
			}
			f.checkQueued()
			check := f.run(1)
			if !strings.Contains(check.req.Prompt, "asked for something else instead: do it through your changes") || !strings.Contains(check.req.Prompt, c.note) {
				t.Fatalf("the prompt doesn't carry the note:\n%s", check.req.Prompt)
			}
			check.reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{
				map[string]any{"op": "drop_question", "question": "demo:1.6", "why": "your note"},
				change("task_status", "task", "demo:1.3", "status", "skipped"),
			}})
			if !c.made {
				r := f.status("1", "open/failed")
				if r.Error == nil || !strings.Contains(*r.Error, "no note of theirs asks for this") {
					t.Errorf("error: %v", r.Error)
				}
				if b := stored(demoDoc(t, f.st), "1.6"); b.ResolvedAt != nil || taskStatus(f.load("demo"), "1.3") == plan.StatusSkipped {
					t.Error("a change was made")
				}
				return
			}
			f.status("1", "done/changed")
			if b := stored(demoDoc(t, f.st), "1.6"); b.ResolvedAt == nil || b.Outcome == nil || !strings.Contains(*b.Outcome, "your note") {
				t.Errorf("1.6: %+v", b)
			}
			if got := taskStatus(f.load("demo"), "1.3"); got != plan.StatusSkipped {
				t.Errorf("1.3 is %s", got)
			}
		})
	}
}

// TestCheckSkipsOnlyWhatTheUserLetsGo: a request's check, carried out on its own, can't skip a task that an action
// the user wrote on holds up: skipping it would let go of what they wrote.
func TestCheckSkipsOnlyWhatTheUserLetsGo(t *testing.T) {
	f := newAgentFixture(t)
	action := f.task("1.5").WaitsOn[0].ID
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		tx.As(store.Change{Actor: "user", Session: "human"})
		_, err := tx.AddComment(context.Background(), plan.Comment{BlockerID: plan.NullID(action), Kind: plan.CommentPlain, Body: "On it.", Actor: "user"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f.newRequest(store.NewRequest{Kind: store.RequestUpdate, Body: new("Skip 1.5")}, "demo")
	f.checkQueued()
	f.runFor("1").reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{
		change("task_status", "task", "demo:1.5", "status", "skipped"),
	}})
	r := f.status("1", "open/failed")
	if r.Error == nil || !strings.Contains(*r.Error, "no note of theirs asks for this") {
		t.Errorf("error: %v", deref(r.Error))
	}
	if got := taskStatus(f.load("demo"), "1.5"); got == plan.StatusSkipped {
		t.Error("1.5 was skipped")
	}
}
