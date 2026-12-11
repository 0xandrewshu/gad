package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// TestEditTags: the Plans page puts tags on several plans and takes others off in one call. Each plan keeps the tags
// it had that the call doesn't name, and a call that's refused saves nothing on any plan.
func TestEditTags(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	doc, _, err := mdplan.Parse([]byte(demo), "two", plan.NewID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Save(ctx, doc); err != nil {
		t.Fatal(err)
	}
	// An agent tagged "two" before the page's call: the call keeps that tag.
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.SetPlanTags(ctx, doc.Plan.ID, []string{"agent-set", "old"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	tags := func(slug string) []string {
		t.Helper()
		d, err := f.st.Load(ctx, slug)
		if err != nil {
			t.Fatal(err)
		}
		return d.Plan.Tags
	}

	w := f.post("/api/plans/tags", `{"plans": ["demo", "two"], "add": ["ui", "batch-2"], "remove": ["old"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", w.Code, w.Body)
	}
	var out TagsOutput
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	want := TagsOutput{Plans: []PlanTags{{"demo", []string{"batch-2", "ui"}}, {"two", []string{"agent-set", "batch-2", "ui"}}}}
	if !slices.EqualFunc(out.Plans, want.Plans, func(a, b PlanTags) bool { return a.Slug == b.Slug && slices.Equal(a.Tags, b.Tags) }) {
		t.Errorf("answer: %+v, want %+v", out, want)
	}
	if got := tags("two"); !slices.Equal(got, []string{"agent-set", "batch-2", "ui"}) {
		t.Errorf("two's tags: %v", got)
	}

	// Taking off the last tag clears them, and answers [] rather than null.
	w = f.post("/api/plans/tags", `{"plans": ["demo"], "remove": ["ui", "batch-2"]}`)
	if w.Code != http.StatusOK || w.Body.String() != `{"plans":[{"slug":"demo","tags":[]}]}`+"\n" {
		t.Errorf("clear: %d %s", w.Code, w.Body)
	}
	if got := tags("demo"); got != nil {
		t.Errorf("demo's tags after clearing: %v", got)
	}

	for _, c := range []struct {
		name, body string
		code       int
	}{
		{"no plans", `{"plans": [], "add": ["x"]}`, http.StatusBadRequest},
		{"no tags", `{"plans": ["two"]}`, http.StatusBadRequest},
		{"bad tag", `{"plans": ["two"], "add": ["Bad Tag"]}`, http.StatusBadRequest},
		{"both ways", `{"plans": ["two"], "add": ["x"], "remove": ["x"]}`, http.StatusBadRequest},
		{"unknown field", `{"plans": ["two"], "tags": ["x"]}`, http.StatusBadRequest},
		{"no such plan", `{"plans": ["two", "nope"], "add": ["x"]}`, http.StatusNotFound},
	} {
		if w := f.post("/api/plans/tags", c.body); w.Code != c.code {
			t.Errorf("%s: %d %s, want %d", c.name, w.Code, w.Body, c.code)
		}
	}
	if got := tags("two"); !slices.Equal(got, []string{"agent-set", "batch-2", "ui"}) {
		t.Errorf("a refused call changed two's tags: %v", got)
	}

	// Another website's page can't tag plans.
	if w := f.post("/api/plans/tags", `{"plans": ["two"], "add": ["x"]}`, header{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}); w.Code != http.StatusForbidden {
		t.Errorf("cross-site: %d %s", w.Code, w.Body)
	}
}
