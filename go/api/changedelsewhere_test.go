package api

import (
	"net/http"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// elsewhereEntries are the entries on question n that say what was changed elsewhere.
func elsewhereEntries(f fixture, n string) []mdplan.PageComment {
	var out []mdplan.PageComment
	for _, c := range f.task(n).Question.Replies {
		if c.Entry != nil && c.Entry.Elsewhere {
			out = append(out, c)
		}
	}
	return out
}

// A question dropped with the CLI says so in its Conversation, with Undo; what the page did there doesn't.
func TestChangedElsewhere(t *testing.T) {
	f := newFixture(t)
	if w := f.answer("1.1", "A", "fine"); w.Code != http.StatusOK {
		t.Fatal(w.Body)
	}
	if got := elsewhereEntries(f, "1.1"); len(got) != 0 {
		t.Fatalf("the page's own answer is an entry: %+v", got)
	}
	f.as("s1", "blockers update", func(d *plan.Document) {
		now := "2026-12-11T12:00:00Z"
		for i := range d.Blockers {
			if d.Blockers[i].Slug == "1.2" {
				why := plan.MarkDropped + " covered by 1.3"
				d.Blockers[i].Outcome, d.Blockers[i].ResolvedAt = &why, &now
			}
		}
	})
	if got := elsewhereEntries(f, "1.1"); len(got) != 0 {
		t.Fatalf("the page's own answer is an entry: %+v", got)
	}
	got := elsewhereEntries(f, "1.2")
	if len(got) != 1 || got[0].Kind != plan.CommentChanged || got[0].Entry.ID == "" || got[0].Entry.UndoneAt != "" ||
		!strings.Contains(got[0].BodyHTML, "Dropped it: covered by 1.3") || !strings.Contains(got[0].BodyHTML, "gad blockers update") {
		t.Fatalf("entries: %+v", got)
	}
	f.st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "human"})
	if w := f.post("/api/undo", `{"changes": ["`+got[0].Entry.ID+`"]}`); w.Code != http.StatusOK {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	if got := elsewhereEntries(f, "1.2"); len(got) != 1 || got[0].Entry.UndoneAt == "" {
		t.Errorf("after the undo: %+v", got)
	}
}
