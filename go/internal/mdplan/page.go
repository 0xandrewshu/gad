package mdplan

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	grender "github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Page is a plan as the web page shows it: the markdown Render writes, as HTML cut into its
// sections, and the Task List as data for the sidebars. It's made for that page and nothing reads
// it back, so it isn't one of the JSON documents in schema/. Two things aren't where the markdown has
// them: the header list is by itself, and the Work Log goes by phase.
//
// Anchors are the ids of elements in the HTML: a note's is its slug (log_task_1.2). A Task List row's,
// which the page itself sets, is task_<number>: that's also how another plan's page links to it.
type Page struct {
	ID        string          `json:"id"`
	Slug      string          `json:"slug"`
	Title     string          `json:"title"`
	TitleHTML string          `json:"title_html"`
	Status    plan.PlanStatus `json:"status"`
	Tags      []string        `json:"tags,omitempty"` // shown beside the status, each a link to the Plans page filtered by it
	Priority  plan.Priority   `json:"priority"`       // shown beside the status, and changed there
	// OriginHTML and RelatedHTML are what the header list has after Origin and Related Plans, each plan a link; "" for none.
	OriginHTML  string `json:"origin_html"`
	RelatedHTML string `json:"related_html"`
	// HeadHTML is the list with what else the header has, or "". Created is in it only when gad stores no day
	// for the plan, which the page shows otherwise.
	HeadHTML  string         `json:"head_html"`
	IntroHTML string         `json:"intro_html"` // the objective, and what else is above the first section
	Sections  []PageSection  `json:"sections"`
	Phases    []PagePhase    `json:"phases"`
	Questions []PageTask     `json:"questions"` // what the user has to answer, or has answered
	Actions   []PageAction   `json:"actions"`   // what only the user can do, or has done
	Artifacts []PageArtifact `json:"artifacts"`
}

// PageArtifact is a file or a web page of the plan.
type PageArtifact struct {
	Label     string             `json:"label"` // Note 1
	TitleHTML string             `json:"title_html"`
	Kind      plan.ArtifactKind  `json:"kind"`
	Href      string             `json:"href"`
	Away      bool               `json:"away"` // a web page, not gad's page for a file
	Here      bool               `json:"here"` // false for a file that isn't in the server's checkout
	Tasks     []PageArtifactTask `json:"tasks"`
}

// PageArtifactTask is a task that an artifact is for.
type PageArtifactTask struct {
	Slug string `json:"slug"`
	Href string `json:"href"`
}

// PageSection is an H2 and what's under it. Its HTML leaves out the H2 itself, and the Task List's
// table, which the page draws from the phases: HTML is what's before that, and AfterHTML after it.
type PageSection struct {
	Anchor    string        `json:"anchor"`
	Title     string        `json:"title"`
	Kind      plan.NoteKind `json:"kind"` // what its contents are; "" for a section gad doesn't know
	HTML      string        `json:"html"`
	AfterHTML string        `json:"after_html"`
	Entries   []PageEntry   `json:"entries"`
	Groups    []PageGroup   `json:"groups"` // its entries by phase; empty except in Task Breakdown and the Work Log
}

// PageEntry is an H3 in a section's markdown.
type PageEntry struct {
	Anchor string `json:"anchor"`
	Title  string `json:"title"`
}

// PageGroup is a phase's entries in a section.
type PageGroup struct {
	Anchor  string   `json:"anchor"` // the phase's heading in the Work Log; its first entry in Task Breakdown
	Title   string   `json:"title"`
	Entries []string `json:"entries"` // their anchors
}

// PagePhase is a phase of the Task List.
type PagePhase struct {
	Slug      string     `json:"slug"`
	Title     string     `json:"title"`
	TitleHTML string     `json:"title_html"`
	Tasks     []PageTask `json:"tasks"`
}

// PageTask is a row of the Task List, and where the plan says more about it. A question for the user has the same
// shape, so that the page can show what it waits on and where it stands like a task's.
type PageTask struct {
	Slug         string        `json:"slug"`
	Title        string        `json:"title"`
	TitleHTML    string        `json:"title_html"` // text and <code> only, so it can go inside a link
	Kind         plan.TaskKind `json:"kind"`
	Status       plan.Status   `json:"status"`
	Priority     plan.Priority `json:"priority"`
	CommentsHTML string        `json:"comments_html"` // Brief comments; a question's answer
	Anchor       string        `json:"anchor"`        // its Task List row; a question's is its address in the Blockers tab
	Breakdown    []string      `json:"breakdown"`     // its Task Breakdown entries' anchors
	Log          []string      `json:"log"`           // its Work Log entries' anchors
	LinksHTML    string        `json:"links_html"`    // its short links to artifacts
	UpdatedAt    string        `json:"updated_at"`    // when it last changed; a question's is its blocker's
	WaitsOn      []PageWaitOn  `json:"waits_on"`
	Question     *PageQuestion `json:"question"` // null for a task
	// WorkedIn is where a finished task was finished, or one in progress started. Null for the others, and until the
	// server fills it in from the history.
	WorkedIn *plan.WorkedIn `json:"worked_in"`
}

