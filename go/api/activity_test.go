package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

func (f fixture) activity(query string) Activity {
	f.t.Helper()
	w := request(f.h, "GET", "/api/activity?"+query, "localhost")
	var a Activity
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || w.Code != http.StatusOK {
		f.t.Fatalf("%d %s", w.Code, w.Body)
	}
	return a
}

// as makes a change to the plan as a session of its own.
func (f fixture) as(session, command string, fn func(*plan.Document)) {
	f.t.Helper()
	ctx := context.Background()
	f.st.SetChange(store.Change{Command: command, Session: session, Agent: "claude-code", Cwd: "~/shop"})
	doc, err := f.st.Load(ctx, "demo")
	if err != nil {
		f.t.Fatal(err)
	}
	fn(&doc)
	if _, err := f.st.Save(ctx, doc); err != nil {
		f.t.Fatal(err)
	}
}

func said(e ActivityEntry) string {
	var b strings.Builder
	for _, p := range e.Sentence {
		b.WriteString(p.Text)
	}
	return b.String()
}

func TestActivity(t *testing.T) {
	f := newFixture(t)
	if w := f.answer("1.1", "A", "fine"); w.Code != http.StatusOK {
		t.Fatal(w.Body)
	}
	f.as("human", "blockers update", func(d *plan.Document) { // closed, as its review would
		now := "2026-12-01T12:00:00Z"
		for i := range d.Blockers {
			if d.Blockers[i].Slug == "1.1" || d.Blockers[i].Outcome != nil {
				d.Blockers[i].ResolvedAt = &now
			}
		}
	})
	f.as("s1", "tasks update", func(d *plan.Document) {
		for i := range d.Tasks {
			if d.Tasks[i].Slug == "1.3" {
				d.Tasks[i].Status = plan.StatusInProgress
			}
		}
	})
	a := f.activity("who=agent")
	if len(a.Entries) != 1 || a.Total != 1 {
		t.Fatalf("%+v", a)
	}
	e := a.Entries[0]
	if said(e) != "Started 1.3 Build it" || e.Kind != "task" || e.Plan.Slug != "demo" || e.Session != "s1" || e.Agent != "claude-code" ||
		e.Directory != "~/shop" || e.ByUser || len(e.Changes) != 1 || e.Changes[0].Command != "tasks update" {
		t.Errorf("%+v", e)
	}
	if n := len(f.activity("kind=file").Entries); n != 0 {
		t.Errorf("%d entries about files", n)
	}
	for _, e := range f.activity("who=user").Entries {
		if !e.ByUser {
			t.Errorf("not the user's: %+v", e)
		}
	}

	// Undo it, and undo that.
	undo := func(id, session string) {
		t.Helper()
		f.st.SetChange(store.Change{Command: store.CommandUndo, Session: session})
		if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
			_, err := tx.Undo(context.Background(), []string{id}, "")
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	undo(e.Changes[0].ID, "s1")
	a = f.activity("who=agent")
	if len(a.Entries) != 2 || said(a.Entries[0]) != "Undid: Started 1.3 Build it" || a.Entries[1].Undone != "all" {
		t.Fatalf("after an undo: %+v", a.Entries)
	}
	undo(a.Entries[0].Changes[0].ID, "s1")
	a = f.activity("who=agent")
	if len(a.Entries) != 3 || !strings.HasPrefix(said(a.Entries[0]), "Undid an undo: ") || a.Entries[1].Undone != "all" || a.Entries[2].Undone != "" {
		t.Fatalf("after undoing that: %+v", a.Entries)
	}

	for _, q := range []string{"who=me", "kind=nope"} {
		if w := request(f.h, "GET", "/api/activity?"+q, "localhost"); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, w.Code)
		}
	}

	// History outlives the plan.
	f.st.SetChange(store.Change{Command: "plans delete", Session: "human"}) // an agent may not delete a plan with an open question
	doc, _ := f.st.Load(context.Background(), "demo")
	if _, err := f.st.Delete(context.Background(), doc.Plan.ID); err != nil {
		t.Fatal(err)
	}
	a = f.activity("plan=demo")
	if e := a.Entries[0]; said(e) != "Deleted the plan "+doc.Plan.Title || !e.Plan.Deleted || e.Kind != "plan" {
		t.Errorf("after the plan is deleted: %+v", e)
	}
	if e := a.Entries[1]; e.Plan.Title != doc.Plan.Title {
		t.Errorf("an older entry of it: %+v", e)
	}
}

