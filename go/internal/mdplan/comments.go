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
	return append(out, PageComment{Kind: now.Kind, Actor: "user", BodyHTML: body, Questions: []string{}, Replies: []PageComment{}}), err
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
			pc := PageComment{ID: c.ID, Kind: c.Kind, Actor: c.Actor, BodyHTML: body, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, Questions: b.reviewLinks(c)}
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
		for _, mark := range []string{plan.MarkClarify, plan.MarkChanges} {
			c.Body = strings.TrimPrefix(c.Body, mark)
		}
		if c.Body = strings.TrimSpace(c.Body); c.Body == unclear {
			c.Body = "Please clarify"
		}
	}
	return fieldHTML(&c.Body, b.pages)
}