// PageWaitOn is an open blocker.
type PageWaitOn struct {
	ID        string           `json:"id"`
	UpdatedAt string           `json:"updated_at"`
	Kind      plan.BlockerKind `json:"kind"`
	Priority  plan.Priority    `json:"priority,omitempty"` // left out for another plan's, and what a question waits on
	Yours     bool             `json:"yours"`              // it's one of the page's actions
	Task      string           `json:"task"`               // the number of the task or question it waits on, when that's in this plan
	Text      string           `json:"text"`               // a task's number, a day, or what it waits for
	TextHTML  string           `json:"text_html"`
	Href      string           `json:"href"`    // the blocking task; "" for the other kinds
	Request   *PageRequest     `json:"request"` // what the user asked an agent to do about it; null for a user blocker, and for a task of this plan
	Replies   []PageComment    `json:"replies"` // what was written on an external blocker; empty for the other kinds
}

// PageAction is something that only the user can do.
type PageAction struct {
	ID        string        `json:"id"`
	UpdatedAt string        `json:"updated_at"`
	AskedAt   string        `json:"asked_at"` // when it was filed
	Number    string        `json:"number"`   // B1
	Priority  plan.Priority `json:"priority"`
	Text      string        `json:"text"`
	TextHTML  string        `json:"text_html"`
	BodyHTML  string        `json:"body_html"` // the steps to take
	FilesHTML string        `json:"files_html"`
	Holds     []string      `json:"holds"`    // the numbers of this plan's tasks that wait on it
	WaitsOn   []PageWaitOn  `json:"waits_on"` // what has to happen before it's the user's turn
	State     string        `json:"state"`    // ActionOpen, ActionDone (said done, closed or not) or ActionDropped
	Status    string        `json:"status"`   // as a stored blocker's
	Step      string        `json:"step"`     // failed or ""
	Submit    string        `json:"submit"`   // as a question's: SubmitReview while it waits to be sent or reviewed, SubmitOther when sent back
	// SentBack is OptionOther when the user picked "Something else instead" (plan.MarkOther), which leaves it open, and
	// SentBackHTML their note; both "" otherwise.
	SentBack     string `json:"sent_back"`
	SentBackHTML string `json:"sent_back_html"`
	DoneAt       string `json:"done_at"` // when it was done or dropped
	// ResolvedAt is when it was closed; "" while it's open, though it may be said done.
	ResolvedAt string `json:"resolved_at"`
	// OutcomeHTML is how it went, or why nobody needs it anymore.
	OutcomeHTML string        `json:"outcome_html"`
	Replies     []PageComment `json:"replies"` // what the user and agents wrote on it, oldest first
}

// The states of a PageAction.
const (
	ActionOpen    = "open"
	ActionDone    = "done"
	ActionDropped = "dropped"
)

// pageMD renders with raw HTML off and unsafe links dropped (goldmark's default), so a plan's text
// can't run a script in the page. Alignment is an attribute because the page's security policy
// refuses inline styles.
var pageMD = goldmark.New(
	goldmark.WithExtensions(
		extension.Linkify, extension.Strikethrough, extension.TaskList,
		extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
	),
	goldmark.WithRendererOptions(grender.WithNodeRenderers(util.Prioritized(pageRenderer{}, 100))),
)

var (
	commentRe  = regexp.MustCompile(`(?s)<!--.*?-->`)
	brRe       = regexp.MustCompile(`(?i)^<br\s*/?>$`)
	tagRe      = regexp.MustCompile(`<[^>]*>`)
	taskNumRe  = regexp.MustCompile(`[0-9]+[A-Z]*\.[0-9]+[A-Z]*`)
	notAnchor  = regexp.MustCompile(`[^a-z0-9]+`)
	hasScheme  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	fieldEndRe = regexp.MustCompile(`:\s*$`)
)

// pageRenderer changes how goldmark writes two things: raw HTML shows as the text it is (minus
// comments, and <br> works), and a table scrolls in its own box.
type pageRenderer struct{}

func (pageRenderer) RegisterFuncs(reg grender.NodeRendererFuncRegisterer) {
	reg.Register(gast.KindRawHTML, func(w util.BufWriter, src []byte, n gast.Node, entering bool) (gast.WalkStatus, error) {
		if entering {
			s := string(n.(*gast.RawHTML).Segments.Value(src))
			if brRe.MatchString(s) {
				_, _ = w.WriteString("<br>")
			} else {
				_, _ = w.WriteString(html.EscapeString(commentRe.ReplaceAllString(s, "")))
			}
		}
		return gast.WalkSkipChildren, nil
	})
	reg.Register(gast.KindHTMLBlock, func(w util.BufWriter, src []byte, n gast.Node, entering bool) (gast.WalkStatus, error) {
		if entering {
			b := n.(*gast.HTMLBlock)
			s := string(b.Lines().Value(src))
			if b.HasClosure() {
				s += string(b.ClosureLine.Value(src))
			}
			if s = strings.TrimSpace(commentRe.ReplaceAllString(s, "")); s != "" {
				_, _ = w.WriteString("<pre>" + html.EscapeString(s) + "</pre>\n")
			}
		}
		return gast.WalkSkipChildren, nil
	})
	reg.Register(east.KindTable, func(w util.BufWriter, _ []byte, _ gast.Node, entering bool) (gast.WalkStatus, error) {
		if entering {
			_, _ = w.WriteString("<div class=\"scroll\"><table>\n")
		} else {
			_, _ = w.WriteString("</table></div>\n")
		}
		return gast.WalkContinue, nil
	})
}

