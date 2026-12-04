package mdplan

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
)

// Artifacts in markdown. "## Artifacts" is a table under
// the Task List: one row per file or web page, "| [Note 1](notes/x.md) | Title | 1.1, 1.2 |", with plan
// under Tasks for the plan as a whole. A task's Brief comments end with short links to its own,
// "; [Note 1](notes/x.md), [Link 1](https://…)", drawn from the table and taken off by parse.

// shortLink is an artifact's link in markdown. CheckTarget keeps its target free of what would end it.
func shortLink(a plan.Artifact) string { return "[" + a.Label() + "](" + a.Target + ")" }

// shortLinks is what a task's Brief comments end with: its artifacts, in label order.
func shortLinks(t plan.Task, d plan.Document) string {
	var out []string
	for _, a := range d.Artifacts {
		if slices.Contains(a.TaskIDs, t.ID) {
			out = append(out, shortLink(a))
		}
	}
	return strings.Join(out, ", ")
}

func joinShortLinks(cell, links string) string {
	if cell == "" || links == "" {
		return cell + links
	}
	return cell + "; " + links
}

func renderArtifacts(d plan.Document) string {
	var b strings.Builder
	b.WriteString("## " + artifactsHeading + "\n\n" + tableHead(artifactColumns))
	for _, a := range d.Artifacts {
		tasks := "plan"
		if len(a.TaskIDs) > 0 {
			slugs := make([]string, len(a.TaskIDs))
			for i, id := range a.TaskIDs {
				t, _ := taskByID(d, id)
				slugs[i] = t.Slug
			}
			tasks = strings.Join(slugs, ", ")
		}
		b.WriteString(row(shortLink(a), cell(a.Title), tasks+" "+idComment(idArtifact, a.ID)))
	}
	return b.String()
}

// HasArtifacts reports whether a plan's markdown has an "## Artifacts" section. One without it was
// written before gad had it, and says nothing about the plan's artifacts.
func HasArtifacts(src []byte) bool {
	lines := strings.Split(string(src), "\n")
	fence := fences(lines)
	for i := range lines {
		if lv, text := headingAt(lines, fence, i); lv == 2 && appendixKind(stripID(text)) == artifactsHeading {
			return true
		}
	}
	return false
}

const linkPattern = `\[([^\[\]]*)\]\(([^()\s]*)\)`

var (
	artifactCellRe = regexp.MustCompile(`^` + linkPattern + `$`)
	linkRe         = regexp.MustCompile(linkPattern)
	// trailingLinksRe is a run of links at the end of a cell, after "; " or with nothing before them.
	trailingLinksRe = regexp.MustCompile(`(?:^|; )(` + linkPattern + `(?:, ` + linkPattern + `)*)$`)
)

// stripShortLinks is a task's Brief comments without the short links render put at the end. Links of
// that exact shape that the table doesn't give the task go too, with a warning: the table changed
// since they were drawn, or someone typed them, and the table is the source.
func (p *parser) stripShortLinks(t plan.Task, d plan.Document) string {
	c := *t.Comments
	m := trailingLinksRe.FindStringSubmatchIndex(c)
	if m == nil {
		return c
	}
	run := c[m[2]:m[3]]
	links := linkRe.FindAllStringSubmatch(run, -1)
	for _, l := range links {
		if _, _, ok := plan.ArtifactSlug(l[1]); !ok {
			return c // an ordinary link in the task's own comments
		}
	}
	drawn := strings.Split(shortLinks(t, d), ", ")
	for _, l := range links {
		if !slices.Contains(drawn, l[0]) {
			p.warn(p.rowAt[t.ID], "task %s: dropped %q from Brief comments: ## Artifacts doesn't give it to this task. "+
				"To add a task, edit that row's Tasks; to add a file or URL: gad artifacts create", t.Slug, l[0])
		}
	}
	return c[:m[0]]
}

// artifactRow reads a row of "## Artifacts". Only a command adds an artifact, so a row
// with no ID was typed by hand, and is refused.
func (p *parser) artifactRow(start int, cells []string, d *plan.Document, taskBySlug map[string]plan.Task) {
	fail := func(format string, a ...any) { p.fail(start, "## Artifacts: "+format, a...) }
	tasks, id := cutID(cells[2])
	m := artifactCellRe.FindStringSubmatch(cells[0])
	if id == "" {
		target := "notes/x.md"
		if m != nil {
			target = m[2]
		}
		fail("%s has no ID comment. Rows are added by a command, not by hand: take it out, push, then run\n"+
			`  gad artifacts create '{"plan_id": "%s", "title": "…", "target": "%s", "task_ids": ["1.1"]}'`+"\n"+
			"  and gad sync pull %s", cells[0], d.Plan.Slug, target, d.Plan.Slug)
		return
	}
	if m == nil {
		fail("Artifact %q: want a link with its label, [Note 1](notes/x.md)", cells[0])
		return
	}
	a := plan.Artifact{ID: id, PlanID: d.Plan.ID, Title: cells[1], Target: m[2], TaskIDs: []string{}}
	var ok bool
	if a.Slug, a.Kind, ok = plan.ArtifactSlug(m[1]); !ok {
		fail("%q isn't a label gad gives (Note 1, Task doc 2, Link 3)", m[1])
		return
	}
	for _, o := range d.Artifacts {
		if o.Slug == a.Slug {
			next := 0
			for _, x := range d.Artifacts {
				if n, ok := plan.ArtifactNumber(x.Slug, a.Kind); ok {
					next = max(next, n)
				}
			}
			a.Slug = string(a.Kind) + "-" + strconv.Itoa(next+1)
			fail("two rows are %s (two branches each added one?). Make one of them %s, the newer if you can tell, and fix any text that names it", o.Label(), a.Label())
			return
		}
	}
	if !strings.EqualFold(tasks, "plan") {
		for _, s := range strings.Split(tasks, ",") {
			s = strings.TrimSpace(s)
			t, ok := taskBySlug[s]
			if !ok {
				fail("%s: Tasks %q: want plan, or task numbers in the Task List (1.1, 2.3)", m[1], s)
				return
			}
			a.TaskIDs = append(a.TaskIDs, t.ID)
		}
	}
	if msg := d.CheckArtifact(a); msg != "" {
		fail("%s: %s", m[1], msg)
		return
	}
	d.Artifacts = append(d.Artifacts, a)
}

// ArtifactTargets lists the targets in a plan's "## Artifacts" table, reading no more of the plan than
// that, so a plan that doesn't parse still says which files it has.
func ArtifactTargets(src []byte) []string {
	lines := strings.Split(string(src), "\n")
	fence := fences(lines)
	in := false
	var out []string
	for i, l := range lines {
		if lv, text := headingAt(lines, fence, i); lv > 0 && lv <= 2 {
			in = lv == 2 && appendixKind(stripID(text)) == artifactsHeading
		}
		if !in || fence[i] {
			continue
		}
		if m := artifactRowRe.FindStringSubmatch(l); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

// artifactRowRe is a row gad added: it has its ID.
var artifactRowRe = regexp.MustCompile(`^\|\s*` + strings.Replace(linkPattern, `([^\[\]]*)`, `[^\[\]]*`, 1) + `\s*\|.*<!-- gad:` + idArtifact + `:`)
