package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"slices"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// What a request's page shows besides the request: the Summary's counts and
// lead line, the conversation newest first, the blockers by group, and the artifacts with the plans the request read or
// made.

// RequestCounts are what the Request tab's cards count, with the messages and artifacts.
type RequestCounts struct {
	DraftPlans int `json:"draft_plans"` // plans the proposal changes, while it waits for the user or for gad
	Blockers   int `json:"blockers"`    // the request's blockers waiting on the user: not those sent back
	Messages   int `json:"messages"`
	Artifacts  int `json:"artifacts"` // its notes and links, and its plans
}

// Message is one message of a request's conversation: what the user asked or wrote, or what an agent wrote.
type Message struct {
	ID        string `json:"id"`
	From      string `json:"from"`  // you or agent
	Title     string `json:"title"` // You asked, You wrote, An agent wrote
	Body      string `json:"body"`
	HTML      string `json:"html"` // the body as HTML, as a plan's text is shown
	ParentID  string `json:"parent_id,omitempty"`
	CreatedAt string `json:"created_at"`
	// Of an entry that says what an agent's reply changed, proposed or didn't change: its kind (changed, proposed or
	// unchanged) and what it's about, as on a plan's Conversation. "" and null for a message.
	Kind  string            `json:"kind"`
	Entry *mdplan.ConvEntry `json:"entry"`
}