// NewPage renders doc, a stored plan, for the web page. stamps has the created_at and updated_at of its
// tasks and blockers, by ID. here says whether the file an artifact names is in the checkout the server reads
// files from. comments are the plan's, oldest first.
func NewPage(doc plan.Document, stamps map[string]plan.Stamp, comments []plan.Comment, here func(plan.Artifact) bool) (Page, error) {
	// The short links show on a line of their own, with their titles, so they're added to the page
	// rather than read from the Brief comments.
	unlinked := doc
	unlinked.Artifacts = slices.Clone(doc.Artifacts)
	for i := range unlinked.Artifacts {
		unlinked.Artifacts[i].TaskIDs = nil
	}
	unlinked.Plan.Tags, unlinked.Plan.Priority = nil, "" // the page shows them beside the status
	// The workflow section is for agents, which read the plan with gad plans render. An empty table of artifacts would only be
	// in the way.
	src := render(unlinked, "", style{artifacts: len(doc.Artifacts) > 0})
	// The header's Origin and Related Plans name other plans: link them.
	for _, name := range []string{"Origin", "Related Plans"} {
		linked := slotRefs(name, doc, func(l plan.Link) string {
			if href := linkHref(l); href != "" {
				return "[" + linkTo(l, doc) + "](" + href + ")"
			}
			return linkTo(l, doc)
		})
		slot := "- **" + name + "**: "
		src = bytes.Replace(src, []byte(slot+slotValue(name, doc)), []byte(slot+linked), 1)
	}
	b := pageBuilder{
		doc: doc, stamps: stamps, comments: comments, here: here, src: src, root: pageMD.Parser().Parse(text.NewReader(src)),
		anchors: map[string]bool{}, placed: map[string]string{},
		titles: map[string]string{}, breakdown: map[string][]string{}, log: map[string][]string{},
	}
	return b.build()
}

type pageBuilder struct {
	doc      plan.Document
	stamps   map[string]plan.Stamp
	comments []plan.Comment
	here     func(plan.Artifact) bool
	pages    map[string]string // filePages
	src      []byte
	root     gast.Node

	anchors        map[string]bool     // every anchor taken
	placed         map[string]string   // note ID -> its anchor, for the notes that got one
	titles         map[string]string   // task ID -> its title as HTML
	breakdown, log map[string][]string // task ID -> its entries' anchors
}

func (b *pageBuilder) build() (Page, error) {
	p := Page{ID: b.doc.Plan.ID, Slug: b.doc.Plan.Slug, Title: b.doc.Plan.Title, Status: b.doc.Plan.Status, Tags: b.doc.Plan.Tags, Priority: b.doc.Plan.Priority, Sections: []PageSection{}, Phases: []PagePhase{}, Questions: []PageTask{}, Actions: []PageAction{}, Artifacts: []PageArtifact{}}
	rows := b.placeIDs()
	b.findEntries()
	p.Artifacts = b.pageArtifacts()
	for _, r := range rows {
		b.linkRow(r)
	}
	b.pages = b.filePages()
	b.tidy(b.pages)

	first := map[string]entryTask{} // an entry's anchor -> the first task it's about
	for _, ph := range b.doc.Phases {
		title, err := fieldInline("Phase "+ph.Slug+": "+ph.Title, b.pages)
		if err != nil {
			return Page{}, fmt.Errorf("render phase %s of plan %s: %w", ph.Slug, p.Slug, err)
		}
		pp := PagePhase{Slug: ph.Slug, Title: plainText(title), TitleHTML: title, Tasks: []PageTask{}}
		for _, t := range b.doc.Tasks {
			if t.Kind.InTaskList() && string(t.PhaseID) == ph.ID {
				for _, a := range slices.Concat(b.breakdown[t.ID], b.log[t.ID]) {
					if _, ok := first[a]; !ok {
						first[a] = entryTask{phase: len(p.Phases), task: len(pp.Tasks)}
					}
				}
				pt, err := b.task(t)
				if err != nil {
					return Page{}, fmt.Errorf("render task %s of plan %s: %w", t.Slug, p.Slug, err)
				}
				pp.Tasks = append(pp.Tasks, pt)
			}
		}
		p.Phases = append(p.Phases, pp)
	}
	if err := b.actions(&p); err != nil {
		return Page{}, fmt.Errorf("render the actions of plan %s: %w", p.Slug, err)
	}
	for _, bl := range b.doc.Blockers {
		if bl.Kind == plan.BlockerQuestion {
			q, err := b.pageQuestion(bl)
			if err != nil {
				return Page{}, fmt.Errorf("render question %s of plan %s: %w", bl.Slug, p.Slug, err)
			}
			p.Questions = append(p.Questions, q)
		}
	}
	if head := b.takeHeader(); head != nil {
		if err := b.header(&p, head); err != nil {
			return Page{}, fmt.Errorf("render the header of plan %s: %w", p.Slug, err)
		}
	}
	logGroups, logEntries := b.groupLog(p.Phases, first)

	taskList := map[gast.Node]bool{}
	for _, r := range rows {
		if r.typ == idTask || r.typ == idPhase {
			taskList[r.row.Parent()] = true
		}
	}
	var out bytes.Buffer
	into := &p.IntroHTML
	flush := func() {
		*into = out.String()
		out.Reset()
	}
	for n := b.root.FirstChild(); n != nil; n = n.NextSibling() {
		h, isHeading := n.(*gast.Heading)
		switch {
		case isHeading && h.Level == 1 && p.TitleHTML == "":
			p.TitleHTML = b.inline(h)
			continue
		case isHeading && h.Level == 2:
			flush()
			title := plainText(b.inline(h))
			p.Sections = append(p.Sections, PageSection{Anchor: b.anchor(h), Title: title, Kind: sectionKind(title), Entries: []PageEntry{}, Groups: []PageGroup{}})
			s := &p.Sections[len(p.Sections)-1]
			if s.Kind == plan.NoteLog && logGroups != nil {
				s.Entries, s.Groups = logEntries, logGroups
				logGroups = nil
			}
			into = &s.HTML
			continue
		case taskList[n] && len(p.Sections) > 0:
			flush()
			into = &p.Sections[len(p.Sections)-1].AfterHTML
			continue
		case isHeading && h.Level == 3 && len(p.Sections) > 0:
			s := &p.Sections[len(p.Sections)-1]
			if s.Kind == plan.NoteLog {
				break // groupLog listed them
			}
			e := PageEntry{Anchor: b.anchor(h), Title: plainText(b.inline(h))}
			s.Entries = append(s.Entries, e)
			if s.Kind == plan.NoteBreakdown {
				s.Groups = addToGroup(s.Groups, e, p.Phases, first)
			}
		}
		if err := pageMD.Renderer().Render(&out, b.src, n); err != nil {
			return Page{}, fmt.Errorf("render the page of plan %s: %w", p.Slug, err)
		}
	}
	flush()
	// A section of the template with nothing in it: the markdown keeps its heading, for an agent to write under, and the
	// page leaves it out.
	p.Sections = slices.DeleteFunc(p.Sections, func(s PageSection) bool {
		return s.Kind != "" && s.Kind != plan.NoteTaskList && strings.TrimSpace(s.HTML+s.AfterHTML) == "" && len(s.Entries) == 0
	})
	return p, nil
}

