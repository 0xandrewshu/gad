package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"gad/internal/store/db"
)

// One state model for requests and blockers. Both have a status named by
// whose turn it is, and a step that says why or how far.
//
// A request's moves, and its blockers', are made here and checked by mayMove. A plan blocker's status follows from the
// rest of its row, what it waits on and the time (blockers.checking_until): syncBlockers works it out at the end of every
// write, and reads work it out again (BlockerStamps, the view open_blockers).

// Statuses.
const (
	StatusNotReady = "not_ready" // nobody's turn yet: it waits on something else
	StatusOpen     = "open"      // the user's: "Ready for you"
	StatusReady    = "ready"     // replied to, not sent: "Needs review"
	StatusReview   = "review"    // an agent's
	StatusDone     = "done"      // nobody's
	StatusDropped  = "dropped"   // cancelled, or not needed
)

// Steps.
const (
	StepQuestions = "questions" // open: blockers to answer
	StepDraft     = "draft"     // open: drafts to apply
	StepFailed    = "failed"    // open: the agent didn't finish
	StepReopened  = "reopened"  // open: the user took a finished request back; nothing has run since
	StepAnswers   = "answers"   // ready
	StepQueued    = "queued"    // review: no agent has it yet
	StepChecking  = "checking"  // review: an agent is checking it. not_ready, on a plan blocker: a second agent checks it before the user is asked
	StepApplying  = "applying"  // review: gad is making the changes
	StepChanged   = "changed"   // done
	StepUnchanged = "unchanged" // done
	StepClarify   = "clarify"   // a blocker's ready or review: the reply sends it back
	StepOther     = "other"     // a request blocker's ready or review: the reply asks for something else instead (plan.MarkOther)
)

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// OpenRequest reports whether a status is one of a request that isn't finished.
func OpenRequest(status string) bool { return status != StatusDone && status != StatusDropped }

// Holds reports whether a request keeps its plans from taking another. A finished one doesn't, nor one that failed or
// has drafts: those wait for the user, and a newer request may overtake them.
func (r Request) Holds() bool {
	waits := r.Status == StatusOpen && (deref(r.Step) == StepDraft || deref(r.Step) == StepFailed || deref(r.Step) == StepReopened)
	return OpenRequest(r.Status) && !waits
}

// InWords reports whether a request of this kind changes plans as the user's words say (general or update). Several may
// be open on a plan: each is checked again when the plan changed since its check. The other kinds, which end or
// reshape a plan, need it to themselves.
func InWords(kind string) bool { return kind == RequestGeneral || kind == RequestUpdate }

// Shares reports whether a request of this kind may be open on a plan beside others: one in words beside others in
// words, and a review beside them, though not beside another review. It changes a plan only by what it asks the user.
func Shares(kind, other string) bool {
	return (InWords(kind) || kind == RequestReview) && (InWords(other) || other == RequestReview) && (kind != RequestReview || other != RequestReview)
}

// inTheWay is the number of an open request that keeps a plan from taking one of this kind, or "". except is the
// number of the request that asks, when it's made already.
func (t *Tx) inTheWay(ctx context.Context, planID, kind, except string) (string, error) {
	open, err := t.q.OpenRequestOfPlan(ctx, planID)
	if err != nil {
		return "", err
	}
	for _, o := range open {
		if o.Slug != except && !Shares(kind, o.Kind) {
			return o.Slug, nil
		}
	}
	return "", nil
}

// mayMove reports whether a request in from may move to a status and step.
func mayMove(from Request, status, step string) bool {
	was := deref(from.Step)
	switch from.Status {
	case StatusReview:
		return status != StatusReady // a check, carry-out or failure leads anywhere but back to unsent replies
	case StatusOpen:
		switch status {
		case StatusDone:
			return was == StepDraft // the drafts were applied
		case StatusReview:
			return step == StepQueued
		}
		return true
	case StatusReady:
		return status == StatusOpen || status == StatusReady || status == StatusDropped || status == StatusReview && step == StepQueued
	}
	return false // done and dropped: a finished request doesn't change
}

