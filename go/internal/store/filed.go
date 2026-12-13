package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// The questions and actions that agents file from sessions of their own. A command
// can't wait for another agent, so each is saved as being checked, and a gad serve has its reviewer read it before the
// user is asked (api.Config.WatchFiled).

const (
	// FiledPickUp is how long a new question waits for a server to take it. One that does holds it until FiledLimit.
	FiledPickUp = 30 * time.Second
	// FiledLimit is how long after it was filed the user is asked, however far the check is.
	FiledLimit = 10 * time.Minute
	// ReviewerSilence is how long after it last said so a server with a reviewer still counts as there.
	ReviewerSilence = time.Minute
)

// SeeReviewer records that a gad serve with a reviewer runs on the transaction's machine.
func (t *Tx) SeeReviewer(ctx context.Context) error {
	m, err := t.machine(ctx, t.by.Machine)
	if err != nil || !m.id.Valid {
		return err
	}
	return t.q.SeeReviewer(ctx, db.SeeReviewerParams{ReviewerAt: nullID(t.now), ID: m.id.String})
}

// HoldForReview has new questions and actions checked before the user is asked, when a server is there to do it, and
// reports whether it is.
func (t *Tx) HoldForReview(ctx context.Context, ids ...string) (bool, error) {
	now, err := time.Parse(time.RFC3339Nano, t.now)
	if err != nil || len(ids) == 0 {
		return false, err
	}
	found, err := t.q.AnyReviewer(ctx, nullID(now.Add(-ReviewerSilence).UTC().Format(timeFormat)))
	if err != nil || !found {
		return false, err
	}
	for _, id := range ids {
		if err := t.SetBlockerChecking(ctx, id, now.Add(FiledPickUp)); err != nil {
			return false, err
		}
	}
	return true, nil
}

// Filed is a question or action that the user isn't asked yet, since it's checked first.
type Filed struct {
	ID, PlanID, Slug string
	Until            time.Time // when the user is asked at the latest, as it's set now
	Limit            time.Time // and as far as that can be moved
}

// Filed lists them, the one filed first before the others.
func (t *Tx) Filed(ctx context.Context) ([]Filed, error) {
	rows, err := t.q.ListFiled(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Filed, 0, len(rows))
	for _, r := range rows {
		until, err := time.Parse(time.RFC3339Nano, r.CheckingUntil)
		if err != nil {
			return nil, err
		}
		at, err := time.Parse(time.RFC3339Nano, r.CreatedAt)
		if err != nil {
			return nil, err
		}
		out = append(out, Filed{ID: r.ID, PlanID: r.PlanID, Slug: r.Slug, Until: until, Limit: at.Add(FiledLimit)})
	}
	return out, nil
}

// RewriteQuestion gives a question or action that the user isn't asked yet new words, in place. Once they're asked its
// words stay as they are (frozenAs). The history keeps the words it had.
func (t *Tx) RewriteQuestion(ctx context.Context, planID, id, title, body string) error {
	filed, err := t.Filed(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(filed, func(f Filed) bool { return f.ID == id }) {
		return errors.New("the user is asked this already, so its words stay as they are")
	}
	doc, err := t.LoadByID(ctx, planID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == id })
	if i < 0 {
		return ErrNotFound
	}
	doc.Blockers[i].Title, doc.Blockers[i].Body = title, nonEmpty(body)
	t.rewords = id
	defer func() { t.rewords = "" }()
	_, err = t.SaveByID(ctx, doc)
	return err
}