// entryTask is where a task is in Page.Phases.
type entryTask struct{ phase, task int }

// addToGroup puts a Task Breakdown entry in its phase's group. One that names no task is a group of
// its own, so that the contents still link to it.
func addToGroup(groups []PageGroup, e PageEntry, phases []PagePhase, first map[string]entryTask) []PageGroup {
	title := e.Title
	if t, ok := first[e.Anchor]; ok {
		title = phases[t.phase].Title
		if i := slices.IndexFunc(groups, func(g PageGroup) bool { return g.Title == title }); i >= 0 {
			groups[i].Entries = append(groups[i].Entries, e.Anchor)
			return groups
		}
	}
	return append(groups, PageGroup{Anchor: e.Anchor, Title: title, Entries: []string{e.Anchor}})
}

// takeHeader takes the header list (Created, Origin, Related Plans) out of the page and returns it, or nil without one.
func (b *pageBuilder) takeHeader() gast.Node {
	for n := b.root.FirstChild(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*gast.Heading); ok && h.Level > 1 {
			return nil
		}
		if _, ok := n.(*gast.List); !ok {
			continue
		}
		for item := n.FirstChild(); item != nil; item = item.NextSibling() {
			if s := plainText(b.inline(item)); strings.HasPrefix(s, "Created:") || strings.HasPrefix(s, "Origin:") {
				b.root.RemoveChild(b.root, n)
				return n
			}
		}
	}
	return nil
}

// headItemRe is how an item of the header list that the page shows by itself starts, as HTML.
var headItemRe = regexp.MustCompile(`^(?:<p>)?<strong>(Created|Origin|Related Plans)(?::</strong>|</strong>:)\s*`)

// header reads the header list: Origin and Related Plans each by itself, and the rest as a list.
func (b *pageBuilder) header(p *Page, head gast.Node) error {
	var next gast.Node
	for item := head.FirstChild(); item != nil; item = next {
		next = item.NextSibling()
		var out bytes.Buffer
		for c := item.FirstChild(); c != nil; c = c.NextSibling() {
			if err := pageMD.Renderer().Render(&out, b.src, c); err != nil {
				return err
			}
		}
		s := strings.TrimSpace(out.String())
		m := headItemRe.FindStringSubmatch(s)
		if m == nil || m[1] == "Created" && b.doc.Plan.CreatedAt == nil {
			continue
		}
		value := strings.TrimSpace(strings.TrimSuffix(s[len(m[0]):], "</p>"))
		if value == "(none)" {
			value = ""
		}
		switch m[1] {
		case "Origin":
			p.OriginHTML = value
		case "Related Plans":
			p.RelatedHTML = value
		}
		head.RemoveChild(head, item)
	}
	if head.ChildCount() == 0 {
		return nil
	}
	var out bytes.Buffer
	if err := pageMD.Renderer().Render(&out, b.src, head); err != nil {
		return err
	}
	p.HeadHTML = out.String()
	return nil
}

