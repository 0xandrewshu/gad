-- +goose Up

-- Agent runs that gad serve sends to a client machine.

-- One send of a blocker or request to an agent that the server doesn't run itself. A daemon's poll finds its jobs here,
-- and a job outlives a server restart. It's run state, not part of a plan: it has no history (noHistory), and no slug or
-- title, since nothing names a job but its ID. An ended job stays, to say why the item came back.
CREATE TABLE agent_jobs (
  id              TEXT PRIMARY KEY,  -- UUIDv7; the run's session is "serve-<id>"
  plan_id         TEXT REFERENCES plans(id) ON DELETE CASCADE,  -- the blocker's plan; NULL for a request, which can be about several
  entity          TEXT NOT NULL,     -- the table of what it's about: blockers or requests (no CHECK: see guideline)
  row_id          TEXT NOT NULL,     -- the id of that row. Not a foreign key, as in runs
  machine_id      TEXT REFERENCES machines(id),  -- the machine it's addressed to; NULL when none could take it, and error says why
  kind            TEXT NOT NULL,     -- clarify, review, check or reply (no CHECK: see guideline)
  comment_id      TEXT,              -- the user's comment that the reply goes under; NULL when there's none
  sent_updated_at TEXT NOT NULL,     -- the row's updated_at when sent (RFC 3339, UTC): a reply to a row that changed since is dropped
  take_over       INTEGER NOT NULL,  -- 1 when the user said to start though another agent has it
  claimed_at      TEXT,              -- when the daemon was handed it (RFC 3339, UTC); NULL until then
  seen_at         TEXT,              -- when the daemon last said it's running it (RFC 3339, UTC); NULL until claimed
  ended_at        TEXT,              -- when it was done, stopped or given up (RFC 3339, UTC); NULL while it's live
  error           TEXT,              -- why it came back to the user; NULL when it didn't
  created_at      TEXT NOT NULL,     -- when it was sent (RFC 3339, UTC)
  updated_at      TEXT NOT NULL      -- when the row's contents last changed, seen_at aside (RFC 3339, UTC)
);

-- UNIQUE: one live job for each thing and kind, so two sends can't both run. Also what a send, a stop and a reply look up.
CREATE UNIQUE INDEX agent_jobs_live ON agent_jobs (entity, row_id, kind) WHERE ended_at IS NULL;

-- Why: every daemon asks for its live jobs every 15 seconds. Ended jobs pile up, and aren't in the index.
CREATE INDEX agent_jobs_machine ON agent_jobs (machine_id) WHERE ended_at IS NULL;

-- Why: the page shows each item's latest job, to say why it came back.
CREATE INDEX agent_jobs_row ON agent_jobs (entity, row_id, id);

-- Why: deleting a plan finds its jobs by plan_id. Without it, each delete scans every job.
CREATE INDEX agent_jobs_plan_id ON agent_jobs (plan_id);

ALTER TABLE machines ADD COLUMN polled_at TEXT;  -- when its daemon last polled for jobs (RFC 3339, UTC); last_seen_at is set by any command, so can't say a daemon is up. Leaves updated_at alone. NULL before the first poll

-- +goose Down

ALTER TABLE machines DROP COLUMN polled_at;
DROP TABLE agent_jobs;