// TestActivityPages: every entry is on one page, once, with how many there are in all.
func TestActivityPages(t *testing.T) {
	f := newFixture(t)
	for n := range defaultPageSize + 5 {
		f.as(fmt.Sprintf("s%d", n), "tasks update", func(d *plan.Document) { text := fmt.Sprint(n); d.Tasks[0].Design = &text })
	}
	const all = defaultPageSize + 6 // those, and the plan being stored
	seen := map[string]bool{}
	for _, tc := range []struct {
		query string
		want  int
	}{{"", defaultPageSize}, {"page=2", 6}} {
		a := f.activity(tc.query)
		if len(a.Entries) != tc.want || a.Total != all {
			t.Errorf("%q: %d entries of %d, want %d of %d", tc.query, len(a.Entries), a.Total, tc.want, all)
		}
		for _, e := range a.Entries {
			if seen[e.ID] {
				t.Errorf("%s twice", e.ID)
			}
			seen[e.ID] = true
		}
	}
	// Past the end is the last page, and a kind is counted over every page.
	if a := f.activity("page=9&size=10"); len(a.Entries) != 1 {
		t.Errorf("past the end: %d entries", len(a.Entries))
	}
	if a := f.activity("kind=task&size=10"); len(a.Entries) != 10 || a.Total != all-1 {
		t.Errorf("tasks: %d entries of %d", len(a.Entries), a.Total)
	}
	for _, q := range []string{"page=0", "page=x", "size=0", "size=101"} {
		if w := request(f.h, "GET", "/api/activity?"+q, "localhost"); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
}

// tag and not_tag reach the store's filter: the demo plan has the tag ui after this.
func TestActivityByTag(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	err := f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		_, err = tx.SetPlanTags(ctx, doc.Plan.ID, []string{"ui"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	all := len(f.activity("").Entries)
	for q, want := range map[string]int{"tag=ui": all, "tag=cli&tag=ui": all, "tag=cli": 0, "not_tag=ui": 0, "not_tag=cli": all} {
		if got := len(f.activity(q).Entries); got != want || all == 0 {
			t.Errorf("%s: %d entries, want %d of %d", q, got, want, all)
		}
	}
}

// since keeps the entries the review pills count: changes to the plan's text after the user's or an AI's last review.
// A change to a task's priority isn't one, and a plan never reviewed by an AI counts every change to its text.
func TestActivitySinceReview(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	design := func(text string) func(*plan.Document) { return func(d *plan.Document) { d.Tasks[0].Design = &text } }
	f.as("s1", "tasks update", design("before"))
	err := f.st.UpdateAs(ctx, store.Change{Actor: "user", Command: "plans review", Session: "human"}, func(tx *store.Tx) error {
		id, err := tx.PlanIDBySlug(ctx, "demo")
		if err != nil {
			return err
		}
		_, err = tx.SetHumanReview(ctx, id, true)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f.as("s2", "tasks update", design("after"))
	f.as("s3", "tasks update", func(d *plan.Document) { d.Tasks[0].Priority = plan.PriorityHigh })
	f.as("s4", "tasks update", design("later"))
	got := func(q string) (sessions []string) {
		for _, e := range f.activity(q).Entries {
			sessions = append(sessions, e.Session)
		}
		return sessions
	}
	if s := got("plan=demo&since=human"); fmt.Sprint(s) != "[s4 s2]" {
		t.Errorf("since your review: %v, want [s4 s2]", s)
	}
	// Never reviewed by an AI: every change to the text, the one before your review (s1) too, and not s3's, which
	// changed only a priority. (Your review's own change counts here only because this history has no earlier state of
	// the plan's row; a real database starts with a baseline of every row.)
	ai := got("plan=demo&since=ai")
	for _, s := range []string{"s1", "s2", "s4"} {
		if !slices.Contains(ai, s) {
			t.Errorf("since no AI review: %v, want %s in it", ai, s)
		}
	}
	if slices.Contains(ai, "s3") {
		t.Errorf("since no AI review: %v, want no s3 (a priority isn't the text)", ai)
	}
	if a := f.activity("plan=nope&since=human"); len(a.Entries) != 0 {
		t.Errorf("no such plan: %d entries", len(a.Entries))
	}
	for _, q := range []string{"since=human", "plan=demo&since=you"} {
		if w := request(f.h, "GET", "/api/activity?"+q, "localhost"); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
}