// groupLog puts the Work Log's entries under a heading for each phase that has any, in Task List
// order, and those that name no task under "Whole plan" at the end. Headings in the log go down a
// level to make room. A log with no entries (an old one is a plain list) stays as it is.
func (b *pageBuilder) groupLog(phases []PagePhase, first map[string]entryTask) ([]PageGroup, []PageEntry) {
	n := b.root.FirstChild()
	for ; n != nil; n = n.NextSibling() {
		if h, ok := n.(*gast.Heading); ok && h.Level == 2 && sectionKind(plainText(b.inline(h))) == plan.NoteLog {
			n = n.NextSibling()
			break
		}
	}
	type logEntry struct {
		PageEntry
		at    entryTask
		nodes []gast.Node
	}
	var entries []logEntry
	for ; n != nil; n = n.NextSibling() {
		if h, ok := n.(*gast.Heading); ok {
			if h.Level <= 2 {
				break
			}
			if h.Level == 3 {
				e := logEntry{PageEntry: PageEntry{Anchor: b.anchor(h), Title: plainText(b.inline(h))}, at: entryTask{phase: len(phases)}}
				if t, ok := first[e.Anchor]; ok {
					e.at = t
				}
				entries = append(entries, e)
			}
			h.Level = min(h.Level+1, 6)
		}
		if len(entries) > 0 {
			e := &entries[len(entries)-1]
			e.nodes = append(e.nodes, n)
		}
	}
	if len(entries) == 0 {
		return nil, nil
	}
	slices.SortStableFunc(entries, func(x, y logEntry) int {
		return cmp.Or(cmp.Compare(x.at.phase, y.at.phase), cmp.Compare(x.at.task, y.at.task))
	})

	// n is the next section's heading, or nil at the end of the plan, where this appends.
	add := func(c gast.Node) { b.root.InsertBefore(b.root, n, c) }
	var groups []PageGroup
	var listed []PageEntry
	for i, e := range entries {
		if i == 0 || e.at.phase != entries[i-1].at.phase {
			g := PageGroup{Anchor: "log_whole_plan", Title: "Whole plan"}
			if e.at.phase < len(phases) {
				g = PageGroup{Anchor: "log_phase_" + phases[e.at.phase].Slug, Title: phases[e.at.phase].Title}
			}
			h := gast.NewHeading(3)
			h.AppendChild(h, gast.NewString([]byte(g.Title)))
			b.setAnchor(h, g.Anchor)
			add(h)
			groups = append(groups, g)
		}
		g := &groups[len(groups)-1]
		g.Entries = append(g.Entries, e.Anchor)
		listed = append(listed, e.PageEntry)
		for _, c := range e.nodes {
			add(c)
		}
	}
	return groups, listed
}

func (b *pageBuilder) task(t plan.Task) (PageTask, error) {
	pt := PageTask{
		Slug: t.Slug, Title: plainText(b.titles[t.ID]), TitleHTML: b.titles[t.ID], Kind: t.Kind.Or(), Status: t.Status, Priority: t.Priority,
		Anchor: taskAnchor(t.Slug), UpdatedAt: b.stamps[t.ID].UpdatedAt, Breakdown: append([]string{}, b.breakdown[t.ID]...), Log: append([]string{}, b.log[t.ID]...), LinksHTML: b.artifactLinks(t), WaitsOn: []PageWaitOn{},
	}
	var err error
	if t.Comments != nil {
		if pt.CommentsHTML, err = fieldInline(*t.Comments, b.pages); err != nil {
			return pt, err
		}
	}
	for _, bl := range b.doc.Blockers {
		if !slices.Contains(b.doc.Holds(bl), t.ID) || !strings.HasPrefix(state(bl, b.doc, today()), "open") {
			continue
		}
		w := PageWaitOn{ID: bl.ID, UpdatedAt: b.stamps[bl.ID].UpdatedAt, Kind: bl.Kind, Priority: bl.Priority, Yours: bl.Kind == plan.BlockerAction, Text: bl.Title, Href: b.blockerHref(bl), Replies: []PageComment{}}
		if bl.Kind == plan.BlockerTask {
			w.Text = waitsOn(bl, b.doc)
		}
		if on, ok := taskByID(b.doc, string(bl.BlockingTaskID)); ok {
			w.Task = on.Slug
		}
		if bl.Kind == plan.BlockerQuestion {
			w.Task, w.Text, w.Href = bl.Slug, bl.Slug, questionHref(bl)
		}
		if w.Task == "" && !bl.Kind.OnUser() {
			w.Request = requestFor(b.doc, b.stamps, w.Text)
		}
		if w.TextHTML, err = fieldInline(w.Text, b.pages); err != nil {
			return pt, err
		}
		if bl.Kind == plan.BlockerExternal {
			if w.Replies, err = b.sameReplies(bl); err != nil {
				return pt, err
			}
		}
		pt.WaitsOn = append(pt.WaitsOn, w)
	}
	for _, wait := range b.doc.Waits {
		if string(wait.TaskID) == t.ID && outside(wait, b.doc) && waitOpen(wait, b.doc) {
			w, err := b.waitOn(wait)
			if err != nil {
				return pt, err
			}
			w.Request = requestFor(b.doc, b.stamps, w.Text)
			pt.WaitsOn = append(pt.WaitsOn, w)
		}
	}
	return pt, nil
}

// questionHref is a question's address in the Blockers tab.
func questionHref(bl plan.Blocker) string { return "#blockers-" + bl.Slug }

func (b *pageBuilder) pageQuestion(bl plan.Blocker) (PageTask, error) {
	title, err := fieldInline(bl.Title, b.pages)
	if err != nil {
		return PageTask{}, err
	}
	one := pageBuilder{src: []byte(bl.Title)}
	one.root = pageMD.Parser().Parse(text.NewReader(one.src))
	plain := one.inline(one.root)
	q := PageTask{
		Slug: bl.Slug, Title: plainText(plain), TitleHTML: plain, Kind: "question", Status: plan.StatusTodo, Priority: bl.Priority,
		Anchor: strings.TrimPrefix(questionHref(bl), "#"), UpdatedAt: b.stamps[bl.ID].UpdatedAt, Breakdown: []string{}, Log: append([]string{}, b.log[bl.ID]...), WaitsOn: []PageWaitOn{},
	}
	if bl.Outcome != nil {
		if q.CommentsHTML, err = fieldInline(*bl.Outcome, b.pages); err != nil {
			return q, err
		}
	}
	switch {
	case bl.Dropped():
		q.Status = plan.StatusSkipped
	case bl.ResolvedAt != nil, bl.Replied() && !bl.SentBack(): // answered; Status and Step say if it's reviewed
		q.Status = plan.StatusCompleted
	default:
		if q.WaitsOn, err = b.waitsOf(bl); err != nil {
			return q, err
		}
		if len(q.WaitsOn) > 0 {
			q.Status = plan.StatusBlocked
		}
	}
	q.Question, err = b.question(bl, title)
	return q, err
}

