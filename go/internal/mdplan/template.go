package mdplan

import (
	_ "embed"
	"strings"
)

// templateMD is the /plan-create skill's PLAN TEMPLATE without its example rows, placeholders
// kept, so the two compare line for line (TestTemplateMatchesSkill). A plan started from a title
// (`gad plans create '{"title": …}'`) is this, filled in by Template.
//
//go:embed template.md
var templateMD string

// The template's placeholders that Template fills in.
const (
	titlePlaceholder     = "# <Plan Title>"
	objectivePlaceholder = "<1–2 sentence objective.>"
	createdPlaceholder   = "- **Created**: YYYY-MM-DD"
	originPrefix         = "- **Origin**: "
	relatedPrefix        = "- **Related Plans**: "
)

// Template returns a new plan's markdown: the embedded template with its title, objective and
// Created date (YYYY-MM-DD) filled in, and (none) on the Origin and Related Plans lines. An empty
// objective drops the objective paragraph. The result parses with Parse like any plan file.
func Template(title, objective, date string) string {
	lines := strings.Split(templateMD, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		switch {
		case l == titlePlaceholder:
			l = "# " + title
		case l == objectivePlaceholder:
			if objective == "" {
				i++ // and the blank line after it
				continue
			}
			l = objective
		case l == createdPlaceholder:
			l = "- **Created**: " + date
		case strings.HasPrefix(l, originPrefix):
			l = originPrefix + "(none)"
		case strings.HasPrefix(l, relatedPrefix):
			l = relatedPrefix + "(none)"
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}
