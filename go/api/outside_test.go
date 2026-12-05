package api

import (
	"context"
	"encoding/json"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
)

// TestNameOutside: a task in another plan is named, with what it needs from the user until they've done it.
func TestNameOutside(t *testing.T) {
	f := newFixture(t)
	other := f.add("other", "")
	f.add("waits", "", "| 1.4 | 1.3 | task | | open |", "| 1.4 | other:1.5 | task | | open |")
	check := func(want string) {
		t.Helper()
		var p mdplan.Page
		if err := json.Unmarshal(request(f.h, "GET", "/api/plans/waits", "localhost").Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		for _, q := range p.Questions {
			for _, w := range q.WaitsOn {
				if w.Text == "other:1.5" {
					if w.TextHTML != want {
						t.Errorf("other:1.5 reads %q, want %q", w.TextHTML, want)
					}
					return
				}
			}
		}
		t.Fatalf("no question waits on other:1.5: %+v", p.Questions)
	}
	check("Ship it (other:1.5), which waits for you: “say <code>yes</code>”")
	for i := range other.Blockers {
		if b := &other.Blockers[i]; b.Kind == plan.BlockerAction {
			at := "2026-12-04T00:00:00Z"
			b.ResolvedAt = &at
		}
	}
	if _, err := f.st.Save(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	check("Ship it (other:1.5)")
}