// waitsOf is what a blocker waits on before it's the user's turn.
func (b *pageBuilder) waitsOf(bl plan.Blocker) ([]PageWaitOn, error) {
	out := []PageWaitOn{}
	for _, wait := range b.doc.Waits {
		if string(wait.BlockerID) == bl.ID && waitOpen(wait, b.doc) {
			w, err := b.waitOn(wait)
			if err != nil {
				return nil, err
			}
			out = append(out, w)
		}
	}
	return out, nil
}

// sameReplies is what was written on any external blocker that waits for the same thing as bl, oldest first. The page
// shows them as one, so a comment stays when the row it was written on is resolved first.
func (b *pageBuilder) sameReplies(bl plan.Blocker) ([]PageComment, error) {
	out := []PageComment{}
	for _, o := range b.doc.Blockers {
		if o.Kind != plan.BlockerExternal || o.Title != bl.Title {
			continue
		}
		replies, err := b.replies(o.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, replies...)
	}
	slices.SortStableFunc(out, func(x, y PageComment) int { return strings.Compare(x.CreatedAt, y.CreatedAt) })
	return out, nil
}

// waitOn is a wait on another plan's blocker, or one of an action.
func (b *pageBuilder) waitOn(wait plan.Wait) (PageWaitOn, error) {
	w := PageWaitOn{ID: wait.ID, UpdatedAt: b.stamps[wait.ID].UpdatedAt, Kind: plan.BlockerTask, Text: waitName(wait, b.doc), Replies: []PageComment{}}
	if wait.BlockingBlockerID != "" {
		w.Kind = waitKind(wait)
	}
	if t, ok := taskByID(b.doc, string(wait.BlockingTaskID)); ok {
		w.Task, w.Href = t.Slug, b.taskHref(t)
	} else if bl, ok := blockerByID(b.doc, string(wait.BlockingBlockerID)); ok {
		w.Kind, w.Priority, w.Yours, w.Href = bl.Kind, bl.Priority, true, "#blockers-"+bl.ID
		if bl.Kind == plan.BlockerQuestion {
			w.Yours, w.Task, w.Href = false, bl.Slug, questionHref(bl)
		}
	} else if ps, _, ok := plan.SplitTaskRef(w.Text); ok && wait.BlockingBlockerID != "" {
		at := string(wait.BlockingBlockerID)
		if w.Kind == plan.BlockerQuestion {
			_, at, _ = plan.SplitTaskRef(w.Text)
		}
		w.Href = "/plans/" + url.PathEscape(ps) + "#blockers-" + at
	} else {
		w.Href = refHref(w.Text)
	}
	var err error
	w.TextHTML, err = fieldInline(w.Text, b.pages)
	return w, err
}

func (b *pageBuilder) actions(p *Page) error {
	for _, bl := range b.doc.Blockers {
		if bl.Kind != plan.BlockerAction {
			continue
		}
		a := PageAction{ID: bl.ID, UpdatedAt: b.stamps[bl.ID].UpdatedAt, AskedAt: b.stamps[bl.ID].CreatedAt, Number: bl.Slug, Priority: bl.Priority, Text: bl.Title, Holds: []string{}, WaitsOn: []PageWaitOn{}, State: ActionOpen}
		for _, id := range b.doc.Holds(bl) {
			if t, ok := taskByID(b.doc, id); ok {
				a.Holds = append(a.Holds, t.Slug)
			}
		}
		var errs [6]error
		a.Replies, errs[5] = b.replies(bl.ID)
		a.Status, a.Step, a.Submit = b.stamps[bl.ID].Status, b.stamps[bl.ID].Step, b.submit(bl)
		if bl.SentBack() {
			a.SentBack, a.SentBackHTML, errs[4] = b.sentBack(bl)
		}
		if bl.ResolvedAt == nil && (!bl.Replied() || bl.SentBack()) {
			a.WaitsOn, errs[3] = b.waitsOf(bl)
		} else {
			a.State, a.DoneAt = ActionDone, b.stamps[bl.ID].UpdatedAt
			if bl.ResolvedAt != nil {
				a.DoneAt, a.ResolvedAt = *bl.ResolvedAt, *bl.ResolvedAt
			}
			if bl.Dropped() {
				a.State = ActionDropped
			}
			if bl.Outcome != nil {
				a.OutcomeHTML, errs[4] = fieldInline(strings.TrimSpace(strings.TrimPrefix(*bl.Outcome, plan.MarkDropped)), b.pages)
			}
		}
		a.TextHTML, errs[0] = fieldInline(bl.Title, b.pages)
		a.BodyHTML, errs[1] = fieldHTML(bl.Body, b.pages)
		a.FilesHTML, errs[2] = fieldHTML(bl.RelevantFiles, b.pages)
		if err := errors.Join(errs[:]...); err != nil {
			return err
		}
		p.Actions = append(p.Actions, a)
	}
	return nil
}

// pageRow is a table row that carries an ID comment.
type pageRow struct {
	row     *east.TableRow
	typ, id string
}

