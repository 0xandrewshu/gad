-- +goose Up

-- A terminal session that waits for what the page queues (`gad inbox wait`), so that the page can say whether anyone is
-- listening. One row per session, kept up to date by the wait and deleted a day after it was last seen. Not part of a
-- plan: no history triggers, and no change is recorded for a write here.
CREATE TABLE listeners (
  id           TEXT PRIMARY KEY,  -- UUIDv7
  machine_id   TEXT REFERENCES machines(id),  -- the machine it runs on; NULL when gad doesn't know it
  slug         TEXT NOT NULL UNIQUE,  -- the session ID that waits (a Claude Code session ID, or what GAD_SESSION says); UNIQUE: one row per session, found by it
  title        TEXT NOT NULL,         -- what the page shows: the folder it waits in, home directory written as ~ ("~/code/shop")
  repo         TEXT NOT NULL,         -- the repo it waits for, as in plans.repo
  directory    TEXT,                  -- the checkout it runs in, home directory written as ~; NULL when not known
  agent        TEXT,                  -- the coding agent ("claude-code"), as in changes.agent; NULL when not known
  seen_at      TEXT NOT NULL,         -- when the wait last said it was waiting (RFC 3339, UTC); fresh for 45 seconds
  created_at   TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at   TEXT NOT NULL          -- when the row's contents last changed, which excludes seen_at (RFC 3339, UTC)
);

-- The page asks, for a repo, which listeners were seen lately; it also serves deleting the old ones.
CREATE INDEX listeners_repo_seen ON listeners (repo, seen_at);

-- +goose Down
DROP INDEX listeners_repo_seen;
DROP TABLE listeners;
