package ops

import (
	"context"
	"time"

	"gad/internal/store"
)

// InboxInput names what `gad inbox wait` looks at.
type InboxInput struct {
	Repos   []string // the repo, by each name it's stored under (see cli repoNames); nil for every repo (--scope global)
	Session string   // the session that waits: what another session started on is left to it
}

// Inbox is what is queued for an agent in the repo now, and what another session holds (store.QueuedForAgent). It only reads: the wait runs it every
// second, and it must never be a write path (`gad tasks next` is, since it brings blocked tasks up to date first).
func Inbox(_ context.Context, tx *store.Tx, d Deps, in InboxInput) (queued, held []store.Queued, err error) {
	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
	return tx.QueuedForAgent(context.Background(), in.Repos, in.Session, now())
}