// placeIDs turns the ID comments into anchors: a note's goes on its heading or list item, and a
// task's on its row. It returns the rows.
func (b *pageBuilder) placeIDs() []pageRow {
	slugs := map[string]string{}
	for _, n := range b.doc.Notes {
		slugs[n.ID] = n.Slug
	}
	var rows []pageRow
	place := func(n gast.Node, typ, id string) {
		for p := n.Parent(); p != nil; p = p.Parent() {
			switch p := p.(type) {
			case *east.TableRow:
				rows = append(rows, pageRow{p, typ, id})
				return
			case *gast.Heading, *gast.ListItem:
				if slug := slugs[id]; (typ == idNote || typ == idLog) && slug != "" && !b.anchors[slug] {
					b.setAnchor(p, slug)
					b.placed[id] = slug
				}
				return
			}
		}
	}
	_ = gast.Walk(b.root, func(n gast.Node, entering bool) (gast.WalkStatus, error) {
		if !entering {
			return gast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *gast.RawHTML:
			if m := idSuffixRe.FindSubmatch(n.Segments.Value(b.src)); m != nil {
				place(n, string(m[1]), string(m[2]))
			}
		case *gast.Text:
			// The ID at the end of a line inside a code span that goes on to the next line.
			if _, ok := n.Parent().(*gast.CodeSpan); !ok {
				break
			}
			line, wraps := bytes.CutSuffix(n.Segment.Value(b.src), []byte("\n"))
			if m := idSuffixRe.FindSubmatchIndex(line); wraps && m != nil && m[2] >= 0 {
				place(n, string(line[m[2]:m[3]]), string(line[m[4]:m[5]]))
				n.Segment = n.Segment.WithStop(n.Segment.Start + bytes.LastIndex(line, []byte("<!--"))) // keeps the space before it
			}
		}
		return gast.WalkContinue, nil
	})
	return rows
}

func (b *pageBuilder) setAnchor(n gast.Node, anchor string) {
	b.anchors[anchor] = true
	n.SetAttributeString("id", []byte(anchor))
}

// anchor returns a heading's anchor, making one from its text if it has none.
func (b *pageBuilder) anchor(h *gast.Heading) string {
	if a, ok := h.AttributeString("id"); ok {
		return string(a.([]byte))
	}
	base := "section_" + strings.Trim(notAnchor.ReplaceAllString(strings.ToLower(plainText(b.inline(h))), "_"), "_")
	a := base
	for i := 2; b.anchors[a]; i++ {
		a = fmt.Sprintf("%s_%d", base, i)
	}
	b.setAnchor(h, a)
	return a
}

// findEntries lists each task's Task Breakdown and Work Log entries: the notes about it, and those
// whose heading names it with others ("Task 1.2, Task 3.5 — done").
func (b *pageBuilder) findEntries() {
	// A task's Task Breakdown entry is its fields, under a heading that names it and has no ID comment: it gets the
	// anchor its note had when there was one, breakdown_task_<number>.
	var kind plan.NoteKind
	for n := b.root.FirstChild(); n != nil; n = n.NextSibling() {
		h, ok := n.(*gast.Heading)
		if !ok {
			continue
		}
		title := strings.TrimSpace(string(h.Lines().Value(b.src)))
		if h.Level == 2 {
			kind = sectionKind(title)
		}
		if _, has := h.AttributeString("id"); h.Level != 3 || kind != plan.NoteBreakdown || has || !titleTaskRe.MatchString(title) {
			continue
		}
		slug := titleTaskRe.FindStringSubmatch(title)[1]
		for _, t := range b.doc.Tasks {
			if t.Slug == slug && t.Kind.InTaskList() {
				a := "breakdown_task_" + slug
				if b.anchors[a] {
					a = b.anchor(h)
				} else {
					b.setAnchor(h, a)
				}
				b.breakdown[t.ID] = append(b.breakdown[t.ID], a)
			}
		}
	}
	for _, n := range b.doc.Notes {
		a, ok := b.placed[n.ID]
		entries := map[plan.NoteKind]map[string][]string{plan.NoteBreakdown: b.breakdown, plan.NoteLog: b.log}[n.Kind]
		if !ok || entries == nil {
			continue
		}
		var named []string
		if titleTaskRe.MatchString(n.Title) {
			head, _, _ := strings.Cut(n.Title, " — ")
			named = taskNumRe.FindAllString(head, -1)
		}
		for _, t := range b.doc.Tasks {
			if t.Kind.InTaskList() && (string(n.TaskID) == t.ID || slices.Contains(named, t.Slug)) {
				entries[t.ID] = append(entries[t.ID], a)
			}
		}
		for _, bl := range b.doc.Blockers {
			if bl.Kind == plan.BlockerQuestion && slices.Contains(named, bl.Slug) {
				entries[bl.ID] = append(entries[bl.ID], a)
			}
		}
	}
}

