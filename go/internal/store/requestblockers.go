package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// A request's blockers (migration 00014) are its questions and actions, numbered
// B1, B2 within the request, in the format and states of a plan's. They wait on nothing, and nothing in a plan waits on
// them: the request does, since gad changes nothing while one is open. They have no history, as requests don't.

// Request blocker states, for the page's groups.
const (
	RequestBlockerOpen     = "open"      // waits on the user
	RequestBlockerSentBack = "sent_back" // the user asked to clarify it: with an agent, at the next check
	RequestBlockerAnswered = "answered"  // the user answered or did it
)

// RequestBlocker is a question or an action on a request, with what was said on it.
type RequestBlocker struct {
	ID         string         `json:"id"`
	RequestID  string         `json:"request_id"`
	Slug       string         `json:"slug"` // B1
	Title      string         `json:"title"`
	Kind       string         `json:"kind"` // user_question or user_action
	Body       *string        `json:"body"` // the background, options and recommendation, or the steps to take, as markdown
	Outcome    *string        `json:"outcome"`
	ResolvedAt *string        `json:"resolved_at"`
	State      string         `json:"state"`
	Thread     []plan.Comment `json:"thread"` // oldest first
	CreatedAt  string         `json:"created_at"`
	UpdatedAt  string         `json:"updated_at"`
}

// Open reports whether it holds the request up: answered, it doesn't.
func (b RequestBlocker) Open() bool { return b.ResolvedAt == nil }

// NewRequestBlocker is what AddRequestBlocker is asked for.
type NewRequestBlocker struct {
	Kind  plan.BlockerKind // user_question or user_action
	Title string
	Body  *string
}

// RequestBlockers returns a request's blockers, oldest first, each with its thread.
func (t *Tx) RequestBlockers(ctx context.Context, requestID string) ([]RequestBlocker, error) {
	rows, err := t.q.ListBlockersByRequest(ctx, nullID(requestID))
	if err != nil {
		return nil, err
	}
	said, err := t.q.ListRequestBlockerComments(ctx, nullID(requestID))
	if err != nil {
		return nil, err
	}
	out := make([]RequestBlocker, 0, len(rows))
	for _, r := range rows {
		b := RequestBlocker{
			ID: r.ID, RequestID: requestID, Slug: r.Slug, Title: r.Title, Kind: r.Kind, Body: strPtr(r.Body),
			Outcome: strPtr(r.Outcome), ResolvedAt: strPtr(r.ResolvedAt), Thread: []plan.Comment{}, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		}
		for _, c := range said {
			if c.BlockerID.String == r.ID {
				b.Thread = append(b.Thread, comment(c))
			}
		}
		b.State = RequestBlockerOpen
		switch {
		case b.ResolvedAt != nil:
			b.State = RequestBlockerAnswered
		case lastOfKinds(b.Thread, plan.CommentSendBack, plan.CommentAnswer) == plan.CommentSendBack:
			b.State = RequestBlockerSentBack
		}
		out = append(out, b)
	}
	return out, nil
}

// lastOfKinds is the kind of the newest comment of one of these kinds, or "".
func lastOfKinds(cs []plan.Comment, kinds ...plan.CommentKind) plan.CommentKind {
	for i := len(cs) - 1; i >= 0; i-- {
		if slices.Contains(kinds, cs[i].Kind) {
			return cs[i].Kind
		}
	}
	return ""
}

// RequestBlocker returns one of a request's blockers, by its ID or its number (B2).
func (t *Tx) RequestBlocker(ctx context.Context, requestID, ref string) (RequestBlocker, error) {
	all, err := t.RequestBlockers(ctx, requestID)
	if err != nil {
		return RequestBlocker{}, err
	}
	i := slices.IndexFunc(all, func(b RequestBlocker) bool { return b.ID == ref || strings.EqualFold(b.Slug, ref) })
	if i < 0 {
		return RequestBlocker{}, fmt.Errorf("no blocker %s: %w", ref, ErrNotFound)
	}
	return all[i], nil
}

// AddRequestBlocker files a question or an action on an open request, with the next number.
func (t *Tx) AddRequestBlocker(ctx context.Context, ref string, in NewRequestBlocker) (RequestBlocker, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return RequestBlocker{}, err
	}
	if !OpenRequest(r.Status) {
		return RequestBlocker{}, fmt.Errorf("request %s is %s, and a finished request takes no blockers", r.Slug, r.Status)
	}
	if !in.Kind.OnUser() {
		return RequestBlocker{}, fmt.Errorf("a request's blocker is a %s or a %s, not %q", plan.BlockerQuestion, plan.BlockerAction, in.Kind)
	}
	if in.Title = strings.TrimSpace(in.Title); in.Title == "" {
		return RequestBlocker{}, errors.New("title is required")
	}
	all, err := t.RequestBlockers(ctx, r.ID)
	if err != nil {
		return RequestBlocker{}, err
	}
	n := 0
	for _, b := range all {
		if k, err := strconv.Atoi(strings.TrimPrefix(b.Slug, "B")); err == nil && k > n {
			n = k
		}
	}
	id := t.newID()
	err = t.q.InsertBlocker(ctx, db.InsertBlockerParams{
		ID: id, RequestID: nullID(r.ID), Slug: fmt.Sprintf("B%d", n+1), Title: in.Title, Kind: string(in.Kind), Body: nullStr(in.Body),
		CreatedAt: t.now, UpdatedAt: t.now,
	})
	if err != nil {
		return RequestBlocker{}, err
	}
	// One that the checking agent files isn't a change the check would miss: the check's save finds it.
	if r.Status != RequestChecking {
		if err := t.q.TouchRequest(ctx, db.TouchRequestParams{UpdatedAt: t.now, ID: r.ID}); err != nil {
			return RequestBlocker{}, err
		}
	}
	return t.RequestBlocker(ctx, r.ID, id)
}

