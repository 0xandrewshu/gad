package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"gad/internal/store/db"
)

// Queued is a question or an action, or a message on a request, that is waiting for an agent: the pointer `gad inbox wait` prints. It carries
// none of the user's words.
type Queued struct {
	Request   bool   `json:"request"`    // a message on a request's conversation, not a question or an action; then Plan is empty and Number is its number
	Plan      string `json:"plan"`       // the plan's slug
	Number    string `json:"number"`     // the question's number in it (B2)
	ID        string `json:"id"`         // the blocker's ID
	Step      string `json:"step"`       // "clarify" or "changes" when the reply sends it back, else ""
	UpdatedAt string `json:"updated_at"` // as read: what a reply to it has to quote back
}

// QueuedForAgent lists what is queued for an agent in the plans of repos, oldest first, as seen by session. One that
// another session started on and hasn't finished isn't in it, since StartRun would refuse it: held has those that were
// started on more than RunRecent before now, whose session may have stopped, for the user to decide on. It only reads,
// and is fit for a View, which has no session of its own.
func (t *Tx) QueuedForAgent(ctx context.Context, repos []string, session string, now time.Time) (out, held []Queued, err error) {
	if len(repos) == 0 {
		return []Queued{}, nil, nil
	}
	names := make([]sql.NullString, len(repos))
	for i, r := range repos {
		names[i] = sql.NullString{String: r, Valid: true}
	}
	recent := now.Add(-RunRecent).UTC().Format(timeFormat)
	rows, err := t.q.ListQueuedBlockers(ctx, db.ListQueuedBlockersParams{Repos: names, Session: session, Recent: recent})
	if err != nil {
		return nil, nil, err
	}
	out = make([]Queued, 0, len(rows))
	for _, r := range rows {
		q := Queued{Plan: r.PlanSlug, Number: r.Number, ID: r.ID, Step: r.Step, UpdatedAt: r.UpdatedAt}
		switch {
		case r.HeldSince == "":
			out = append(out, q)
		case r.HeldSince <= recent:
			held = append(held, q)
		}
	}
	reqs, err := t.q.ListQueuedRequests(ctx, names)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range reqs {
		out = append(out, Queued{Request: true, Number: r.Number, ID: r.ID, UpdatedAt: r.UpdatedAt})
	}
	// Each list is oldest first; RFC 3339 in UTC, all equally long, sorts as text.
	slices.SortStableFunc(out, func(a, b Queued) int { return strings.Compare(a.UpdatedAt, b.UpdatedAt) })
	return out, held, nil
}
