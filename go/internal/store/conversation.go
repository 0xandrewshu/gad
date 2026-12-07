package store

import (
	"context"
	"errors"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// A request's conversation: the user writes on a request, its agent answers, and
// so on, also once the request is done. Each message is a comment of kind comment on the request.

// AddRequestComment saves what the user, or whoever this transaction is for, writes on a request.
func (t *Tx) AddRequestComment(ctx context.Context, ref, body string) (plan.Comment, error) {
	return t.addRequestComment(ctx, ref, "", body)
}

// AnswerRequestComment saves the agent's answer to a message of the conversation, as a reply to it.
func (t *Tx) AnswerRequestComment(ctx context.Context, ref, to, body string) (plan.Comment, error) {
	return t.addRequestComment(ctx, ref, to, body)
}

func (t *Tx) addRequestComment(ctx context.Context, ref, parent, body string) (plan.Comment, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return plan.Comment{}, err
	}
	if body = strings.TrimSpace(body); body == "" {
		return plan.Comment{}, errors.New("write a message")
	}
	id := t.newID()
	err = t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
		ID: id, RequestID: nullID(r.ID), ParentID: nullID(parent), Kind: string(plan.CommentPlain), Body: body, Actor: t.actor(),
		Agent: nullStr(nonEmpty(t.by.Agent)), Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now,
	})
	if err != nil {
		return plan.Comment{}, err
	}
	return t.Comment(ctx, id)
}

// Unanswered returns the user's newest message on a request when no agent's reply answers it, so the agent has to;
// else nil. An answer goes by what it replies to, not by coming last: a message sent while the agent answered an earlier
// one still gets its own. The answer to the newest covers the ones before it.
func (t *Tx) Unanswered(ctx context.Context, requestID string) (*plan.Comment, error) {
	cs, err := t.RequestComments(ctx, requestID)
	if err != nil {
		return nil, err
	}
	answered := map[string]bool{}
	for _, c := range cs {
		if c.Kind == plan.CommentPlain && c.ParentID != "" { // an answer replies to the message; a message to nothing
			answered[string(c.ParentID)] = true
		}
	}
	for i := len(cs) - 1; i >= 0; i-- {
		if cs[i].Kind != plan.CommentPlain || cs[i].ParentID != "" || cs[i].Actor == "agent" {
			continue
		}
		if answered[cs[i].ID] {
			return nil, nil
		}
		return &cs[i], nil
	}
	return nil, nil
}
