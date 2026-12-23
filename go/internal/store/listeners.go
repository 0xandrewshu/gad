package store

import (
	"context"
	"database/sql"
	"time"

	"gad/internal/store/db"
)

const (
	// ListenerFresh is how long after its last sign a listener counts as listening; later it is quiet.
	ListenerFresh = 45 * time.Second
	// ListenerKept is how long a listener that hasn't been seen is kept; after it the page shows no listener.
	ListenerKept = 24 * time.Hour
)

// Listener is a session that waits for what the page queues (gad inbox wait).
type Listener struct {
	Session   string `json:"session"`   // the session ID
	Title     string `json:"title"`     // the folder it waits in, home written as ~
	Scope     string `json:"scope"`     // "repo" when it waits for one repo, "global" for every repo (Repo is "" then)
	Repo      string `json:"repo"`      // the repo it waits for; "" for every repo
	Directory string `json:"directory"` // the checkout it runs in; "" when not known
	Agent     string `json:"agent"`     // the coding agent; "" when not known
	SeenAt    string `json:"seen_at"`   // when it last said it was waiting
}

// SeeListener records that l's session is waiting at now, and deletes the listeners not seen for ListenerKept. It is no
// change to a plan: no history is written. A session with no ID isn't recorded. l.Repo "" is a wait on every repo; its
// Scope isn't read.
func (t *Tx) SeeListener(ctx context.Context, l Listener, now time.Time) error {
	if l.Session == "" {
		return nil
	}
	at := now.UTC().Format(timeFormat)
	opt := func(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
	if err := t.q.SeeListener(ctx, db.SeeListenerParams{
		ID: t.newID(), Slug: l.Session, Title: l.Title, Repo: opt(l.Repo), Directory: opt(l.Directory), Agent: opt(l.Agent), SeenAt: at,
	}); err != nil {
		return err
	}
	return t.q.DeleteOldListeners(ctx, now.Add(-ListenerKept).UTC().Format(timeFormat))
}

// Listeners returns the listeners of repos, with those that wait on every repo, or all of them when no repo is given,
// most recently seen first. Those not seen for ListenerKept before now are left out.
func (t *Tx) Listeners(ctx context.Context, repos []string, now time.Time) ([]Listener, error) {
	since := now.Add(-ListenerKept).UTC().Format(timeFormat)
	var out []Listener
	add := func(slug, title string, repo, dir, agent sql.NullString, seen string) {
		scope := "repo"
		if !repo.Valid {
			scope = "global"
		}
		out = append(out, Listener{
			Session: slug, Title: title, Scope: scope, Repo: repo.String, Directory: dir.String, Agent: agent.String, SeenAt: seen,
		})
	}
	if len(repos) == 0 {
		rows, err := t.q.ListAllListeners(ctx, since)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			add(r.Slug, r.Title, r.Repo, r.Directory, r.Agent, r.SeenAt)
		}
		return out, nil
	}
	names := make([]sql.NullString, len(repos))
	for i, r := range repos {
		names[i] = sql.NullString{String: r, Valid: true}
	}
	rows, err := t.q.ListListeners(ctx, db.ListListenersParams{Since: since, Repos: names})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		add(r.Slug, r.Title, r.Repo, r.Directory, r.Agent, r.SeenAt)
	}
	return out, nil
}
