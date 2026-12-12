package plan

import (
	"fmt"
	"io"
	"regexp"
	"slices"
)

// Comment is something the user or an agent wrote on a blocker, and may be a reply to another
// comment. It's a row of the comments table, with its fields in that order. Comments aren't part of a
// plan document, so the markdown doesn't have them. Task.Comments is something else: the Brief comments.
type Comment struct {
	ID        string      `json:"id"`
	PlanID    NullID      `json:"plan_id"`    // null on a request's comment, which has no plan
	BlockerID NullID      `json:"blocker_id"` // what it's on: a question, an action or an external blocker
	ParentID  NullID      `json:"parent_id"`  // the comment it replies to
	Kind      CommentKind `json:"kind"`
	Verdict   *string     `json:"verdict"` // a review's: VerdictFine or VerdictConcern
	Body      string      `json:"body"`    // markdown

	// Who posted it, and where, as in a change.
	Actor   string  `json:"actor"`
	Agent   *string `json:"agent"`
	Session *string `json:"session"`
	Host    *string `json:"host"`
	Repo    *string `json:"repo"`
	Cwd     *string `json:"cwd"`

	StartedAt *string `json:"started_at"` // when an agent that gad started began on it
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

// CommentKind says what a comment is for.
type CommentKind string

const (
	CommentAnswer   CommentKind = "answer"    // the user's answer to a question, or an agent's to theirs
	CommentSendBack CommentKind = "send_back" // the user wants something clarified or changed first
	CommentRewrite  CommentKind = "rewrite"   // an agent rewrote the question, and says how
	CommentReview   CommentKind = "review"    // an agent's review of the answer it replies to
	CommentRaised   CommentKind = "raised"    // on a new question: the review it replies to filed it
	CommentPlain    CommentKind = "comment"   // anything else
)

// Entries in a question's or a request's Conversation: what gad did with an
// agent's changes when it saved its reply. Only gad writes them, so they aren't in CommentKinds, which people and agents
// may write. The change or the request they're about is in the body's last line (EntryTrailer).
const (
	CommentChanged   CommentKind = "changed"   // the changes gad made, one line each; the trailer names their change
	CommentProposed  CommentKind = "proposed"  // the changes kept for the user to Apply or Discard; the trailer names their request
	CommentUnchanged CommentKind = "unchanged" // nothing changed, and why
)

// Entry reports whether k is one of the Conversation's entries, which only gad writes.
func (k CommentKind) Entry() bool {
	return k == CommentChanged || k == CommentProposed || k == CommentUnchanged
}

// EntryTrailer is the last line of an entry's body, which names the change (changed) or the request (proposed) it's
// about. The page never shows it: markdown leaves an HTML comment out.
func EntryTrailer(k CommentKind, id string) string {
	what := "change"
	if k == CommentProposed {
		what = "proposal"
	}
	return fmt.Sprintf("<!-- gad:%s %s -->", what, id)
}

var entryRe = regexp.MustCompile(`<!-- gad:(change|proposal) ([0-9a-f-]+) -->\s*$`)

// EntryRef reads the trailer of an entry's body: "change" or "proposal", and the ID. Both are "" when it has none.
func EntryRef(body string) (what, id string) {
	if m := entryRe.FindStringSubmatch(body); m != nil {
		return m[1], m[2]
	}
	return "", ""
}

// CommentKinds lists the comment kinds.
var CommentKinds = []CommentKind{CommentAnswer, CommentSendBack, CommentRewrite, CommentReview, CommentRaised, CommentPlain}

// Valid reports whether k is one of the CommentKind constants.
func (k CommentKind) Valid() bool { return slices.Contains(CommentKinds, k) }

// What a review found.
const (
	VerdictFine    = "fine"
	VerdictConcern = "concern"
)

// AnswerComment finds the comment that holds what question q's outcome says now: the user's answer, or why
// they sent it back. cs are the plan's, oldest first. There's none when it was saved some other way, such as
// by a push, and then an older answer of theirs isn't taken for it.
func AnswerComment(cs []Comment, q Blocker) (Comment, bool) {
	if !q.UserWrote() {
		return Comment{}, false
	}
	for _, c := range slices.Backward(cs) {
		if string(c.BlockerID) == q.ID && c.ParentID == "" && (c.Kind == CommentAnswer || c.Kind == CommentSendBack) {
			return c, c.Body == *q.Outcome && (c.Kind == CommentSendBack) == q.SentBack()
		}
	}
	return Comment{}, false
}

// CommentList is the document `gad comments list` prints (schema/comments.v1.json).
type CommentList struct {
	Comments []Comment `json:"comments"`
}

// CommentDocument is one comment, as `gad comments get`, `create` and `update` print it.
type CommentDocument struct {
	Comment Comment `json:"comment"`
}

// EncodeComments writes one comment as a CommentDocument, or several (or list) as a CommentList.
func EncodeComments(w io.Writer, cs []Comment, list bool) error {
	if !list && len(cs) == 1 {
		return encodeJSON(w, CommentDocument{cs[0]})
	}
	if cs == nil {
		cs = []Comment{}
	}
	return encodeJSON(w, CommentList{cs})
}
