package store

import (
	"context"
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestUndoSectionsAndLog: an edit to Project Background, a cleared section and an added Work Log entry each undo, and a
// change from before the sections had columns, which touched notes, is refused.
func TestUndoSectionsAndLog(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	d := save(t, s, basic(t)).Doc
	last := func() (id string) {
		t.Helper()
		if err := s.DB().QueryRow(`SELECT max(id) FROM changes`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	user := Change{Actor: "user", Command: "test", Session: "human"} // Agent Instructions are theirs to change
	undo := func(id string) error {
		t.Helper()
		tick()
		return s.UpdateAs(ctx, user, func(tx *Tx) error { _, err := tx.Undo(ctx, []string{id}, UndoStop); return err })
	}
	stored := func() plan.Document {
		t.Helper()
		got, err := s.Load(ctx, d.Plan.Slug)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	text := func(kind plan.NoteKind) string {
		t.Helper()
		var out []string
		for _, n := range stored().Notes {
			if n.Kind == kind {
				out = append(out, n.Body)
			}
		}
		return strings.Join(out, "|")
	}
	edit := func(f func(*plan.Document)) string {
		t.Helper()
		tick()
		doc := stored()
		f(&doc)
		if err := s.UpdateAs(ctx, user, func(tx *Tx) error { _, err := tx.Save(ctx, doc); return err }); err != nil {
			t.Fatal(err)
		}
		return last()
	}
	was := text(plan.NoteBackground)

	// An edit to the section undoes to the text before it.
	c := edit(func(doc *plan.Document) {
		for i := range doc.Notes {
			if doc.Notes[i].Kind == plan.NoteBackground {
				doc.Notes[i].Body = "Rewritten."
			}
		}
	})
	if err := undo(c); err != nil {
		t.Fatal(err)
	}
	if got := text(plan.NoteBackground); got != was {
		t.Errorf("after undoing the edit: %q, want %q", got, was)
	}

	// A cleared section comes back, and a new one goes.
	c = edit(func(doc *plan.Document) { doc.Notes = nil })
	if text(plan.NoteBackground) != "" {
		t.Fatal("the section wasn't cleared")
	}
	if err := undo(c); err != nil {
		t.Fatal(err)
	}
	if got := text(plan.NoteBackground); got != was {
		t.Errorf("after undoing the clear: %q, want %q", got, was)
	}
	c = edit(func(doc *plan.Document) {
		doc.Notes = append(doc.Notes, plan.Note{ID: plan.NewID(), PlanID: doc.Plan.ID, Kind: plan.NoteInstructions, Body: "Ask first."})
	})
	if err := undo(c); err != nil {
		t.Fatal(err)
	}
	if got := text(plan.NoteInstructions); got != "" {
		t.Errorf("after undoing the new section: %q", got)
	}

	// A Work Log entry goes, and comes back with its ID when its delete is undone.
	entry := plan.Note{ID: plan.NewID(), PlanID: d.Plan.ID, TaskID: plan.NullID(d.Tasks[0].ID), Kind: plan.NoteLog, Body: "- Did it."}
	c = edit(func(doc *plan.Document) { doc.Notes = append(doc.Notes, entry) })
	if err := undo(c); err != nil {
		t.Fatal(err)
	}
	if got := text(plan.NoteLog); got != "" {
		t.Errorf("after undoing the entry: %q", got)
	}
	edit(func(doc *plan.Document) { doc.Notes = append(doc.Notes, entry) })
	c = edit(func(doc *plan.Document) {
		doc.Notes = doc.Notes[:0]
		for _, n := range stored().Notes {
			if n.Kind != plan.NoteLog {
				doc.Notes = append(doc.Notes, n)
			}
		}
	})
	if err := undo(c); err != nil {
		t.Fatal(err)
	}
	if got := stored().Notes; len(got) != 2 || got[1].ID != entry.ID || got[1].Body != entry.Body {
		t.Errorf("after undoing the delete: %+v", got)
	}

	// A change that touched notes, as history from before the sections had columns has, can't be undone.
	const old = "01900000-0000-7000-8000-000000000001"
	if _, err := s.DB().Exec(`INSERT INTO changes (id, actor, command, created_at) VALUES (?, 'a', 'notes update', '2026-01-01T00:00:00Z')`, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO change_items (id, change_id, plan_id, entity, row_id, op, row, created_at)
		VALUES ('01900000-0000-7000-8000-000000000002', ?, ?, 'notes', '01900000-0000-7000-8000-000000000003', 'update', '{"kind": "background", "body": "Old."}', '2026-01-01T00:00:00Z')`, old, d.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if err := undo(old); err == nil || !strings.Contains(err.Error(), "can't be undone") {
		t.Errorf("undo of a change to notes: %v, want it refused", err)
	}
}
