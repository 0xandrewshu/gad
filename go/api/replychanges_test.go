package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// TestSchemasParse: every reply's schema, with its changes, is JSON.
func TestSchemasParse(t *testing.T) {
	for name, s := range map[string]string{"check": checkSchema, "reply": replySchema, "clarify": clarifySchema, "review": reviewSchema} {
		if !json.Valid([]byte(s)) {
			t.Errorf("%s isn't JSON", name)
		}
	}
}

// TestClarifyChanges: a clarify's changes are sorted when its reply is
// saved. The one the user's words asked for is made, as the agent, and listed in a Changed entry; one they didn't ask
// for becomes a draft request and a Proposed entry; one no reply may make is refused, and said. Apply after the plan
// moved is refused.
func TestClarifyChanges(t *testing.T) {
	f := newAgentFixture(t)
	if w := f.answer("1.1", "clarify", "What's it? And please add a to-do to check the cache."); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := f.send("1.1"); w.Code != http.StatusOK {
		t.Fatalf("send: %d %s", w.Code, w.Body)
	}
	f.run(0).reply(map[string]any{"reply": "It's the cache.", "changes": []any{
		map[string]any{"op": "todo", "plan": "demo", "title": "Check the cache", "asked": "please add a to-do to check the cache", "why": "you asked"},
		map[string]any{"op": "note", "plan": "demo", "title": "Cache", "body": "It's small.", "asked": "something I never said", "why": "worth noting"},
		map[string]any{"op": "delete_plan", "plan": "demo", "asked": "", "why": "x"},
	}})
	f.wait("")
	all, short := f.comments()
	if len(all) != 4 || all[1].Body != "It's the cache." || all[2].Kind != plan.CommentChanged || !strings.HasPrefix(all[2].Body, "- demo: added the to-do") ||
		all[3].Kind != plan.CommentProposed || !strings.HasPrefix(all[3].Body, "- Add the note “Cache” to demo\n  - Text: It's small.\n  - Why: worth noting\n") {
		t.Fatalf("comments:\n%s", short)
	}
	for _, c := range all[1:] {
		if string(c.ParentID) != all[0].ID || c.Actor != "agent" {
			t.Errorf("%s isn't the agent's, under the user's note: %+v", c.Kind, c)
		}
	}
	changed, proposed := all[2].Body, all[3].Body
	if !strings.Contains(proposed, "- Not made: delete_plan demo: an agent's reply can't") {
		t.Errorf("the refusal isn't said:\n%s", proposed)
	}
	what, changeID := plan.EntryRef(changed)
	if what != "change" || changeID == "" {
		t.Fatalf("changed entry's trailer: %q", changed)
	}
	what, requestID := plan.EntryRef(proposed)
	if what != "proposal" || requestID == "" {
		t.Fatalf("proposed entry's trailer: %q", proposed)
	}
	ctx := context.Background()
	var r store.Request
	err := f.st.View(ctx, func(tx *store.Tx) (err error) {
		if r, err = tx.Request(ctx, requestID); err != nil {
			return err
		}
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		if !strings.Contains(string(mustJSON(t, doc.Tasks)), "Check the cache") {
			t.Error("the to-do wasn't made")
		}
		if len(doc.Notes) > 0 && strings.Contains(string(mustJSON(t, doc.Notes)), "It's small") {
			t.Error("the proposed note was made")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Drafted() || r.Kind != store.RequestUpdate || r.Actor != "agent" {
		t.Errorf("proposal: %+v", r)
	}
	if r.Priority != plan.PriorityMedium {
		t.Errorf("the proposal's priority is %q, want medium", r.Priority)
	}
	if e := pageEntry(t, f, "1.1", plan.CommentProposed); e == nil || e.What != "proposal" || e.Count != 1 || e.Request == nil || e.Request.Slug != r.Slug || e.Request.Step != store.StepDraft {
		t.Errorf("the proposal on the page: %+v", e)
	}
	if e := pageEntry(t, f, "1.1", plan.CommentChanged); e == nil || e.UndoneAt != "" || e.Count != 1 {
		t.Errorf("the change on the page: %+v", e)
	}
	// The plan moves: Apply is refused, and asks for a check again.
	f.ask("1.2", func(b *plan.Blocker) { s := "Version 2"; b.Outcome = &s })
	w := f.post("/api/requests/"+r.Slug+"/apply", `{"updated_at": "`+r.UpdatedAt+`"}`)
	if w.Code == http.StatusOK || !strings.Contains(w.Body.String(), "the plans changed since the check") {
		t.Errorf("apply after a move: %d %s", w.Code, w.Body)
	}
}

// TestMixedReplyApplies: a request reply that makes one change and proposes another leaves a proposal that Apply
// makes, though the change it made moved the plan.
func TestMixedReplyApplies(t *testing.T) {
	f := newAgentFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestGeneral, Body: new("Explain 1.3")}, "demo")
	f.checkQueued()
	f.runFor("1").reply(map[string]any{"summary": "", "checks": []any{}, "changes": []any{}})
	f.status("1", "done/unchanged")
	if w := f.post("/api/requests/1/comments", `{"body": "Please add a to-do to check the cache."}`); w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.checkQueued()
	f.run(1).reply(map[string]any{"reply": "Added.", "changes": []any{
		map[string]any{"op": "todo", "plan": "demo", "title": "Check the cache", "asked": "please add a to-do to check the cache", "why": "you asked"},
		map[string]any{"op": "todo", "plan": "demo", "title": "Tidy up", "asked": "", "why": "while I'm here"},
	}})
	ctx := context.Background()
	var r store.Request
	for i := 0; i < 300 && r.ID == ""; i++ {
		time.Sleep(10 * time.Millisecond)
		_ = f.st.View(ctx, func(tx *store.Tx) error {
			one, err := tx.Request(ctx, "1")
			if err != nil {
				return err
			}
			cs, err := tx.RequestComments(ctx, one.ID)
			for _, c := range cs {
				if what, id := plan.EntryRef(c.Body); what == "proposal" {
					r, err = tx.Request(ctx, id)
				}
			}
			return err
		})
	}
	if !r.Drafted() {
		t.Fatalf("no proposal: %+v", r)
	}
	if w := f.post("/api/requests/"+r.Slug+"/apply", `{"updated_at": "`+r.UpdatedAt+`"}`); w.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(string(mustJSON(t, demoDoc(t, f.st).Tasks)), "Tidy up") {
		t.Error("the proposed to-do wasn't made")
	}
}

// TestClarifyChangesUndo: the Changed entry's change is the agent's alone: undoing it takes the to-do back and leaves
// the reply and the entry.
func TestClarifyChangesUndo(t *testing.T) {
	f := newAgentFixture(t)
	f.answer("1.1", "clarify", "Add a to-do to check the cache.")
	f.send("1.1")
	f.run(0).reply(map[string]any{"reply": "Done.", "changes": []any{
		map[string]any{"op": "todo", "plan": "demo", "title": "Check the cache", "asked": "add a to-do to check the cache", "why": "you asked"},
	}})
	f.wait("")
	all, _ := f.comments()
	_, changeID := plan.EntryRef(all[len(all)-1].Body)
	if w := f.post("/api/undo", `{"changes": ["`+changeID+`"]}`); w.Code != http.StatusOK {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	after, short := f.comments()
	if len(after) != len(all) {
		t.Errorf("the undo took comments back:\n%s", short)
	}
	// The page reads the entry's state from the change: undone now, by the user.
	if e := pageEntry(t, f, "1.1", plan.CommentChanged); e == nil || e.What != "change" || e.ID != changeID || e.Count != 1 || e.UndoneAt == "" || e.UndoneBy != "user" {
		t.Errorf("the entry on the page: %+v", e)
	}
	if strings.Contains(string(mustJSON(t, demoDoc(t, f.st).Tasks)), "Check the cache") {
		t.Error("the to-do is still there")
	}
}

// TestRequestReplyChanges: a request's reply makes what the user's message asked for, on the request's plan.
func TestRequestReplyChanges(t *testing.T) {
	f := newAgentFixture(t)
	f.newRequest(store.NewRequest{Kind: store.RequestGeneral, Body: new("Explain 1.3")}, "demo")
	f.checkQueued()
	f.runFor("1").reply(map[string]any{"summary": "", "checks": []any{}, "changes": []any{}})
	f.status("1", "done/unchanged")
	if w := f.post("/api/requests/1/comments", `{"body": "Thanks. Please add a to-do to check the cache."}`); w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.checkQueued()
	f.run(1).reply(map[string]any{"reply": "Added.", "changes": []any{
		map[string]any{"op": "todo", "plan": "demo", "title": "Check the cache", "asked": "please add a to-do to check the cache", "why": "you asked"},
		map[string]any{"op": "todo", "plan": "other", "title": "Elsewhere", "asked": "please add a to-do to check the cache", "why": "x"},
	}})
	var kinds []string
	for i := 0; i < 300 && len(kinds) < 4; i++ {
		time.Sleep(10 * time.Millisecond)
		kinds = kinds[:0]
		_ = f.st.View(context.Background(), func(tx *store.Tx) error {
			r, err := tx.Request(context.Background(), "1")
			if err != nil {
				return err
			}
			cs, err := tx.RequestComments(context.Background(), r.ID)
			for _, c := range cs {
				kinds = append(kinds, string(c.Kind)+": "+strings.SplitN(c.Body, "\n", 2)[0])
			}
			return err
		})
	}
	got := strings.Join(kinds, "\n")
	if !strings.Contains(got, "comment: Added.") || !strings.Contains(got, "changed: - demo: added the to-do") {
		t.Fatalf("request comments:\n%s", got)
	}
	if !strings.Contains(string(mustJSON(t, demoDoc(t, f.st).Tasks)), "Check the cache") {
		t.Error("the to-do wasn't made")
	}
	// The request's conversation shows the entry, with the change it names, in effect.
	var entry *Message
	for _, m := range f.requestPage("1").Messages {
		if m.Kind == string(plan.CommentChanged) {
			entry = &m
		}
	}
	if entry == nil || entry.Entry == nil || entry.Entry.What != "change" || entry.Entry.ID == "" || entry.Entry.Count != 1 || entry.Entry.UndoneAt != "" || entry.From != "agent" {
		t.Errorf("the entry on the request page: %+v", entry)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// demoDoc is the demo plan as stored.
func demoDoc(t *testing.T, st *store.Store) plan.Document {
	t.Helper()
	doc, _, err := st.LoadUpdated(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// pageEntry is the first entry of kind on question n, as the page shows it.
func pageEntry(t *testing.T, f agentFixture, n string, kind plan.CommentKind) *mdplan.ConvEntry {
	t.Helper()
	var find func(cs []mdplan.PageComment) *mdplan.ConvEntry
	find = func(cs []mdplan.PageComment) *mdplan.ConvEntry {
		for _, c := range cs {
			if c.Kind == kind {
				return c.Entry
			}
			if e := find(c.Replies); e != nil {
				return e
			}
		}
		return nil
	}
	return find(f.task(n).Question.Replies)
}

// TestShownAsText: only a "<" outside code is escaped, and a change of spacing alone says so.
func TestShownAsText(t *testing.T) {
	for in, want := range map[string]string{
		"a<b `c<d` e<f":   "a\\<b `c<d` e\\<f",
		"Use ``a<b``.":    "Use ``a<b``.",
		"``a`<b`` <c":     "``a`<b`` \\<c",
		"one ` alone <x":  "one ` alone \\<x",
		"\\` then <y `z`": "\\` then \\<y `z`",
		"already \\<here": "already \\<here",
	} {
		if got := shownAsText(in); got != want {
			t.Errorf("shownAsText(%q) = %q, want %q", in, got, want)
		}
	}
	got := proposedLines([]store.Proposed{{Op: "edit", Plan: "demo", Old: "Use `a  b`.", New: "Use `a b`."}})
	if !strings.Contains(got, "  - Note: only the spacing or line breaks differ\n") {
		t.Errorf("got:\n%s", got)
	}
}

// TestProposedLines: an entry says what each change does to the plan, not only what it's about.
func TestProposedLines(t *testing.T) {
	got := proposedLines([]store.Proposed{
		{Op: "edit", Task: "demo:3.4", Old: "Check the <name> login\nin `a<b`.", New: "Check that there's no login.", Why: "no login there"},
		{Op: "edit", Plan: "demo", Old: "Old line."},
		{Op: "task_status", Task: "demo:1.1", Status: "completed"},
	})
	want := "- Change text in demo:3.4\n  - Before: Check the \\<name> login in `a<b`.\n  - After: Check that there's no login.\n  - Why: no login there\n" +
		"- Remove text in demo\n  - Removed: Old line.\n- Mark demo:1.1 completed\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A change's words name a priority that isn't the default, in the words of the request page (changeText).
func TestDescribeChangePriority(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   store.Proposed
		want string
	}{
		{store.Proposed{Op: "task", Plan: "p", Title: "Tidy", Priority: "low"}, "Add the task “Tidy” to p, Low priority"},
		{store.Proposed{Op: "task", Plan: "p", Title: "Tidy", Priority: "medium"}, "Add the task “Tidy” to p"},
		{store.Proposed{Op: "todo", Plan: "p", Title: "Later"}, "Add the to-do “Later” to p"},
		{store.Proposed{Op: "task_priority", Task: "p:1.2", Priority: "high"}, "Set p:1.2's priority to high"},
	} {
		in, want := tc.in, tc.want
		if got := describeChange(in); got != want {
			t.Errorf("%+v: %q, want %q", in, got, want)
		}
	}
}
