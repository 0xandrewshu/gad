package plan

import (
	"io"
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

// CameBack reports whether a review has asked the user about this blocker again, which it does only once.
func CameBack(comments []Comment, blockerID string) bool {
	return slices.ContainsFunc(comments, func(c Comment) bool {
		return string(c.BlockerID) == blockerID && c.Kind == CommentReview && c.Verdict != nil && *c.Verdict == VerdictConcern
	})
}
