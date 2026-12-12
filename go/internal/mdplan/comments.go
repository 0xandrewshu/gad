package mdplan

import (
	"strings"

	"gad/internal/plan"
)

// PageComment is a comment on a blocker, with the replies to it, oldest first. Missing values are "".
// What the user wrote before gad kept comments, or not on the page, has no ID and no times.
type PageComment struct {
	ID        string           `json:"id"`
	Kind      plan.CommentKind `json:"kind"`
	Verdict   string           `json:"verdict"`
	Actor     string           `json:"actor"`
	BodyHTML  string           `json:"body_html"`
	StartedAt string           `json:"started_at"`
	CreatedAt string           `json:"created_at"`
	UpdatedAt string           `json:"updated_at"`
	// Of a review, the numbers of the questions it filed. Of CommentRaised, the one of the question whose
	// review filed this one. Other comments have none.
	Questions []string      `json:"questions"`
	Replies   []PageComment `json:"replies"`
	SentBack  string        `json:"sent_back"` // of a send-back, its mark: "clarify", "changes" or "other"
	Entry     *ConvEntry    `json:"entry"`     // of a Conversation entry (plan.CommentKind.Entry), what it's about; else null
}

// ConvEntry is what a Conversation entry is about: the change it reports,
// or the request that keeps its proposal. NewPage reads them from the trailer; the API fills in their state now.
type ConvEntry struct {
	What     string        `json:"what"`      // "change" or "proposal"; "" for a No change entry
	ID       string        `json:"id"`        // the change's ID, or the request's
	Count    int           `json:"count"`     // how many changes it lists, besides the ones it says weren't made
	UndoneAt string        `json:"undone_at"` // a change taken back since: when; "" while it's in effect
	UndoneBy string        `json:"undone_by"` // and by whom: user, agent or gad
	Request  *EntryRequest `json:"request"`   // a proposal's request as it is now; null for a change, or one that's gone
	// A change made to this question or action elsewhere: from the CLI, a terminal agent, a request's check, or a reply
	// on another one. Its entry is made when the page loads, from the history; it isn't a comment.
	Elsewhere bool `json:"elsewhere"`
}

// EntryRequest is the request that keeps a proposal: draft (open/draft) waits for Apply or Discard.
type EntryRequest struct {
	Slug      string `json:"slug"`
	Status    string `json:"status"`
	Step      string `json:"step"`
	UpdatedAt string `json:"updated_at"`
}

// EntryOf reads what an entry's body says it's about; nil for a comment that isn't an entry.
func EntryOf(c plan.Comment) *ConvEntry {
	if !c.Kind.Entry() {
		return nil
	}
	what, id := plan.EntryRef(c.Body)
	e := &ConvEntry{What: what, ID: id}
	for _, line := range strings.Split(c.Body, "\n") {
		if strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "- Not made:") {
			e.Count++
		}
	}
	return e
}

// sentBackMark is the mark a send-back starts with, as Question.SentBack names it.
func sentBackMark(c plan.Comment) string {
	switch {
	case c.Kind != plan.CommentSendBack:
		return ""
	case plan.IsOther(c.Body):
		return OptionOther
	case strings.HasPrefix(c.Body, plan.MarkChanges):
		return "changes"
	}
	return OptionClarify
}

// Threads calls fn with each question's and action's thread on the page, by the blocker's ID, for the API to add to.
func (p *Page) Threads(doc plan.Document, fn func(id string, replies *[]PageComment)) {
	ids := map[string]string{}
	for _, bl := range doc.Blockers {
		if bl.Kind == plan.BlockerQuestion {
			ids[bl.Slug] = bl.ID
		}
	}
	tasks := func(ts []PageTask) {
		for i := range ts {
			if id, ok := ids[ts[i].Slug]; ok && ts[i].Question != nil {
				fn(id, &ts[i].Question.Replies)
			}
		}
	}
	tasks(p.Questions)
	for i := range p.Phases {
		tasks(p.Phases[i].Tasks)
	}
	for i := range p.Actions {
		fn(p.Actions[i].ID, &p.Actions[i].Replies)
	}
}

