package mdplan

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gad/internal/plan"
)

// skillTemplate reads the ```markdown block under ## PLAN TEMPLATE in the /plan-create skill and
// drops its example lines by a fixed rule: Task List rows below the
// separator, the "### Task 1.1 — <title>" entry with its four field lines, and the Work Log's
// "### Task 1.1" with its "- <what happened…>" line. Runs of blank lines left behind become one.
func skillTemplate(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("../../../.claude/skills/plan-create/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	i := strings.Index(s, "## PLAN TEMPLATE")
	if i < 0 {
		t.Fatal("SKILL.md: no ## PLAN TEMPLATE")
	}
	s = s[i:]
	start := strings.Index(s, "```markdown\n")
	if start < 0 {
		t.Fatal("SKILL.md: no ```markdown block under ## PLAN TEMPLATE")
	}
	s = s[start+len("```markdown\n"):]
	end := strings.Index(s, "\n```\n")
	if end < 0 {
		t.Fatal("SKILL.md: the template block isn't closed")
	}
	sepRe := regexp.MustCompile(`^\|[-|]+\|$`)
	var out []string
	afterSep, skip := false, 0
	for _, l := range strings.Split(s[:end+1], "\n") {
		switch {
		case skip > 0:
			skip--
			continue
		case sepRe.MatchString(l):
			afterSep = true
			out = append(out, l)
			continue
		case afterSep && strings.HasPrefix(l, "|"):
			continue
		}
		afterSep = false
		switch l {
		case "### Task 1.1 — <title>":
			skip = 5 // the blank line and the four field lines
			continue
		case "### Task 1.1":
			skip = 1 // its "- <what happened…>" line
			continue
		}
		out = append(out, l)
	}
	return regexp.MustCompile(`\n{3,}`).ReplaceAllString(strings.Join(out, "\n"), "\n\n")
}

// TestTemplateMatchesSkill keeps the embedded template in step with the /plan-create skill. When it
// fails, copy the skill's PLAN TEMPLATE block into go/internal/mdplan/template.md again, minus the
// example lines skillTemplate drops.
func TestTemplateMatchesSkill(t *testing.T) {
	want := skillTemplate(t)
	if templateMD != want {
		got, wl := strings.Split(templateMD, "\n"), strings.Split(want, "\n")
		for i := 0; i < len(got) || i < len(wl); i++ {
			var g, w string
			if i < len(got) {
				g = got[i]
			}
			if i < len(wl) {
				w = wl[i]
			}
			if g != w {
				t.Fatalf("template.md differs from SKILL.md's PLAN TEMPLATE at line %d:\n  template.md: %q\n  SKILL.md:    %q", i+1, g, w)
			}
		}
	}
}

// TestTemplateParses checks a filled-in template is a valid, empty plan: every section, no phases
// or tasks, and no warnings (the Origin and Related Plans lines say (none)).
func TestTemplateParses(t *testing.T) {
	for _, objective := range []string{"Ship the thing.", ""} {
		md := Template("Demo plan", objective, "2026-12-01")
		for _, ph := range []string{"<Plan Title>", "YYYY-MM-DD", "<1–2 sentence objective.>", "<parent plan path"} {
			if strings.Contains(md, ph) {
				t.Errorf("objective %q: placeholder %q left in", objective, ph)
			}
		}
		doc, warnings, err := Parse([]byte(md), "2026-12-01-demo-plan", plan.SeqIDs())
		if err != nil {
			t.Fatalf("objective %q: %v", objective, err)
		}
		if len(warnings) > 0 {
			t.Errorf("objective %q: warnings %+v", objective, warnings)
		}
		if doc.Plan.Title != "Demo plan" || doc.Plan.CreatedAt == nil || *doc.Plan.CreatedAt != "2026-12-01" {
			t.Errorf("objective %q: header %+v", objective, doc.Plan)
		}
		if got := doc.Plan.Objective; (objective == "") != (got == nil) || (got != nil && *got != objective) {
			t.Errorf("objective %q: got %v", objective, got)
		}
		if len(doc.Phases) != 0 || len(doc.Tasks) != 0 || len(doc.Blockers) != 0 || len(doc.Links) != 0 {
			t.Errorf("objective %q: want no phases, tasks, blockers or links: %d %d %d %d", objective, len(doc.Phases), len(doc.Tasks), len(doc.Blockers), len(doc.Links))
		}
		if err := doc.Validate(); err != nil {
			t.Errorf("objective %q: %v", objective, err)
		}
	}
}