// linkRow finishes a row of the Task List, Blockers, Links or Artifacts: a cell that names a task or
// plan links to it. The Task List's own rows only give their tasks' titles and anchors.
func (b *pageBuilder) linkRow(r pageRow) {
	var cells []gast.Node
	for c := r.row.FirstChild(); c != nil; c = c.NextSibling() {
		cells = append(cells, c)
	}
	if len(cells) < 3 {
		return
	}
	switch r.typ {
	case idTask:
		if t, ok := taskByID(b.doc, r.id); ok {
			b.titles[t.ID] = b.inline(cells[1])
			b.anchors[taskAnchor(t.Slug)] = true
		}
	case idArtifact:
		for _, a := range b.doc.Artifacts {
			if a.ID == r.id {
				b.artifactRow(a, cells)
			}
		}
	case idBlocker:
		for _, bl := range b.doc.Blockers {
			if bl.ID == r.id {
				if t, ok := taskByID(b.doc, string(bl.TaskID)); ok {
					linkCell(cells[0], b.taskHref(t))
				}
				linkCell(cells[1], b.blockerHref(bl))
			}
		}
	case idLink:
		for _, l := range b.doc.Links {
			if l.ID != r.id {
				continue
			}
			if t, ok := taskByID(b.doc, string(l.FromTaskID)); ok {
				linkCell(cells[0], b.taskHref(t))
			}
			if t, ok := taskByID(b.doc, string(l.ToTaskID)); ok {
				linkCell(cells[2], b.taskHref(t))
			} else {
				linkCell(cells[2], linkHref(l))
			}
		}
	}
}

// linkCell makes a cell's contents a link to href, if there is one.
func linkCell(cell gast.Node, href string) {
	if href == "" {
		return
	}
	link := gast.NewLink()
	link.Destination = []byte(href)
	for c := cell.FirstChild(); c != nil; c = cell.FirstChild() {
		link.AppendChild(link, c)
	}
	cell.AppendChild(cell, link)
}

// tidy starts each field label that starts a line in the markdown ("**Verification**: …") on a
// line of its own, which markdown would join to the one before. A link to a file that's an artifact
// goes to its page (pages, from filePages); links to other files are dropped, keeping their text.
func (b *pageBuilder) tidy(pages map[string]string) {
	var files []*gast.Link
	_ = gast.Walk(b.root, func(n gast.Node, entering bool) (gast.WalkStatus, error) {
		if !entering {
			return gast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *gast.Emphasis:
			before, ok := n.PreviousSibling().(*gast.Text)
			if n.Level != 2 || !ok || !before.SoftLineBreak() {
				break
			}
			after, _ := n.NextSibling().(*gast.Text)
			if fieldEndRe.MatchString(plainText(b.inline(n))) || (after != nil && bytes.HasPrefix(after.Value(b.src), []byte(":"))) {
				before.SetHardLineBreak(true)
			}
		case *gast.Link:
			if page, ok := pages[string(n.Destination)]; ok {
				n.Destination = []byte(page)
			} else if isFileLink(n) {
				files = append(files, n)
			}
		}
		return gast.WalkContinue, nil
	})
	dropLinks(files)
}

// isFileLink reports whether a link is to a file, which the server doesn't have.
func isFileLink(n *gast.Link) bool {
	d := string(n.Destination)
	return !strings.HasPrefix(d, "#") && !strings.HasPrefix(d, "/plans/") && !hasScheme.MatchString(d)
}

// dropLinks replaces links with their text.
func dropLinks(files []*gast.Link) {
	for _, n := range files {
		p := n.Parent()
		for c := n.FirstChild(); c != nil; c = n.FirstChild() {
			p.InsertBefore(p, n, c)
		}
		p.RemoveChild(p, n)
	}
}

// inline is n's text as HTML, keeping only <code>.
func (b *pageBuilder) inline(n gast.Node) string {
	var out bytes.Buffer
	_ = gast.Walk(n, func(c gast.Node, entering bool) (gast.WalkStatus, error) {
		switch c.(type) {
		case *gast.Text, *gast.String, *gast.CodeSpan, *gast.AutoLink, *gast.RawHTML:
			if entering {
				var one bytes.Buffer
				if err := pageMD.Renderer().Render(&one, b.src, c); err != nil {
					return gast.WalkStop, err
				}
				s := one.String()
				if _, ok := c.(*gast.AutoLink); ok {
					s = tagRe.ReplaceAllString(s, "")
				}
				out.WriteString(s)
			}
			return gast.WalkSkipChildren, nil
		}
		return gast.WalkContinue, nil
	})
	return strings.TrimSpace(out.String())
}

// plainText is the text of what inline returns.
func plainText(s string) string { return html.UnescapeString(tagRe.ReplaceAllString(s, "")) }

func taskAnchor(slug string) string { return "task_" + slug }

// taskHref is where a task in this plan is described: its Task Breakdown entry, else its row.
func (b *pageBuilder) taskHref(t plan.Task) string {
	if a := b.breakdown[t.ID]; len(a) > 0 {
		return "#" + a[0]
	}
	return "#" + taskAnchor(t.Slug)
}

// blockerHref is the page of the task a blocker waits on, or "" if it isn't a stored task.
func (b *pageBuilder) blockerHref(bl plan.Blocker) string {
	if bl.Kind != plan.BlockerTask || bl.BlockingTaskID == "" {
		return ""
	}
	if t, ok := taskByID(b.doc, string(bl.BlockingTaskID)); ok {
		return b.taskHref(t)
	}
	if bl.BlockingTaskRef != nil {
		return refHref(*bl.BlockingTaskRef)
	}
	return ""
}

// linkHref is the page of a link's target in another plan, or "" for any other target.
func linkHref(l plan.Link) string {
	if l.Orphan || l.ToRef == nil {
		return ""
	}
	return refHref(*l.ToRef)
}

// refHref is the page of a "<plan-slug>" or "<plan-slug>:<task-slug>".
func refHref(ref string) string {
	if p, t, ok := plan.SplitTaskRef(ref); ok {
		return "/plans/" + url.PathEscape(p) + "#" + taskAnchor(t)
	}
	return PlanHref(ref)
}

// PlanHref is the address of a plan's page.
func PlanHref(slug string) string { return "/plans/" + url.PathEscape(slug) }