// GroupedBlocker is a blocker in one of the Blockers groups: the request's own, or an open one of a plan it's about.
type GroupedBlocker struct {
	ID     string `json:"id"`
	Plan   string `json:"plan,omitempty"` // the plan's slug, for one outside the request
	Slug   string `json:"slug"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Step   string `json:"step,omitempty"` // clarify: sent back
}

// BlockerGroup is a heading of the Blockers tab, with its blockers; groups with none are left out.
type BlockerGroup struct {
	Key      string           `json:"key"` // you, agent, answered, outside
	Title    string           `json:"title"`
	Blockers []GroupedBlocker `json:"blockers"`
}

// PageArtifact is a row of the Artifacts table: a note or link of the request, or one of its plans.
type PageArtifact struct {
	Label  string `json:"label"` // Note 1, Link 1, Plan
	Title  string `json:"title"`
	About  string `json:"about"`
	Kind   string `json:"kind"`   // note, link or plan
	Target string `json:"target"` // a link's URL, a note's ID, or a plan's slug
}

// fillPage adds the Summary, conversation, groups and artifacts to a request's page.
func fillPage(ctx context.Context, tx *store.Tx, p *RequestPage) error {
	r := p.Request
	p.Messages = messages(r, p.Comments)
	err := entryStates(ctx, tx, func(fn func(*mdplan.ConvEntry)) {
		for i := range p.Messages {
			if p.Messages[i].Entry != nil {
				fn(p.Messages[i].Entry)
			}
		}
	})
	if err != nil {
		return err
	}
	groups, err := blockerGroups(ctx, tx, r)
	if err != nil {
		return err
	}
	p.Groups = groups
	if p.Artifacts, err = pageArtifacts(ctx, tx, r); err != nil {
		return err
	}
	for _, b := range r.Blockers {
		if b.Status == store.StatusOpen {
			p.Counts.Blockers++
		}
	}
	for _, m := range p.Messages {
		if m.Entry == nil { // an entry says what changed: it isn't a message
			p.Counts.Messages++
		}
	}
	p.Counts.Artifacts = len(p.Artifacts)
	if r.Status != store.StatusDone && r.Status != store.StatusDropped {
		p.Counts.DraftPlans = len(draftPlans(r.Proposal))
	}
	p.Lead = lead(r, p.Counts)
	return nil
}

// messages are the request's conversation, newest first: what the user asked, the summary of each check, and the
// messages since.
func messages(r store.Request, cs []plan.Comment) []Message {
	var out []Message
	ask := r.Title
	if r.Body != nil && strings.TrimSpace(*r.Body) != "" {
		ask = strings.TrimSpace(*r.Body)
	}
	out = append(out, Message{ID: r.ID, From: "you", Title: "You asked", Body: ask, CreatedAt: r.CreatedAt})
	for _, c := range cs {
		switch {
		case c.Kind == plan.CommentPlain && c.Actor == "agent":
			out = append(out, Message{ID: c.ID, From: "agent", Title: "An agent wrote", Body: c.Body, ParentID: string(c.ParentID), CreatedAt: c.CreatedAt})
		case c.Kind == plan.CommentPlain:
			out = append(out, Message{ID: c.ID, From: "you", Title: "You wrote", Body: c.Body, ParentID: string(c.ParentID), CreatedAt: c.CreatedAt})
		case c.Kind.Entry():
			out = append(out, Message{ID: c.ID, From: "agent", Title: "An agent wrote", Body: c.Body, ParentID: string(c.ParentID), CreatedAt: c.CreatedAt, Kind: string(c.Kind), Entry: mdplan.EntryOf(c)})
		case c.Kind == "check" && strings.HasPrefix(c.Body, "**Summary**"):
			out = append(out, Message{ID: c.ID, From: "agent", Title: "An agent wrote", Body: strings.TrimSpace(strings.TrimPrefix(c.Body, "**Summary**")), CreatedAt: c.CreatedAt})
		}
	}
	slices.Reverse(out) // oldest first so far, and in order within a moment
	for i := range out {
		out[i].HTML = mdHTML(out[i].Body)
	}
	return out
}

// blockerGroups puts the request's blockers in a group for each state, named as the page names the states, with the
// open questions and actions of the plans it's about last.
func blockerGroups(ctx context.Context, tx *store.Tx, r store.Request) ([]BlockerGroup, error) {
	groups := []BlockerGroup{
		{Key: "you", Title: "Ready for you"},
		{Key: "ready", Title: "Needs review"},
		{Key: "review", Title: "With an agent"},
		{Key: "done", Title: "Done"},
		{Key: "dropped", Title: "Dropped"},
		{Key: "outside", Title: "Outside this request"},
	}
	at := map[string]int{store.StatusOpen: 0, store.StatusReady: 1, store.StatusReview: 2, store.StatusDone: 3, store.StatusDropped: 4}
	for _, b := range r.Blockers {
		i := at[b.Status]
		g := GroupedBlocker{ID: b.ID, Slug: b.Slug, Title: b.Title, Kind: b.Kind, Status: b.Status}
		if b.Step != nil {
			g.Step = *b.Step
		}
		groups[i].Blockers = append(groups[i].Blockers, g)
	}
	for _, rp := range r.Plans {
		if rp.Role != "source" {
			continue
		}
		doc, err := tx.LoadByID(ctx, rp.PlanID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		stamps, err := tx.BlockerStamps(ctx, rp.PlanID)
		if err != nil {
			return nil, err
		}
		for _, b := range doc.Blockers {
			if b.Kind.OnUser() && b.ResolvedAt == nil {
				groups[5].Blockers = append(groups[5].Blockers, GroupedBlocker{ID: b.ID, Plan: doc.Plan.Slug, Slug: b.Slug, Title: b.Title, Kind: string(b.Kind), Status: stamps[b.ID].Status, Step: stamps[b.ID].Step})
			}
		}
	}
	return slices.DeleteFunc(groups, func(g BlockerGroup) bool { return len(g.Blockers) == 0 }), nil
}

// pageArtifacts are the request's notes and links, then the plans it read or made.
func pageArtifacts(ctx context.Context, tx *store.Tx, r store.Request) ([]PageArtifact, error) {
	out := []PageArtifact{}
	for _, a := range r.Artifacts {
		row := PageArtifact{Label: a.Label, Title: a.Title, Kind: string(a.Kind), Target: a.Target}
		switch a.Kind {
		case plan.ArtifactNote:
			row.About, row.Target = "A note the agent wrote", a.ID
		case plan.ArtifactLink:
			row.About = "A web page"
		}
		out = append(out, row)
	}
	changed := draftPlans(r.Proposal)
	for _, rp := range r.Plans {
		title, slug := rp.PlanSlug, rp.PlanSlug // the slug it had then, for a plan deleted since
		doc, err := tx.LoadByID(ctx, rp.PlanID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			title += " (deleted)"
		case err != nil:
			return nil, err
		default:
			title, slug = doc.Plan.Title, doc.Plan.Slug // renamed since, it opens at its new slug
		}
		about := "The request is about it"
		if rp.Role == "new" {
			about = "The request made it"
		}
		if n := changed[rp.PlanSlug]; n > 0 && (r.Status == store.StatusOpen || r.Status == store.StatusReady) {
			about += fmt.Sprintf(". Draft: %d %s", n, plural(n, "change", "changes"))
		}
		out = append(out, PageArtifact{Label: "Plan", Title: title, About: about, Kind: "plan", Target: slug})
	}
	return out, nil
}

// draftPlans counts a proposal's changes by the plan each changes: a new_plan its new plan, and a move_task both plans.
func draftPlans(proposal json.RawMessage) map[string]int {
	out := map[string]int{}
	if len(proposal) == 0 {
		return out
	}
	var p struct{ Changes []store.Proposed }
	if json.Unmarshal(proposal, &p) != nil {
		return out
	}
	for _, c := range p.Changes {
		name := c.Plan
		switch {
		case c.Op == "new_plan":
			name = cmp.Or(c.Slug, c.Plan, plan.KebabCase(c.Title)) // as carry names it, but for the user's own title
		case name == "":
			name, _, _ = strings.Cut(c.Task, ":")
		}
		if name != "" {
			out[name]++
		}
		if c.Op == "move_task" && c.ToPlan != "" && c.ToPlan != name {
			out[c.ToPlan]++
		}
	}
	return out
}

// lead is the Summary's line under the cards: what happens next, and whose turn it is.
func lead(r store.Request, n RequestCounts) string {
	blockers := fmt.Sprintf("%d %s", n.Blockers, plural(n.Blockers, "blocker", "blockers"))
	step := ""
	if r.Step != nil {
		step = *r.Step
	}
	switch {
	case r.Status == store.StatusReview && step == store.StepQueued:
		return "Waiting for an agent to check it."
	case r.Status == store.StatusReview && step == store.StepApplying:
		return "Checked: gad is making the changes."
	case r.Status == store.StatusReview:
		return "An agent is working on it."
	case r.Drafted():
		return fmt.Sprintf("The drafts are ready: apply them to change %d %s, or discard them.", n.DraftPlans, plural(n.DraftPlans, "plan", "plans"))
	case step == store.StepFailed:
		return "The agent failed: try again."
	case step == store.StepReopened:
		return "Reopened: try again to have an agent check it, or close it."
	case r.Status == store.StatusOpen && n.Blockers > 0 && r.CheckOnly:
		return fmt.Sprintf("The drafts are ready. Answer the %s, then apply them.", blockers)
	case r.Status == store.StatusOpen && n.Blockers > 0:
		return fmt.Sprintf("Answer the %s, and gad goes on.", blockers)
	case r.Status == store.StatusOpen || r.Status == store.StatusReady:
		return "Every blocker has an answer: submit it for another check."
	case r.Status == store.StatusDropped:
		return "Dropped: nothing changed."
	case step == store.StepUnchanged && r.CheckOnly:
		return "Checked: nothing to change."
	}
	return "Done."
}

// mdHTML is markdown as HTML for the page, or the text escaped when it can't be rendered.
func mdHTML(md string) string {
	h, err := mdplan.FileHTML([]byte(md))
	if err != nil {
		return "<p>" + html.EscapeString(md) + "</p>"
	}
	return h
}

// getRequestArtifact is GET /api/requests/{number}/artifacts/{slug}: a note of the request with its text as HTML, or a
// link.
func (c Config) getRequestArtifact(w http.ResponseWriter, r *http.Request) {
	var out struct {
		Artifact store.RequestArtifact `json:"artifact"`
		HTML     string                `json:"html"`
	}
	err := c.Store.View(r.Context(), func(tx *store.Tx) error {
		a, err := tx.RequestArtifact(r.Context(), r.PathValue("number"), r.PathValue("slug"))
		if errors.Is(err, store.ErrNotFound) {
			return refuse(http.StatusNotFound, "request %s has no artifact %s", r.PathValue("number"), r.PathValue("slug"))
		}
		if err != nil {
			return err
		}
		out.Artifact = a
		text, err := tx.ArtifactText(r.Context(), a.ID)
		if err == nil && text != nil {
			out.HTML = mdHTML(*text)
		}
		return err
	})
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusOK, out)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
