package mdplan

import (
	"strings"
	"testing"

	"gad/internal/plan"
)

func TestVersion(t *testing.T) {
	const (
		id = "01a239c3-931c-73ff-896f-c44d0198d9ff"
		v  = "2026-12-03T04:40:28.517343Z"
	)
	for src, want := range map[string]string{
		"# Demo <!-- gad:plan:" + id + " " + v + " -->\n":               v,
		"# Demo <!-- gad:plan:" + id + " " + v + " -->\r\n\r\nText\r\n": v,
		"# Demo <!-- gad:plan:" + id + " 2026-12-03T04:40:28Z -->\n":    "2026-12-03T04:40:28Z", // a row from before microseconds
		"# Demo <!-- gad:plan:" + id + " -->\n":                         "",
		"# Demo\n":                                                      "",
		"":                                                              "",
		"# Demo\n\n## Notes <!-- gad:note:" + id + " " + v + " -->\n":           "", // only the title's counts
		"```\n# Not it <!-- gad:plan:" + id + " " + v + " -->\n```\n\n# Demo\n": "",
		"# Demo <!-- gad:plan:" + id + " yesterday -->\n":                       "",
	} {
		if got := Version([]byte(src)); got != want {
			t.Errorf("Version(%q) = %q, want %q", src, got, want)
		}
	}

	// The version isn't part of the plan: a file with one reads the same as without.
	d := plan.Document{Plan: plan.Plan{ID: id, Slug: "demo", Title: "Demo"}}
	md := RenderAt(d, v)
	if Version(md) != v || Version(Render(d)) != "" {
		t.Errorf("rendered versions: %q, %q", Version(md), Version(Render(d)))
	}
	got, _, err := Parse(md, "demo", plan.NewID)
	if err != nil || got.Plan.ID != id || got.Plan.Title != "Demo" {
		t.Errorf("parse: %v %+v\n%s", err, got.Plan, strings.SplitN(string(md), "\n", 2)[0])
	}
}
