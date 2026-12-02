package store

import (
	"context"
	"strings"
	"testing"

	"gad/internal/plan"
)

func TestListOrder(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if got, err := s.List(ctx); err != nil || len(got) != 0 {
		t.Fatalf("empty database: %v, %v", got, err)
	}
	for _, p := range []struct {
		slug    string
		created *string
	}{
		{"z-no-date", nil},
		{"late", str("2026-11-20")},
		{"b-same-day", str("2026-11-04")},
		{"a-same-day", str("2026-11-04")},
		{"early", str("2025-12-31")},
	} {
		d := plan.Document{Plan: plan.Plan{ID: plan.NewID(), Slug: p.slug, Title: p.slug, CreatedAt: p.created}}
		save(t, s, d)
	}
	got, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var slugs []string
	for _, p := range got {
		slugs = append(slugs, p.Slug)
	}
	if want := "early a-same-day b-same-day late z-no-date"; strings.Join(slugs, " ") != want {
		t.Fatalf("order %v, want %s", slugs, want)
	}
	if got[4].CreatedAt != nil || *got[0].CreatedAt != "2025-12-31" {
		t.Errorf("created_at not carried through: %+v", got)
	}
}
