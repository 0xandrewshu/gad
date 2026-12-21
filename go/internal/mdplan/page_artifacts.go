package mdplan

import (
	"bytes"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"

	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// A plan's artifacts on the web page. A task's short links
// go on their own line under its Brief comments: a file opens on gad's own page for it, and a URL in a
// new tab.

// rawHTML is HTML made here, written as it is. Anything in it from the plan must be escaped.
func rawHTML(s string) gast.Node {
	n := gast.NewString([]byte(s))
	n.SetCode(true) // goldmark's name for "don't escape it again"
	return n
}

// artifactHref is gad's page for a file, or the URL of a web page.
func (b *pageBuilder) artifactHref(a plan.Artifact) string {
	if plan.IsURL(a.Target) {
		return a.Target
	}
	return "/plans/" + url.PathEscape(b.doc.Plan.Slug) + "/" + url.PathEscape(a.Slug)
}

// filePages is gad's page for each file that's an artifact, by the path that a plan links it by.
func (b *pageBuilder) filePages() map[string]string {
	pages := map[string]string{}
	for _, a := range b.doc.Artifacts {
		if !plan.IsURL(a.Target) {
			pages[a.Target] = b.artifactHref(a)
		}
	}
	return pages
}

// artifactLink is an artifact's short link. Only http and https URLs get here: plan.CheckTarget.
func (b *pageBuilder) artifactLink(a plan.Artifact) string {
	title, attrs := plainText(TitleHTML(a.Title)), ` class="art"`
	switch {
	case plan.IsURL(a.Target):
		attrs = ` class="art away" target="_blank" rel="noopener noreferrer"`
	case !b.here(a):
		attrs = ` class="art gone"`
		title += " (not in this checkout)"
	}
	return `<a href="` + html.EscapeString(b.artifactHref(a)) + `"` + attrs + ` title="` + html.EscapeString(title) + `">` + html.EscapeString(a.Label()) + "</a>"
}

// pageArtifacts is the plan's artifacts as data, for the page's sidebar.
func (b *pageBuilder) pageArtifacts() []PageArtifact {
	out := []PageArtifact{}
	for _, a := range b.doc.Artifacts {
		away := plan.IsURL(a.Target)
		pa := PageArtifact{Label: a.Label(), TitleHTML: TitleHTML(a.Title), Kind: a.Kind, Href: b.artifactHref(a), Away: away, Here: away || b.here(a), Tasks: []PageArtifactTask{}}
		for _, id := range a.TaskIDs {
			if t, ok := taskByID(b.doc, id); ok {
				pa.Tasks = append(pa.Tasks, PageArtifactTask{Slug: t.Slug, Href: b.taskHref(t)})
			}
		}
		out = append(out, pa)
	}
	return out
}

// artifactLinks is a task's short links, "" when it has none.
func (b *pageBuilder) artifactLinks(t plan.Task) string {
	var out strings.Builder
	for _, a := range b.doc.Artifacts {
		for _, id := range a.TaskIDs {
			if id == t.ID {
				out.WriteString(b.artifactLink(a))
			}
		}
	}
	return out.String()
}

// lookAt is the artifacts that a question links under its relevant files, each on a line of its own, with their titles,
// as list items, "" when it has none. They may be what the question is about. rest is the other relevant files.
func (b *pageBuilder) lookAt(q plan.Blocker) (look string, rest *string) {
	if q.RelevantFiles == nil {
		return "", nil
	}
	var out strings.Builder
	var other []string
	for _, l := range strings.Split(*q.RelevantFiles, "\n") {
		m := fileLineRe.FindStringSubmatch(l)
		i := -1
		if m != nil {
			i = slices.IndexFunc(b.doc.Artifacts, func(a plan.Artifact) bool { return a.Target == m[1] })
		}
		if i < 0 {
			other = append(other, l)
			continue
		}
		a := b.doc.Artifacts[i]
		out.WriteString("<li>" + b.artifactLink(a) + ": " + TitleHTML(a.Title))
		if !plan.IsURL(a.Target) && !b.here(a) {
			out.WriteString(" (not in this checkout)")
		}
		out.WriteString("</li>")
	}
	if s := strings.TrimSpace(strings.Join(other, "\n")); s != "" {
		rest = &s
	}
	return out.String(), rest
}

// fileLineRe is a line of a list that is only a link.
var fileLineRe = regexp.MustCompile(`^- \[.*\]\(([^()\s]+)\)$`)

// artifactRow fills in a row of the Artifacts table: its link, where it is, and links to its tasks.
func (b *pageBuilder) artifactRow(a plan.Artifact, cells []gast.Node) {
	set := func(cell gast.Node, s string) {
		cell.RemoveChildren(cell)
		cell.AppendChild(cell, rawHTML(s))
	}
	set(cells[0], b.artifactLink(a))
	where := html.EscapeString(a.Target)
	if !plan.IsURL(a.Target) && !b.here(a) {
		where = "Not in this checkout: " + where
	}
	cells[1].AppendChild(cells[1], rawHTML(`<span class="where">`+where+"</span>"))
	tasks := `<span class="soft">Whole plan</span>`
	if len(a.TaskIDs) > 0 {
		links := make([]string, len(a.TaskIDs))
		for i, id := range a.TaskIDs {
			t, _ := taskByID(b.doc, id)
			links[i] = `<a href="#` + html.EscapeString(taskAnchor(t.Slug)) + `">` + html.EscapeString(t.Slug) + "</a>"
		}
		tasks = strings.Join(links, ", ")
	}
	set(cells[2], tasks)
}

// TitleHTML is a one-line title as HTML: its text, and <code>.
func TitleHTML(title string) string {
	src := []byte(title)
	b := pageBuilder{src: src}
	return b.inline(pageMD.Parser().Parse(text.NewReader(src)))
}

// FileHTML is a markdown file as HTML that's safe to put in gad's page, as a plan's is. Its links to
// other files are dropped, keeping their text.
func FileHTML(src []byte) (string, error) {
	root := pageMD.Parser().Parse(text.NewReader(src))
	var files []*gast.Link
	_ = gast.Walk(root, func(n gast.Node, entering bool) (gast.WalkStatus, error) {
		if l, ok := n.(*gast.Link); ok && entering && isFileLink(l) {
			files = append(files, l)
		}
		return gast.WalkContinue, nil
	})
	dropLinks(files)
	var out bytes.Buffer
	err := pageMD.Renderer().Render(&out, src, root)
	return diffLines(out.String()), err
}

// diffBlockRe is a ```diff block as goldmark renders it.
var diffBlockRe = regexp.MustCompile(`(?s)<pre><code class="language-diff">(.*?)</code></pre>`)

// diffLines marks each line of a diff block that a line is added to or removed by, so the page colours them
// : <span class="add"> for "+", <span class="del"> for "-". The text is escaped
// already, and a line's own markup is the span around it.
func diffLines(h string) string {
	return diffBlockRe.ReplaceAllStringFunc(h, func(block string) string {
		body := diffBlockRe.FindStringSubmatch(block)[1]
		lines := strings.SplitAfter(body, "\n")
		for i, l := range lines {
			switch {
			case strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---"):
			case strings.HasPrefix(l, "+"):
				lines[i] = `<span class="add">` + strings.TrimSuffix(l, "\n") + "</span>" + l[len(strings.TrimSuffix(l, "\n")):]
			case strings.HasPrefix(l, "-"):
				lines[i] = `<span class="del">` + strings.TrimSuffix(l, "\n") + "</span>" + l[len(strings.TrimSuffix(l, "\n")):]
			}
		}
		return `<pre class="diff"><code class="language-diff">` + strings.Join(lines, "") + "</code></pre>"
	})
}
