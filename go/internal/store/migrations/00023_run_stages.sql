-- +goose Up

-- What an agent's run is doing now, and questions that a second agent checks before the user is asked.

-- One stage of a run that gad itself started, on its server or on a client machine: waiting for its turn, writing,
-- being checked by a second agent, or being rewritten. The page shows the live one, and an audit compares models by what
-- became of their work. The row that's live (ended_at NULL) is also the claim on what the run is about: another server
-- leaves it alone, unless the row is older than a run can be. Run state, not part of a plan: it has no history
-- (noHistory), and no slug or title, since nothing names a stage but its ID. Rows stay after the run.
CREATE TABLE run_stages (
  id          TEXT PRIMARY KEY,  -- UUIDv7, so a run's stages sort in the order they began
  plan_id     TEXT REFERENCES plans(id) ON DELETE CASCADE,  -- the blocker's plan; NULL for a request, which can be about several
  machine_id  TEXT REFERENCES machines(id),  -- the machine that runs it; NULL when not known
  entity      TEXT NOT NULL,     -- the table of what it's about, as in runs: blockers or requests (no CHECK: see guideline)
  row_id      TEXT NOT NULL,     -- the id of that row. Not a foreign key, as in runs
  session     TEXT NOT NULL,     -- the run's session, "serve-<id>", as in runs and changes; one for all the run's stages
  batch       TEXT,              -- shared by everything one Submit sent, to say "3 of 5 ready"; NULL when it wasn't sent by a Submit
  kind        TEXT NOT NULL,     -- what the run is for, as agent_jobs.kind: clarify, review, check, reply or filed, a question checked before the user is asked (no CHECK: see guideline)
  stage       TEXT NOT NULL,     -- queued, drafting, checking or rewriting; a run can have one more than once (no CHECK: see guideline)
  model       TEXT,              -- the model it was started with, such as claude-opus-5-5; NULL when queued, or left to Claude Code
  effort      TEXT,              -- the effort it was started with, such as high; NULL as for model
  ended_at    TEXT,              -- when it ended (RFC 3339, UTC); NULL while it's live
  outcome     TEXT,              -- how it ended: done, or for checking passed or flagged; failed, stopped, changed (what it's about changed meanwhile) or lost (its server went away). NULL while it's live (no CHECK: see guideline)
  note        TEXT,              -- for the user, in a line: what a check found, or why a stage failed; NULL when there's nothing to say
  created_at  TEXT NOT NULL,     -- when the stage began (RFC 3339, UTC)
  updated_at  TEXT NOT NULL      -- when the row's contents last changed (RFC 3339, UTC)
);

-- UNIQUE: one live stage for each thing and kind, so of two servers that take the same request, one is refused. Also
-- what a stage's end and a claim look up.
CREATE UNIQUE INDEX run_stages_live ON run_stages (entity, row_id, kind) WHERE ended_at IS NULL;

-- Why: a question's and a request's page show the stages of their last run, in order. Without it, each look scans every
-- stage there ever was.
CREATE INDEX run_stages_row ON run_stages (entity, row_id, id);

-- Why: a plan's page finds its batch by plan_id, and deleting a plan finds its stages. Without it, both scan every stage.
CREATE INDEX run_stages_plan_id ON run_stages (plan_id);

-- A question or an action that's being checked is not_ready with the step checking, until the check ends or this time
-- comes, whichever is first: the user is asked then even when no server runs. The history leaves it out, as it does status
-- and step, so a deleted question that an undo brings back is asked at once. Setting it moves no updated_at.
ALTER TABLE blockers ADD COLUMN checking_until TEXT;  -- the user isn't asked before this time (RFC 3339, UTC), unless the check ends first; NULL when it isn't being checked

-- Why: gad serve looks every few seconds for questions to check, and an open page for whether one's check ended. Without
-- it, each look scans every blocker there ever was.
CREATE INDEX blockers_checking ON blockers (checking_until) WHERE checking_until IS NOT NULL;

-- A question is only held back when some gad serve is there to check it.
ALTER TABLE machines ADD COLUMN reviewer_at TEXT;  -- when a gad serve on it that has a reviewer last said that it runs (RFC 3339, UTC). Leaves updated_at alone, as polled_at does. NULL before the first time

DROP VIEW blockers_stale_status;
DROP VIEW open_blockers;
-- As in 00018, but status and step are what they are now: one whose time to be checked has passed is open, though no
-- write has stored that yet.
CREATE VIEW open_blockers AS
SELECT b.id, b.plan_id, b.request_id, w.task_id, b.watched_task_id, b.slug, b.title, b.kind, b.body, b.relevant_files,
  CAST(CASE WHEN b.step = 'checking' AND b.checking_until <= strftime('%Y-%m-%dT%H:%M:%f000Z', 'now') THEN 'open' ELSE b.status END AS TEXT) AS status,
  CAST(CASE WHEN b.step IS NULL OR b.step = 'checking' AND b.checking_until <= strftime('%Y-%m-%dT%H:%M:%f000Z', 'now') THEN '' ELSE b.step END AS TEXT) AS step,  -- "" for none
  b.outcome, b.resolved_at, b.created_at, b.updated_at
FROM blockers b
LEFT JOIN tasks t ON t.id = b.watched_task_id
LEFT JOIN blocker_waits w ON w.blocker_id = b.id AND w.task_id IS NOT NULL
WHERE b.resolved_at IS NULL
  AND (b.kind <> 'task' OR t.status IS NULL OR t.status NOT IN ('completed', 'skipped'));

-- As in 00018, with the questions being checked: not_ready with the step checking, until checking_until. A reply, or
-- another blocker it waits on, comes first. Time alone can now put a row here, so a read takes the status from here too
-- (Tx.BlockerStamps), and doesn't count on the last write.
CREATE VIEW blockers_stale_status AS
SELECT w.id,
  w.status,  -- what it should be
  w.step     -- what it should be; "" for none, stored as NULL
FROM (
  SELECT x.id,
    CAST(CASE WHEN x.status = 'checking' THEN 'not_ready' ELSE x.status END AS TEXT) AS status,
    CAST(CASE
      WHEN x.status = 'checking' THEN 'checking'
      WHEN x.status IN ('ready', 'review') AND x.outcome LIKE 'Clarify:%' THEN 'clarify'
      WHEN x.status IN ('ready', 'review') AND x.outcome LIKE 'Request changes:%' THEN 'changes'
      WHEN x.status = 'open' AND x.was_step = 'failed' THEN 'failed'
      ELSE ''
    END AS TEXT) AS step,
    x.was_status, x.was_step
  FROM (
    SELECT b.id, b.outcome, b.status AS was_status, b.step AS was_step,
      CAST(CASE
        WHEN b.resolved_at IS NOT NULL THEN CASE WHEN b.outcome LIKE 'Dropped:%' THEN 'dropped' ELSE 'done' END  -- reviewed or not: nothing finished reopens
        WHEN b.kind = 'task' THEN CASE WHEN t.status IN ('completed', 'skipped') THEN 'done' ELSE 'not_ready' END
        WHEN b.kind = 'external' THEN 'not_ready'
        WHEN b.outcome IS NOT NULL THEN CASE  -- a reply: not sent (ready), its review failed (open), else an agent's
          WHEN b.status = 'ready' THEN 'ready' WHEN b.status = 'open' AND b.step = 'failed' THEN 'open' ELSE 'review' END
        WHEN EXISTS (SELECT 1 FROM blocker_waits bw JOIN open_blockers o ON o.id = bw.blocker_id WHERE bw.waiting_blocker_id = b.id) THEN 'not_ready'
        WHEN b.checking_until > strftime('%Y-%m-%dT%H:%M:%f000Z', 'now') THEN 'checking'  -- not a status: it's made not_ready above, with this as its step
        ELSE 'open'
      END AS TEXT) AS status
    FROM blockers b LEFT JOIN tasks t ON t.id = b.watched_task_id
    WHERE b.request_id IS NULL
  ) x
) w
WHERE w.status IS NOT w.was_status OR w.step IS NOT coalesce(w.was_step, '');

-- +goose Down

-- A question still being checked is asked at once.
UPDATE blockers SET status = 'open', step = NULL WHERE step = 'checking';
DROP VIEW blockers_stale_status;
DROP VIEW open_blockers;
CREATE VIEW open_blockers AS
SELECT b.id, b.plan_id, b.request_id, w.task_id, b.watched_task_id, b.slug, b.title, b.kind, b.body,
  b.relevant_files, b.status, b.step, b.outcome, b.resolved_at, b.created_at, b.updated_at
FROM blockers b
LEFT JOIN tasks t ON t.id = b.watched_task_id
LEFT JOIN blocker_waits w ON w.blocker_id = b.id AND w.task_id IS NOT NULL
WHERE b.resolved_at IS NULL
  AND (b.kind <> 'task' OR t.status IS NULL OR t.status NOT IN ('completed', 'skipped'));
CREATE VIEW blockers_stale_status AS
SELECT w.id,
  w.status,  -- what it should be
  w.step     -- what it should be; "" for none, stored as NULL
FROM (
  SELECT x.id, x.status,
    CAST(CASE
      WHEN x.status IN ('ready', 'review') AND x.outcome LIKE 'Clarify:%' THEN 'clarify'
      WHEN x.status IN ('ready', 'review') AND x.outcome LIKE 'Request changes:%' THEN 'changes'
      WHEN x.status = 'open' AND x.was_step = 'failed' THEN 'failed'
      ELSE ''
    END AS TEXT) AS step,
    x.was_status, x.was_step
  FROM (
    SELECT b.id, b.outcome, b.status AS was_status, b.step AS was_step,
      CAST(CASE
        WHEN b.resolved_at IS NOT NULL THEN CASE WHEN b.outcome LIKE 'Dropped:%' THEN 'dropped' ELSE 'done' END  -- reviewed or not: nothing finished reopens
        WHEN b.kind = 'task' THEN CASE WHEN t.status IN ('completed', 'skipped') THEN 'done' ELSE 'not_ready' END
        WHEN b.kind = 'external' THEN 'not_ready'
        WHEN b.outcome IS NOT NULL THEN CASE  -- a reply: not sent (ready), its review failed (open), else an agent's
          WHEN b.status = 'ready' THEN 'ready' WHEN b.status = 'open' AND b.step = 'failed' THEN 'open' ELSE 'review' END
        WHEN EXISTS (SELECT 1 FROM blocker_waits bw JOIN open_blockers o ON o.id = bw.blocker_id WHERE bw.waiting_blocker_id = b.id) THEN 'not_ready'
        ELSE 'open'
      END AS TEXT) AS status
    FROM blockers b LEFT JOIN tasks t ON t.id = b.watched_task_id
    WHERE b.request_id IS NULL
  ) x
) w
WHERE w.status IS NOT w.was_status OR w.step IS NOT coalesce(w.was_step, '');
DROP INDEX blockers_checking;
ALTER TABLE blockers DROP COLUMN checking_until;
ALTER TABLE machines DROP COLUMN reviewer_at;
DROP TABLE run_stages;