// moveRequest moves a request. A finished one gets its finished_at, and only a failed one keeps an error.
func (t *Tx) moveRequest(ctx context.Context, r Request, status, step, errText string) error {
	if err := checkMove(r, status, step); err != nil {
		return err
	}
	var e sql.NullString
	if step == StepFailed && errText != "" {
		e = sql.NullString{String: errText, Valid: true}
	}
	_, err := t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{
		Status: status, Step: nullStr(nonEmpty(step)), Error: e, FinishedAt: t.finishedAt(status), UpdatedAt: t.now, ID: r.ID,
	})
	return err
}

func checkMove(r Request, status, step string) error {
	if !OpenRequest(r.Status) {
		return fmt.Errorf("request %s is %s already, and a finished request doesn't change", r.Slug, r.Status)
	}
	if !mayMove(r, status, step) {
		return fmt.Errorf("request %s is %s, and can't become %s", r.Slug, r.Status, status)
	}
	return nil
}

func (t *Tx) finishedAt(status string) sql.NullString {
	if OpenRequest(status) {
		return sql.NullString{}
	}
	return sql.NullString{String: t.now, Valid: true}
}

// setRequestBlocker moves a request's blocker. A done or dropped one is resolved, and no other.
func (t *Tx) setRequestBlocker(ctx context.Context, b RequestBlocker, status, step string, outcome *string) error {
	var resolved sql.NullString
	if status == StatusDone || status == StatusDropped {
		resolved = sql.NullString{String: t.now, Valid: true}
		if b.ResolvedAt != nil {
			resolved.String = *b.ResolvedAt
		}
	}
	return t.q.SetBlockerStatus(ctx, db.SetBlockerStatusParams{
		Status: status, Step: nullStr(nonEmpty(step)), ResolvedAt: resolved, Outcome: nullStr(outcome), ID: b.ID,
	})
}

// moveRequestBlockers moves every blocker of a request that's in one status to another, keeping its step.
func (t *Tx) moveRequestBlockers(ctx context.Context, requestID, from, to string) error {
	all, err := t.RequestBlockers(ctx, requestID)
	if err != nil {
		return err
	}
	for _, b := range all {
		if b.Status != from {
			continue
		}
		if err := t.setRequestBlocker(ctx, b, to, deref(b.Step), b.Outcome); err != nil {
			return err
		}
	}
	return nil
}

// syncBlockers brings the plan blockers' status and step up to what the rest says (the view blockers_stale_status).
func (t *Tx) syncBlockers(ctx context.Context) error {
	stale, err := t.q.ListStaleBlockerStatuses(ctx)
	if err != nil {
		return err
	}
	for _, s := range stale {
		if err := t.q.SetDerivedBlockerStatus(ctx, db.SetDerivedBlockerStatusParams{Status: s.Status, Step: nullStr(nonEmpty(s.Step)), ID: s.ID}); err != nil {
			return err
		}
	}
	return nil
}

// SetBlockerChecking has a plan blocker checked before the user is asked: it's not_ready with the step checking until
// SetBlockerChecked, or until this time, whichever is first. A reply, or another blocker it waits on, comes before that.
func (t *Tx) SetBlockerChecking(ctx context.Context, id string, until time.Time) error {
	return t.q.SetBlockerCheckingUntil(ctx, db.SetBlockerCheckingUntilParams{CheckingUntil: nullID(until.UTC().Format(timeFormat)), ID: id})
}

// SetBlockerChecked ends that: the user is asked now.
func (t *Tx) SetBlockerChecked(ctx context.Context, id string) error {
	return t.q.SetBlockerCheckingUntil(ctx, db.SetBlockerCheckingUntilParams{ID: id})
}

// SetBlockerState moves a plan blocker that has the user's reply, or none: ready (not sent), review (an agent's), or
// open with step failed (the review didn't finish). The rest follows from its row (syncBlockers).
func (t *Tx) SetBlockerState(ctx context.Context, id, status, step string) error {
	return t.q.SetDerivedBlockerStatus(ctx, db.SetDerivedBlockerStatusParams{Status: status, Step: nullStr(nonEmpty(step)), ID: id})
}
