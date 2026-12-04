package plan

import (
	"maps"
	"strings"
	"testing"
)

func TestNoteSlugs(t *testing.T) {
	got := noteSlugs([]slugNote{
		{id: "a", kind: "header"},
		{id: "b", kind: "background"},
		{id: "c", kind: "background"},
		{id: "d", kind: "breakdown"},
		{id: "e", kind: "breakdown", task: "1.1"},
		{id: "f", kind: "breakdown", task: "2B.1"},
		{id: "g", kind: "log", task: "1.2"},
		{id: "h", kind: "log", task: "1.2"},
		{id: "i", kind: "log", task: "1.2"},
		{id: "j", kind: "task_list_intro"},
	})
	want := map[string]string{
		"a": "header_1", "b": "background_1", "c": "background_2", "d": "breakdown_1",
		"e": "breakdown_task_1.1", "f": "breakdown_task_2B.1",
		"g": "log_task_1.2", "h": "log_task_1.2_2", "i": "log_task_1.2_3", "j": "task_list_intro_1",
	}
	if !maps.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestBlockerSlugs(t *testing.T) {
	got := blockerSlugs([]slugBlocker{
		{id: "a", kind: "task", task: "1.2", waitsOn: "1.1"},
		{id: "b", kind: "task", task: "1.2", waitsOn: "plan-b:1.1"},
		{id: "c", kind: "task", task: "1.2", waitsOn: "1.1"}, // the same pair twice: a counter
		{id: "d", kind: "date", task: "1.3", notBefore: "2026-12-04"},
		{id: "e", kind: "date", task: "1.3", notBefore: "2026-12-05T09:00:00Z"},
		{id: "f", kind: "user", task: "1.4"},
		{id: "g", kind: "user", task: "1.4"},
		{id: "h", kind: "external", task: "1.4"},
		{id: "i", kind: "user", task: "1.5"},
		{id: "j", kind: "task", task: "1.6"}, // no target: counted
		{id: "k", kind: "date", task: "1.6"}, // no day: counted
	})
	want := map[string]string{
		"a": "task_1.2_1.1", "b": "task_1.2_plan-b:1.1", "c": "task_1.2_1.1_2",
		"d": "date_1.3_2026-12-04", "e": "date_1.3_2026-12-05",
		"f": "user_1.4_1", "g": "user_1.4_2", "h": "external_1.4_1", "i": "user_1.5_1",
		"j": "task_1.6_1", "k": "date_1.6_1",
	}
	if !maps.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestLinkSlugs(t *testing.T) {
	got := linkSlugs([]slugLink{
		{id: "a", kind: "related", from: "plan", to: "plan-b"},
		{id: "b", kind: "origin", from: "plan", to: "2026-11-28-bulk-crud"},
		{id: "c", kind: "replaced_by", from: "1.2", to: "plan-b:3.1"},
		{id: "d", kind: "related", from: "1.2", to: "1.1"},
		{id: "e", kind: "related", from: "plan", to: "PR #12", orphan: true},
		{id: "f", kind: "related", from: "plan", to: "PR  #12!", orphan: true},
		{id: "g", kind: "related", from: "plan", to: "plan-b"},
		{id: "h", kind: "related", from: "plan", to: ""}, // a target with no name
	})
	want := map[string]string{
		"a": "related_plan_plan-b", "b": "origin_plan_2026-11-28-bulk-crud",
		"c": "replaced_by_1.2_plan-b:3.1", "d": "related_1.2_1.1",
		"e": "related_plan_pr-12", "f": "related_plan_pr-12_2", "g": "related_plan_plan-b_2",
		"h": "related_plan_ref",
	}
	if !maps.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestSlugSafe(t *testing.T) {
	for in, want := range map[string]string{
		"PR #12":                       "pr-12",
		"":                             "ref",
		"  !!  ":                       "ref",
		"--a--b--":                     "a-b",
		"plans/plan-b.md":              "plans-plan-b.md",
		"plan-b:3.1":                   "plan-b:3.1",
		"Ünïcode café":                 "n-code-caf",
		"https://example.com/x?y=1":    "https:-example.com-x-y-1",
		strings.Repeat("ab ", 40):      strings.TrimRight(strings.Repeat("ab-", 20), "-"),
		strings.Repeat("a", 59) + " b": strings.Repeat("a", 59),
	} {
		if got := slugSafe(in); got != want {
			t.Errorf("slugSafe(%q) = %q, want %q", in, got, want)
		}
		if got := slugSafe(in); len(got) > maxSafe {
			t.Errorf("slugSafe(%q) is %d long", in, len(got))
		}
	}
}

// TestValidateIgnoresDerivedSlugs: the store derives note, blocker and link slugs, so Validate
// takes any, duplicates and empty ones included.
func TestValidateIgnoresDerivedSlugs(t *testing.T) {
	d := withRefs(t)
	d.Blockers[0].Slug, d.Blockers[1].Slug = "", "Not A Slug"
	d.Links[0].Slug, d.Links[1].Slug = "x", "x"
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
}

// TestDeriveSlugs: a document derives the same slugs the store gives it, naming targets in other
// plans by their display refs.
func TestDeriveSlugs(t *testing.T) {
	d := withRefs(t)
	for i := range d.Blockers {
		d.Blockers[i].Slug = ""
	}
	for i := range d.Links {
		d.Links[i].Slug = ""
	}
	d.DeriveSlugs()
	var got []string
	for _, b := range d.Blockers {
		got = append(got, b.Slug)
	}
	for _, l := range d.Links {
		got = append(got, l.Slug)
	}
	want := "task_1.2_1.1 user_1.2_1 task_1.3_plan-b:1.1 date_1.3_2026-12-04 external_1.3_1 " +
		"origin_plan_plans-2026-11-29-plan-editing.md related_plan_plan-b replaced_by_1.4_1.3 related_1.4_pr-12"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
}

func TestTaskSlugAfter(t *testing.T) {
	doc := Document{}
	for _, want := range []string{"1.5B", "1.5C", "1.5D"} {
		if got := TaskSlugAfter(doc, "1.5"); got != want {
			t.Errorf("after 1.5: %s, want %s", got, want)
		}
		doc.Tasks = append(doc.Tasks, Task{Slug: want})
	}
	for slug, want := range map[string]string{"1.5B": "1.5E", "2B.1": "2B.1B", "1.5Y": "1.5ZB"} {
		if got := TaskSlugAfter(doc, slug); got != want || CompareSlugs(slug, got) >= 0 || !ValidTaskSlug(got) {
			t.Errorf("after %s: %s, want %s", slug, got, want)
		}
	}
}