// Entries calls fn with each Conversation entry on the page, for the API to fill in.
func (p *Page) Entries(fn func(*ConvEntry)) {
	var walk func(cs []PageComment)
	walk = func(cs []PageComment) {
		for i := range cs {
			if cs[i].Entry != nil {
				fn(cs[i].Entry)
			}
			walk(cs[i].Replies)
		}
	}
	tasks := func(ts []PageTask) {
		for i := range ts {
			if ts[i].Question != nil {
				walk(ts[i].Question.Replies)
			}
			for j := range ts[i].WaitsOn {
				walk(ts[i].WaitsOn[j].Replies)
			}
		}
	}
	tasks(p.Questions)
	for i := range p.Phases {
		tasks(p.Phases[i].Tasks)
	}
	for i := range p.Actions {
		walk(p.Actions[i].Replies)
	}
}

// thread is the comments on a question, and what the user wrote on it last, also when no comment has that.
func (b *pageBuilder) thread(q plan.Blocker) ([]PageComment, error) {
	out, err := b.replies(q.ID)
	if _, has := plan.AnswerComment(b.comments, q); err != nil || has || !q.UserWrote() {
		return out, err
	}
	now := plan.Comment{Kind: plan.CommentAnswer, Body: *q.Outcome}
	if q.SentBack() {
		now.Kind = plan.CommentSendBack
	}
	body, err := b.commentHTML(now)
	return append(out, PageComment{Kind: now.Kind, Actor: "user", BodyHTML: body, Questions: []string{}, Replies: []PageComment{}, SentBack: sentBackMark(now)}), err
}

// replies is the comments on a blocker, each under the one it replies to. One that replies to a comment on
// another blocker starts a thread here.
func (b *pageBuilder) replies(id string) ([]PageComment, error) {
	here := map[string]bool{}
	for _, c := range b.comments {
		if string(c.BlockerID) == id {
			here[c.ID] = true
		}
	}
	under := map[string][]plan.Comment{}
	for _, c := range b.comments {
		if !here[c.ID] {
			continue
		}
		parent := string(c.ParentID)
		if !here[parent] {
			parent = ""
		}
		under[parent] = append(under[parent], c)
	}
	var build func(parent string) ([]PageComment, error)
	build = func(parent string) ([]PageComment, error) {
		out := []PageComment{}
		for _, c := range under[parent] {
			body, err := b.commentHTML(c)
			if err != nil {
				return nil, err
			}
			pc := PageComment{
				ID: c.ID, Kind: c.Kind, Actor: c.Actor, BodyHTML: body, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, Questions: b.reviewLinks(c),
				SentBack: sentBackMark(c), Entry: EntryOf(c),
			}
			if c.Verdict != nil {
				pc.Verdict = *c.Verdict
			}
			if c.StartedAt != nil {
				pc.StartedAt = *c.StartedAt
			}
			if pc.Replies, err = build(c.ID); err != nil {
				return nil, err
			}
			out = append(out, pc)
		}
		return out, nil
	}
	return build("")
}

// reviewLinks is PageComment.Questions.
func (b *pageBuilder) reviewLinks(c plan.Comment) []string {
	out := []string{}
	for _, o := range b.comments {
		if (c.Kind == plan.CommentReview && o.Kind == plan.CommentRaised && string(o.ParentID) == c.ID) || (c.Kind == plan.CommentRaised && o.ID == string(c.ParentID)) {
			if q, ok := blockerByID(b.doc, string(o.BlockerID)); ok {
				out = append(out, q.Slug)
			}
		}
	}
	return out
}

// commentHTML is what a comment says. The mark of a request to clarify or change is for agents, who read it
// in the markdown.
func (b *pageBuilder) commentHTML(c plan.Comment) (string, error) {
	if c.Kind == plan.CommentSendBack {
		for _, mark := range []string{plan.MarkClarify, plan.MarkChanges, plan.MarkOther} {
			c.Body = strings.TrimPrefix(c.Body, mark)
		}
		if c.Body = strings.TrimSpace(c.Body); c.Body == unclear {
			c.Body = "Please clarify"
		}
	}
	return fieldHTML(&c.Body, b.pages)
}
