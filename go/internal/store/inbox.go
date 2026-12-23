package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"gad/internal/store/db"
)

// InboxHeadStart is how long a wait on every repo leaves a reply to the repo's own listener, while one is fresh
// (ListenerFresh): it runs in a checkout of that repo, so it can do code work there, which a wait elsewhere often can't.
// After it, or with no such listener, the first to start a run on it (gad runs start) takes it.
const InboxHeadStart = 2 * time.Minute

// Queued is a question or an action, or a message on a request, that is waiting for an agent: the pointer `gad inbox wait` prints. It carries
// none of the user's words.
type Queued struct {
	Request   bool     `json:"request"`    // a message on a request's conversation, not a question or an action; then Plan is empty and Number is its number
	Plan      string   `json:"plan"`       // the plan's slug
	Repo      string   `json:"repo"`       // a question's or an action's: its plan's repo, "" when it has none
	Repos     []string `json:"repos"`      // a request's: the repos of the plans it's about, sorted; empty when it's about none
	Number    string   `json:"number"`     // the question's number in it (B2)
	ID        string   `json:"id"`         // the blocker's ID
	Step      string   `json:"step"`       // "clarify" or "changes" when the reply sends it back, else ""
	UpdatedAt string   `json:"updated_at"` // as read: what a reply to it has to quote back
}

// QueuedForAgent lists what is queued for an agent in the plans of repos, or in every plan when repos is nil (a wait on
// every repo), oldest first, as seen by session. One that another session started on and hasn't finished isn't in it,
// since StartRun would refuse it: held has those that were started on more than RunRecent before now, whose session may
// have stopped, for the user to decide on. A wait on every repo also leaves out, for InboxHeadStart, what a fresh
// listener of its repo's own may take. It only reads, and is fit for a View, which has no session of its own.
func (t *Tx) QueuedForAgent(ctx context.Context, repos []string, session string, now time.Time) (out, held []Queued, err error) {
	every := repos == nil
	if !every && len(repos) == 0 {
		return []Queued{}, nil, nil
	}
	theirs, err := t.headStart(ctx, every, now)
	if err != nil {
		return nil, nil, err
	}
	flag := int64(0)
	if every {
		flag = 1
	}
	names := make([]sql.NullString, len(repos))
	for i, r := range repos {
		names[i] = sql.NullString{String: r, Valid: true}
	}
	recent := now.Add(-RunRecent).UTC().Format(timeFormat)
	rows, err := t.q.ListQueuedBlockers(ctx, db.ListQueuedBlockersParams{Repos: names, Session: session, Recent: recent, EveryRepo: flag})
	if err != nil {
		return nil, nil, err
	}
	out = make([]Queued, 0, len(rows))
	for _, r := range rows {
		q := Queued{Plan: r.PlanSlug, Repo: r.Repo, Repos: []string{}, Number: r.Number, ID: r.ID, Step: r.Step, UpdatedAt: r.UpdatedAt}
		switch {
		case r.Repo != "" && theirs(r.UpdatedAt, []string{r.Repo}): // its repo's own listener goes first
		case r.HeldSince == "":
			out = append(out, q)
		case r.HeldSince <= recent:
			held = append(held, q)
		}
	}
	reqs, err := t.q.ListQueuedRequests(ctx, db.ListQueuedRequestsParams{EveryRepo: flag, Repos: names})
	if err != nil {
		return nil, nil, err
	}
	for _, r := range reqs {
		of := []string{}
		if r.Repos != "" {
			of = strings.Split(r.Repos, "\n")
		}
		if theirs(r.UpdatedAt, of) {
			continue
		}
		out = append(out, Queued{Request: true, Repos: of, Number: r.Number, ID: r.ID, UpdatedAt: r.UpdatedAt})
	}
	// Each list is oldest first; RFC 3339 in UTC, all equally long, sorts as text.
	slices.SortStableFunc(out, func(a, b Queued) int { return strings.Compare(a.UpdatedAt, b.UpdatedAt) })
	return out, held, nil
}

// headStart says, for a wait on every repo, whether an item last changed at updated, in the plans of repos, is left to
// a repo's own listener for now: one of those repos has a listener seen within ListenerFresh, and the item changed
// within InboxHeadStart. For a wait on some repos, never.
func (t *Tx) headStart(ctx context.Context, every bool, now time.Time) (func(updated string, repos []string) bool, error) {
	if !every {
		return func(string, []string) bool { return false }, nil
	}
	rows, err := t.q.ListFreshRepoListeners(ctx, now.Add(-ListenerFresh).UTC().Format(timeFormat))
	if err != nil {
		return nil, err
	}
	fresh := map[string]bool{}
	for _, r := range rows {
		fresh[r.String] = true
	}
	since := now.Add(-InboxHeadStart).UTC().Format(timeFormat)
	return func(updated string, repos []string) bool {
		return updated > since && slices.ContainsFunc(repos, func(r string) bool { return fresh[r] })
	}, nil
}
