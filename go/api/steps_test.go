package api

import (
	"os"
	"strings"
	"testing"
)

// TestStepsMatchTheSkill: the steps that a close or archive request checks are the ones /plan-complete has.
func TestStepsMatchTheSkill(t *testing.T) {
	skill, err := os.ReadFile("../../.claude/skills/plan-complete/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for name, steps := range map[string]string{"close": closeSteps, "archive": archiveSteps} {
		_, rest, ok := strings.Cut(string(skill), "<!-- steps:"+name+" -->\n")
		in, _, ok2 := strings.Cut(rest, "<!-- /steps:"+name+" -->")
		if !ok || !ok2 {
			t.Errorf("/plan-complete has no steps:%s block", name)
			continue
		}
		if in != steps {
			t.Errorf("the %s steps differ: change go/api/steps/%s.md and the skill together.\nskill:\n%s\ngad:\n%s", name, name, in, steps)
		}
	}
}
