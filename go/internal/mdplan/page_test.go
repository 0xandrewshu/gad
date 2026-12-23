package mdplan

import (
	"html"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

var (
	idRe   = regexp.MustCompile(` id="([^"]*)"`)
	hrefRe = regexp.MustCompile(` href="([^"]*)"`)
)

// pageHTML is all of a page's HTML, with its sections' anchors as the page writes them.
func pageHTML(p Page) string {
	var b strings.Builder
	b.WriteString(p.OriginHTML + p.RelatedHTML + p.HeadHTML)
	b.WriteString(p.IntroHTML)
	for _, s := range p.Sections {
		b.WriteString(`<h2 id="` + s.Anchor + `">` + html.EscapeString(s.Title) + "</h2>\n" + s.HTML + s.AfterHTML)
	}
	for _, ph := range p.Phases { // the Task List, as the page draws it
		for _, t := range ph.Tasks {
			b.WriteString(`<i id="` + t.Anchor + `">` + t.TitleHTML + t.CommentsHTML + "</i>\n")
		}
	}
	return b.String()
}

func allHere(plan.Artifact) bool { return true }

func pageOf(t *testing.T, src string) Page {
	t.Helper()
	doc, _, err := parseOpts([]byte(src), "demo", plan.NewID, true)
	if err != nil {
		t.Fatal(err)
	}
	doc.DeriveSlugs()
	p, err := NewPage(doc, nil, nil, allHere)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestPageRepoPlans: for every real plan, anchors are unique, links within the page resolve, no ID
// comment shows, and every task has a title.
func TestPageRepoPlans(t *testing.T) {
	files := repoPlans(t)
	more, _ := filepath.Glob("../../testdata/plans/*.md")
	if len(files) == 0 || len(more) == 0 {
		t.Fatal("no plans found: are the paths still right?")
	}
	for _, f := range append(files, more...) {
		t.Run(filepath.Base(f), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			p := pageOf(t, string(src))
			out := pageHTML(p)
			ids := map[string]bool{}
			for _, m := range idRe.FindAllStringSubmatch(out, -1) {
				if ids[m[1]] {
					t.Errorf("anchor %q is used twice", m[1])
				}
				ids[m[1]] = true
			}
			need := func(a string) {
				if !ids[a] {
					t.Errorf("no element has anchor %q", a)
				}
			}
			for _, m := range hrefRe.FindAllStringSubmatch(out, -1) {
				if a, ok := strings.CutPrefix(m[1], "#"); ok {
					need(a)
				}
			}
			for _, s := range p.Sections {
				for _, e := range s.Entries {
					need(e.Anchor)
				}
				grouped := 0
				for _, g := range s.Groups {
					need(g.Anchor)
					grouped += len(g.Entries)
				}
				if (s.Kind == plan.NoteBreakdown || s.Kind == plan.NoteLog) && grouped != len(s.Entries) {
					t.Errorf("%s: %d entries, %d of them in a group", s.Title, len(s.Entries), grouped)
				}
			}
			tasks := 0
			for _, ph := range p.Phases {
				for _, task := range ph.Tasks {
					tasks++
					for _, a := range append(append([]string{task.Anchor}, task.Breakdown...), task.Log...) {
						need(a)
					}
					if task.Title == "" {
						t.Errorf("task %s has no title", task.Slug)
					}
				}
			}
			if tasks == 0 {
				t.Error("no tasks")
			}
			if strings.Contains(out, "gad:note:0") || strings.Contains(out, "gad:task:0") {
				t.Error("an ID comment shows")
			}
		})
	}
}

const pagePlan = "# A `code` title\n\nDo it.\n\n- **Created**: 2026-12-02\n- **Origin**: (none)\n- **Related Plans**: (none)\n" + `
## Task List

Before.

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: First** ||||
| 1.1 | Add ` + "`<b>`" + ` & more | ✅ Completed | High | |
| 1.2 | No entry | 🚫 Blocked | Medium | |

After.

| Other | table |
|-------|-------|
| kept  | here  |

## Task Breakdown

### Task 1.1 — add it

**Design**: one
line.
**Verification**: run <script>alert(1)</script> and [click](javascript:alert(1)), see [notes](notes/x.md).

<img src=x onerror=alert(1)>

## Work Log

### Task 1.1, Task 1.2 — done

Both, <br> together.

- **1.2 ✅**: ran ` + "`gad plans <!-- gad:note:01a237aa-0175-7a6f-83a5-e0335c263171 -->\n  list`" + `

## Blockers

| Task | Waits on | Kind | Note | State |
|------|----------|------|------|-------|
| 1.2 | 1.1 | task | | open |
| 1.2 | user | user | say yes | open |
| 1.2 | user | user | said yes | resolved 2026-12-01: yes |

## Links

| From | Kind | To | Note |
|------|------|----|------|
`

func TestPage(t *testing.T) {
	p := pageOf(t, pagePlan)
	out := pageHTML(p)
	for _, want := range []string{
		`<h3 id="breakdown_task_1.1">`,
		"line.<br>\n<strong>Verification</strong>",
		"&lt;script&gt;alert(1)&lt;/script&gt;",
		"<pre>&lt;img src=x onerror=alert(1)&gt;</pre>",
		"see notes.",
		"Both, <br> together.",
		"<code>gad plans list</code>", // an ID comment inside a code span that wraps
		`<a href="#task_1.2">1.2</a>`, // no Task Breakdown entry: its row
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	for _, bad := range []string{"<script", "<img", "javascript:", "notes/x.md", "gad:"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q in:\n%s", bad, out)
		}
	}
	if s := p.Sections[0]; s.HTML != "<p>Before.</p>\n" || !strings.HasPrefix(s.AfterHTML, "<p>After.</p>") || !strings.Contains(s.AfterHTML, "<td>kept</td>") || strings.Contains(s.HTML+s.AfterHTML, "No entry") {
		t.Errorf("task list section %+v", s)
	}
	if p.TitleHTML != "A <code>code</code> title" {
		t.Errorf("title_html %q", p.TitleHTML)
	}
	one, two := p.Phases[0].Tasks[0], p.Phases[0].Tasks[1]
	if one.TitleHTML != "Add <code>&lt;b&gt;</code> &amp; more" || one.Title != "Add <b> & more" {
		t.Errorf("task 1.1: title_html %q, title %q", one.TitleHTML, one.Title)
	}
	if len(two.Breakdown) != 0 || len(two.Log) != 1 || two.Log[0] != one.Log[0] {
		t.Errorf("a log entry for two tasks: 1.1 %+v, 1.2 %+v", one, two)
	}
	if len(two.WaitsOn) != 1 || two.WaitsOn[0].Kind != plan.BlockerAction || two.WaitsOn[0].Text != "say yes" || two.WaitsOn[0].Href != "" {
		t.Errorf("1.2 waits on %+v; want only the open blocker", two.WaitsOn)
	}
	var kinds []string
	for _, s := range p.Sections {
		kinds = append(kinds, string(s.Kind))
	}
	if got := strings.Join(kinds, " "); got != "task_list breakdown log todos  " { // Future to-dos has gad's intro
		t.Errorf("section kinds %q", got)
	}
	if e := p.Sections[1].Entries; len(e) != 1 || e[0] != (PageEntry{"breakdown_task_1.1", "Task 1.1 — add it"}) {
		t.Errorf("breakdown entries %+v", e)
	}
}

// TestPageHeader: the page shows when the plan was made by itself, and Origin and Related Plans too, so the header list has
// only what else the plan's own header says.
func TestPageHeader(t *testing.T) {
	const id = "00000000-0000-7000-8000-000000000001"
	objective := "Do it.\n\nThen stop."
	for _, date := range []*string{nil, ptr("2026-12-01")} {
		p, err := NewPage(plan.Document{Plan: plan.Plan{ID: id, Slug: "demo", Title: "Demo", Objective: &objective, CreatedAt: date}}, nil, nil, allHere)
		if err != nil {
			t.Fatal(err)
		}
		if p.ID != id || p.HeadHTML+p.OriginHTML+p.RelatedHTML != "" || p.IntroHTML != "<p>Do it.</p>\n<p>Then stop.</p>\n" {
			t.Errorf("id %q, head %q, origin %q, related %q, intro %q", p.ID, p.HeadHTML, p.OriginHTML, p.RelatedHTML, p.IntroHTML)
		}
	}
	p := pageOf(t, "# Demo\n\nDo it.\n\n- **Created**: 2026-12-01\n- **Owner**: the shop team\n- **Origin:** A talk with `support`\n- **Related Plans**: (none)\n\n## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|------|--------|----------|----------|\n|| **Phase 1: First** ||||\n| 1.1 | A | ⬜ TODO | High | |\n")
	if p.OriginHTML != "A talk with <code>support</code>" || p.RelatedHTML != "" || p.HeadHTML != "<ul>\n<li><strong>Owner</strong>: the shop team</li>\n</ul>\n" {
		t.Errorf("origin %q, related %q, head %q", p.OriginHTML, p.RelatedHTML, p.HeadHTML)
	}
}

// TestPageOrder: the header list is apart from the objective, and the Work Log goes by phase, in Task List order.
func TestPageOrder(t *testing.T) {
	p := pageOf(t, `# Order

Do it.

- one
- two

Then stop.

- **Created**: 2026-12-02
- **Origin**: (none)
- **Related Plans**: (none)

## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: First** ||||
| 1.1 | A | ✅ Completed | High | |
| 1.2 | B | ✅ Completed | High | |
|| **Phase 2: Quiet** ||||
| 2.1 | C | ⬜ TODO | High | |
|| **Phase 3: Last & least** ||||
| 3.1 | D | ✅ Completed | High | |

## Task Breakdown

### Task 3.1 — D

d

### Task 1.1 — A

a

### Phase 9 — review

r

### Task 1.2 — B

b

## Work Log

Intro.

### Setting up

set up

### Task 3.1

did D

### Task 1.2

did B

#### Detail

more B

### Task 1.1, Task 3.1 — both

did A

## Additional Notes

Notes.
`)
	inOrder := func(html string, want ...string) {
		t.Helper()
		rest := html
		for _, w := range want {
			_, after, ok := strings.Cut(rest, w)
			if !ok {
				t.Fatalf("no %q, or not in that order, in:\n%s", w, html)
			}
			rest = after
		}
	}
	inOrder(p.IntroHTML, "Do it.", "one", "Then stop.")
	// This plan's day isn't stored, since its header list isn't the first one, so it stays in the list.
	if strings.Contains(p.IntroHTML, "Created") || p.HeadHTML != "<ul>\n<li><strong>Created</strong>: 2026-12-02</li>\n</ul>\n" {
		t.Errorf("the header %q isn't apart from the rest: %q", p.HeadHTML, p.IntroHTML)
	}
	if p.Artifacts == nil || len(p.Artifacts) != 0 {
		t.Errorf("artifacts %#v; want an empty list", p.Artifacts)
	}

	breakdown, log := p.Sections[1], p.Sections[2]
	inOrder(log.HTML, "Intro.",
		`<h3 id="log_phase_1">Phase 1: First</h3>`, "<h4", "Task 1.1, Task 3.1", "did A", "<h4", "Task 1.2", "did B", "<h5>Detail", "more B",
		`<h3 id="log_phase_3">Phase 3: Last &amp; least</h3>`, "<h4", "did D",
		`<h3 id="log_whole_plan">Whole plan</h3>`, "<h4", "set up")
	if strings.Contains(log.HTML, "Quiet") {
		t.Error("a phase with no entries has a heading")
	}
	titles := func(s PageSection) string {
		var out []string
		for _, g := range s.Groups {
			out = append(out, g.Title)
		}
		return strings.Join(out, " | ")
	}
	if got, want := titles(log), "Phase 1: First | Phase 3: Last & least | Whole plan"; got != want {
		t.Errorf("log groups %q, want %q", got, want)
	}
	if got, want := titles(breakdown), "Phase 3: Last & least | Phase 1: First | Phase 9 — review"; got != want {
		t.Errorf("breakdown groups %q, want %q", got, want)
	}
	if g := breakdown.Groups[1]; g.Anchor != "breakdown_task_1.1" || len(g.Entries) != 2 {
		t.Errorf("breakdown's phase 1: %+v", g)
	}
	if notes := p.Sections[3]; notes.Title != "Additional Notes" || !strings.Contains(notes.HTML, "Notes.") {
		t.Errorf("after the log: %+v", notes)
	}
}

// TestPageOtherPlans: links and blockers naming other plans link to their pages.
func TestPageOtherPlans(t *testing.T) {
	doc, _, err := parseOpts([]byte(pagePlan), "demo", plan.NewID, true)
	if err != nil {
		t.Fatal(err)
	}
	ref, other, done := "plan-b:2.1", "plan-b", plan.StatusTodo
	task := doc.Tasks[1].ID
	doc.Blockers = append(doc.Blockers, plan.Blocker{
		ID: plan.NewID(), PlanID: doc.Plan.ID, TaskID: plan.NullID(task), Kind: plan.BlockerTask,
		BlockingTaskID: plan.NullID(plan.NewID()), BlockingTaskRef: &ref, BlockingTaskStatus: &done,
	})
	orphan := "PR #8"
	doc.Links = []plan.Link{
		{ID: plan.NewID(), PlanID: doc.Plan.ID, Kind: plan.LinkRelated, ToPlanID: plan.NullID(plan.NewID()), ToRef: &other, Title: "same area"},
		{ID: plan.NewID(), PlanID: doc.Plan.ID, Kind: plan.LinkRelated, Orphan: true, ToRef: &orphan},
	}
	doc.DeriveSlugs()
	p, err := NewPage(doc, nil, nil, allHere)
	if err != nil {
		t.Fatal(err)
	}
	if want := `<a href="/plans/plan-b">plan-b</a> (same area), PR #8`; p.RelatedHTML != want {
		t.Errorf("related %q, want %q", p.RelatedHTML, want)
	}
	out := pageHTML(p)
	for _, want := range []string{`<td><a href="/plans/plan-b">plan-b</a></td>`, `<td><a href="/plans/plan-b#task_2.1">plan-b:2.1</a></td>`, "<td>PR #8</td>"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	w := p.Phases[0].Tasks[1].WaitsOn
	if got := w[len(w)-1]; got.Kind != plan.BlockerTask || got.Text != "plan-b:2.1" || got.Href != "/plans/plan-b#task_2.1" || got.Task != "" {
		t.Errorf("waits on %+v", got)
	}
}

// TestPageQuestion: a question isn't in the page's Task List, and what waits on it links to it.
func TestPageQuestion(t *testing.T) {
	src := strings.NewReplacer(
		"| 1.2 | No entry |", "| 1.1B | **Decision:** Keep it? | ⬜ TODO | High | |\n| 1.2 | No entry |",
		"## Work Log\n", "### Task 1.1B — Keep it?\n\n**Design**: A or B.\n\n## Work Log\n",
	).Replace(pagePlan)
	p := pageOf(t, src)
	if tasks := p.Phases[0].Tasks; len(tasks) != 2 {
		t.Errorf("tasks %+v", tasks)
	}
	q := p.Questions
	if len(q) != 1 || q[0].Slug != "1.1B" || q[0].Title != "Keep it?" || q[0].Kind != "question" || q[0].Status != plan.StatusTodo || q[0].Anchor != "blockers-1.1B" {
		t.Fatalf("questions %+v", q)
	}
}

// TestPageArtifacts: short links go on a line of their own, with their titles, and can't carry HTML.
func TestPageArtifacts(t *testing.T) {
	doc, _, err := parseOpts([]byte(pagePlan), "demo", plan.NewID, true)
	if err != nil {
		t.Fatal(err)
	}
	var one plan.Task
	for _, x := range doc.Tasks {
		if x.Slug == "1.1" {
			one = x
		}
	}
	for i := range doc.Tasks {
		if doc.Tasks[i].ID == one.ID {
			comments := "See [it](notes/a.md) and [another](notes/c.md)"
			doc.Tasks[i].Comments = &comments
		}
	}
	doc.Artifacts = []plan.Artifact{
		{ID: plan.NewID(), Slug: "link-1", Kind: plan.ArtifactLink, Title: `A "page" <b>`, Target: "https://example.com/?a=1&b=2", TaskIDs: []string{one.ID}},
		{ID: plan.NewID(), Slug: "note-1", Kind: plan.ArtifactNote, Title: "A note", Target: "notes/a.md", TaskIDs: []string{one.ID}},
		{ID: plan.NewID(), Slug: "note-2", Kind: plan.ArtifactNote, Title: "Gone", Target: "notes/b.md"},
	}
	p, err := NewPage(doc, nil, nil, func(a plan.Artifact) bool { return a.Slug != "note-2" })
	if err != nil {
		t.Fatal(err)
	}
	out := pageHTML(p)
	for _, want := range []string{
		`class="art gone" title="Gone (not in this checkout)">Note 2</a>`,
		`<span class="where">Not in this checkout: notes/b.md</span>`,
		`<span class="soft">Whole plan</span>`,
		`<a href="#task_1.1">1.1</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	want := `<a href="https://example.com/?a=1&amp;b=2" class="art away" target="_blank" rel="noopener noreferrer" title="A &#34;page&#34; &lt;b&gt;">Link 1</a>` +
		`<a href="/plans/demo/note-1" class="art" title="A note">Note 1</a>`
	if got := p.Phases[0].Tasks[0]; got.LinksHTML != want || !strings.Contains(got.CommentsHTML, `<a href="/plans/demo/note-1">`) {
		t.Errorf("1.1: links %s, comments %s", got.LinksHTML, got.CommentsHTML)
	}
	wantList := []PageArtifact{
		{Label: "Link 1", TitleHTML: "A &quot;page&quot; &lt;b&gt;", Kind: plan.ArtifactLink, Href: "https://example.com/?a=1&b=2", Away: true, Here: true, Tasks: []PageArtifactTask{{"1.1", "#breakdown_task_1.1"}}},
		{Label: "Note 1", TitleHTML: "A note", Kind: plan.ArtifactNote, Href: "/plans/demo/note-1", Here: true, Tasks: []PageArtifactTask{{"1.1", "#breakdown_task_1.1"}}},
		{Label: "Note 2", TitleHTML: "Gone", Kind: plan.ArtifactNote, Href: "/plans/demo/note-2", Tasks: []PageArtifactTask{}},
	}
	if !reflect.DeepEqual(p.Artifacts, wantList) {
		t.Errorf("artifacts %+v, want %+v", p.Artifacts, wantList)
	}
	files := "- [The page](https://example.com/?a=1&b=2)\n- [A note](notes/a.md)\n- `other.go`: with text"
	doc.Blockers = append(doc.Blockers, plan.Blocker{ID: plan.NewID(), PlanID: doc.Plan.ID, Kind: plan.BlockerQuestion, Slug: "B9", Title: "Which?", RelevantFiles: &files})
	if q, err := NewPage(doc, nil, nil, func(plan.Artifact) bool { return false }); err != nil || !strings.HasSuffix(q.Questions[0].Question.LookHTML,
		`>Note 1</a>: A note (not in this checkout)</li>`) ||
		!strings.Contains(q.Questions[0].Question.LookHTML, `>Link 1</a>: A &quot;page&quot; &lt;b&gt;</li>`) || q.Questions[0].Question.FilesHTML != "<ul>\n<li><code>other.go</code>: with text</li>\n</ul>" {
		t.Errorf("to look at: %s, %v", q.Questions[0].Question.LookHTML, err)
	}
	// Right under the Task List, and not there at all when the plan has none.
	titles := func(p Page) (out []string) {
		for _, s := range p.Sections {
			out = append(out, s.Title)
		}
		return out
	}
	if got := titles(p); slices.Index(got, "Artifacts") != slices.Index(got, "Task List")+1 {
		t.Errorf("sections: %q", got)
	}
	doc.Artifacts = nil
	if p, err := NewPage(doc, nil, nil, allHere); err != nil || slices.Contains(titles(p), "Artifacts") {
		t.Errorf("no artifacts: %v, sections %q", err, titles(p))
	}
	if strings.Contains(out, "; Link 1") || strings.Contains(out, ", Note 1") {
		t.Error("the links are in the Brief comments' text too")
	}
}

// TestPageAgentInstructionsFirst: the plan's page shows the Agent Instructions as the first of the plan's sections, in
// the Summary tab, wherever the plan has them.
func TestPageAgentInstructionsFirst(t *testing.T) {
	src := "# Demo\n\n- **Created**: 2026-12-20\n\n## Task List\n\n| # | Task | Status | Priority | Brief comments |\n|---|---|---|---|---|\n|| **Phase 1: Build** ||||\n| 1.1 | Build it | ⬜ TODO | Medium | |\n\n" +
		"## Project Background\n\nContext.\n\n## Agent Instructions\n\nRun make check before each commit.\n\n" +
		"## Blockers\n\n| Task | Waits on | Kind | Note | State |\n|---|---|---|---|---|\n\n## Links\n\n| From | Kind | To | Note |\n|---|---|---|---|\n"
	doc, _, err := Parse([]byte(src), "demo", plan.SeqIDs())
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPage(doc, nil, nil, allHere)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Sections) == 0 || p.Sections[0].Title != "Agent Instructions" || p.Sections[0].Kind != plan.NoteInstructions ||
		!strings.Contains(p.Sections[0].HTML, "Run make check before each commit.") {
		var titles []string
		for _, s := range p.Sections {
			titles = append(titles, s.Title)
		}
		t.Errorf("sections %q; want Agent Instructions first, with its text", titles)
	}
}
