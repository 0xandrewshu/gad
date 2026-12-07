package store

import (
	"context"
	"testing"
)

// TestRequestArtifactMovesVersion: adding an artifact to a request, alone, moves the data version, so an
// open page loads the request again.
func TestRequestArtifactMovesVersion(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	var r Request
	if err := s.Update(ctx, func(tx *Tx) (err error) {
		r, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestGeneral, Body: new("Explain 1.2.")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	before, err := s.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tick()
	if err := s.Update(ctx, func(tx *Tx) error {
		_, err := tx.AddRequestArtifact(ctx, r.Slug, NewRequestArtifact{Kind: "link", Title: "The issue", Target: "https://example.com/1"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if after, err := s.Version(ctx); err != nil || after == before {
		t.Errorf("version %s after the artifact, %s before, %v", after, before, err)
	}
}

// TestRequestNoteTextMovesVersion: editing a request note's text, alone, moves the data version too.
func TestRequestNoteTextMovesVersion(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	var a RequestArtifact
	if err := s.Update(ctx, func(tx *Tx) error {
		r, err := tx.CreateRequest(ctx, NewRequest{Kind: RequestGeneral, Body: new("Explain 1.2.")})
		if err != nil {
			return err
		}
		a, err = tx.AddRequestArtifact(ctx, r.Slug, NewRequestArtifact{Kind: "note", Title: "Findings", Text: new("first")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	before, err := s.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tick()
	if err := s.Update(ctx, func(tx *Tx) error { return tx.SetArtifactText(ctx, a.ID, "second") }); err != nil {
		t.Fatal(err)
	}
	if after, err := s.Version(ctx); err != nil || after == before {
		t.Errorf("version %s after the new text, %s before, %v", after, before, err)
	}
}
