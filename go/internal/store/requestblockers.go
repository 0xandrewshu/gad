package store

import (
	"cmp"
	"context"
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
	Status     string         `json:"status"` // open, ready, review, done or dropped
	Step       *string        `json:"step"`   // clarify: the reply sends it back
	Priority   plan.Priority  `json:"priority"`
	Thread     []plan.Comment `json:"thread"` // oldest first
	CreatedAt  string         `json:"created_at"`
	UpdatedAt  string         `json:"updated_at"`
}

// Open reports whether it holds the request up: until a check closes it, or it's dropped.
func (b RequestBlocker) Open() bool { return b.ResolvedAt == nil }

// NewRequestBlocker is what AddRequestBlocker is asked for.
type NewRequestBlocker struct {
	Kind  plan.BlockerKind // user_question or user_action
	Title string
	Body  *string
	// Priority is PriorityMedium when it's "".
	Priority plan.Priority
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
			Outcome: strPtr(r.Outcome), ResolvedAt: strPtr(r.ResolvedAt), Status: r.Status, Step: strPtr(r.Step), Priority: plan.Priority(r.Priority), Thread: []plan.Comment{}, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		}
		for _, c := range said {
			if c.BlockerID.String == r.ID {
				b.Thread = append(b.Thread, comment(c))
			}
		}
		out = append(out, b)
	}
	return out, nil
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
	if in.Priority = cmp.Or(in.Priority, plan.PriorityMedium); !in.Priority.Valid() {
		return RequestBlocker{}, fmt.Errorf("priority %q: want %s", in.Priority, plan.PriorityNames)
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
	if err == nil && in.Priority != plan.PriorityMedium {
		_, err = t.SetBlockerPriority(ctx, id, in.Priority)
	}
	if err != nil {
		return RequestBlocker{}, err
	}
	// One that the checking agent files isn't a change the check would miss: the check's save finds it.
	if r.Status == StatusReady || r.Status == StatusOpen && deref(r.Step) == StepDraft {
		if err := t.alone(ctx, r); err != nil {
			return RequestBlocker{}, err
		}
		if err := t.moveRequest(ctx, r, StatusOpen, StepQuestions, ""); err != nil {
			return RequestBlocker{}, err
		}
	} else if deref(r.Step) != StepChecking {
		if err := t.q.TouchRequest(ctx, db.TouchRequestParams{UpdatedAt: t.now, ID: r.ID}); err != nil {
			return RequestBlocker{}, err
		}
	}
	return t.RequestBlocker(ctx, r.ID, id)
}

// AnswerRequestBlocker saves the user's answer to a blocker of an open request, or what they did, or changes the reply
// they gave. It's closed only by the next check, which gets it.
func (t *Tx) AnswerRequestBlocker(ctx context.Context, ref, blocker, body string) (RequestBlocker, error) {
	return t.sayOnRequestBlocker(ctx, ref, blocker, body, plan.CommentAnswer)
}

// SendBackRequestBlocker asks for a blocker to be clarified or changed, or for something else instead when body starts
// with plan.MarkOther (step other): a reply like an answer, for the next check.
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
	var outcome *string
	step := StepClarify
	switch {
	case kind == plan.CommentAnswer:
		outcome, step = &body, ""
	case plan.IsOther(body):
		step = StepOther
	}
	// While the request is with an agent, the reply is sent already: the next check gets it.
	status := StatusReady
	if r.Status == StatusReview {
		status = StatusReview
	}
	b.ResolvedAt = nil
	if err := t.setRequestBlocker(ctx, b, status, step, outcome); err != nil {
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
	switch {
	case r.Status == StatusReview && deref(r.Step) == StepApplying:
		// A check saved what it proposes, from the blocker as it was, and gad hasn't carried it out yet: the proposal goes,
		// and the request is checked again. A check that's still running isn't saved: updated_at moves.
		if _, err := t.q.SetRequestCheck(ctx, db.SetRequestCheckParams{
			CheckSession: nullStr(r.CheckSession), Status: StatusReview, Step: nullStr(nonEmpty(StepQueued)), UpdatedAt: t.now, ID: r.ID,
		}); err != nil {
			return RequestBlocker{}, err
		}
	case takesAnswers(r):
		// Its turn follows its blockers: the user's while one has no reply, then waiting to be sent.
		all, err := t.RequestBlockers(ctx, r.ID)
		if err != nil {
			return RequestBlocker{}, err
		}
		status, step := StatusReady, StepAnswers
		if slices.ContainsFunc(all, func(x RequestBlocker) bool { return x.Status == StatusOpen }) {
			status, step = StatusOpen, StepQuestions
		}
		if err := t.moveRequest(ctx, r, status, step, ""); err != nil {
			return RequestBlocker{}, err
		}
	default:
		if err := t.q.TouchRequest(ctx, db.TouchRequestParams{UpdatedAt: t.now, ID: r.ID}); err != nil {
			return RequestBlocker{}, err
		}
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
	title, body := SplitQuestion(text)
	if title == "" {
		title = "A question"
	}
	in := NewRequestBlocker{Kind: plan.BlockerQuestion, Title: title}
	if body != "" {
		in.Body = &body
	}
	_, err := t.AddRequestBlocker(ctx, requestID, in)
	return err
}

// SplitQuestion is the title and the body of a check's question, whose first line is its title in bold.
func SplitQuestion(text string) (title, body string) {
	title, body, _ = strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(strings.ReplaceAll(title, "**", "")), strings.TrimSpace(body)
}

// closeReviewed closes the blockers whose replies a check was given: it asks again, as a new blocker, what it still
// needs.
func (t *Tx) closeReviewed(ctx context.Context, requestID string) error {
	all, err := t.RequestBlockers(ctx, requestID)
	if err != nil {
		return err
	}
	for _, b := range all {
		if b.Status != StatusReview {
			continue
		}
		outcome := b.Outcome
		if outcome == nil {
			outcome = nonEmpty("Sent back: the next check took it up.")
		}
		if err := t.setRequestBlocker(ctx, b, StatusDone, "", outcome); err != nil {
			return err
		}
	}
	return nil
}