// AnswerRequestBlocker saves the user's answer to a blocker of an open request, or what they did, and resolves it; or
// changes the answer they gave. The agent sees it at the next check.
func (t *Tx) AnswerRequestBlocker(ctx context.Context, ref, blocker, body string) (RequestBlocker, error) {
	return t.sayOnRequestBlocker(ctx, ref, blocker, body, plan.CommentAnswer)
}

// SendBackRequestBlocker asks for a blocker to be clarified or changed: it stays open, with an agent, until the next
// check takes it up.
func (t *Tx) SendBackRequestBlocker(ctx context.Context, ref, blocker, body string) (RequestBlocker, error) {
	return t.sayOnRequestBlocker(ctx, ref, blocker, body, plan.CommentSendBack)
}

func (t *Tx) sayOnRequestBlocker(ctx context.Context, ref, blocker, body string, kind plan.CommentKind) (RequestBlocker, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return RequestBlocker{}, err
	}
	b, err := t.RequestBlocker(ctx, r.ID, blocker)
	if err != nil {
		return RequestBlocker{}, fmt.Errorf("request %s has %w", r.Slug, err)
	}
	if !OpenRequest(r.Status) {
		return RequestBlocker{}, fmt.Errorf("request %s is %s, so it doesn't take answers", r.Slug, r.Status)
	}
	if body = strings.TrimSpace(body); body == "" {
		return RequestBlocker{}, errors.New("write an answer")
	}
	row, err := t.q.GetBlockerByID(ctx, b.ID)
	if err != nil {
		return RequestBlocker{}, err
	}
	outcome, resolved := sql.NullString{}, sql.NullString{}
	if kind == plan.CommentAnswer {
		outcome, resolved = sql.NullString{String: body, Valid: true}, sql.NullString{String: t.now, Valid: true}
	}
	err = t.q.UpdateBlocker(ctx, db.UpdateBlockerParams{
		Title: row.Title, Kind: row.Kind, Body: row.Body, RelevantFiles: row.RelevantFiles, Outcome: outcome, ResolvedAt: resolved,
		UpdatedAt: t.now, ID: b.ID,
	})
	if err != nil {
		return RequestBlocker{}, err
	}
	// A second answer, before the agent saw the first, changes it.
	if last := len(b.Thread) - 1; last >= 0 && b.Thread[last].Kind == kind && b.Thread[last].Actor == t.actor() {
		if err := t.q.SetComment(ctx, db.SetCommentParams{Kind: string(kind), Body: body, UpdatedAt: t.now, ID: b.Thread[last].ID}); err != nil {
			return RequestBlocker{}, err
		}
	} else {
		c := plan.Comment{BlockerID: plan.NullID(b.ID), Kind: kind, Body: body, Actor: t.actor(), Session: nonEmpty(t.by.Session)}
		if _, err := t.AddComment(ctx, c); err != nil {
			return RequestBlocker{}, err
		}
	}
	if r.Status == RequestChecking && r.Proposal != nil {
		// A check saved what it proposes, from the blocker as it was, and gad hasn't carried it out yet: the proposal goes,
		// and the request is checked again. A check that's still running isn't saved: updated_at moves.
		if _, err := t.q.SetRequestCheck(ctx, db.SetRequestCheckParams{
			CheckSession: nullStr(r.CheckSession), Status: RequestQueued, UpdatedAt: t.now, ID: r.ID,
		}); err != nil {
			return RequestBlocker{}, err
		}
	} else if err := t.q.TouchRequest(ctx, db.TouchRequestParams{UpdatedAt: t.now, ID: r.ID}); err != nil {
		return RequestBlocker{}, err
	}
	return t.RequestBlocker(ctx, r.ID, b.ID)
}

func (t *Tx) actor() string {
	if t.by.Actor == "" {
		return "unknown"
	}
	return t.by.Actor
}

// fileQuestion files a question that a check asked, written "**Title**\n\nthe rest", as a request blocker.
func (t *Tx) fileQuestion(ctx context.Context, requestID, text string) error {
	title, body, _ := strings.Cut(strings.TrimSpace(text), "\n")
	title = strings.TrimSpace(strings.ReplaceAll(title, "**", ""))
	if title == "" {
		title = "A question"
	}
	in := NewRequestBlocker{Kind: plan.BlockerQuestion, Title: title}
	if body = strings.TrimSpace(body); body != "" {
		in.Body = &body
	}
	_, err := t.AddRequestBlocker(ctx, requestID, in)
	return err
}

// takeUp resolves the blockers that were sent back before a check: the check has them, and asks again what it still needs.
func (t *Tx) takeUp(ctx context.Context, requestID string) error {
	all, err := t.RequestBlockers(ctx, requestID)
	if err != nil {
		return err
	}
	for _, b := range all {
		if b.State != RequestBlockerSentBack {
			continue
		}
		row, err := t.q.GetBlockerByID(ctx, b.ID)
		if err != nil {
			return err
		}
		err = t.q.UpdateBlocker(ctx, db.UpdateBlockerParams{
			Title: row.Title, Kind: row.Kind, Body: row.Body, RelevantFiles: row.RelevantFiles,
			Outcome: sql.NullString{String: "Sent back: the next check took it up.", Valid: true}, ResolvedAt: sql.NullString{String: t.now, Valid: true},
			UpdatedAt: t.now, ID: b.ID,
		})
		if err != nil {
			return err
		}
	}
	return nil
}
