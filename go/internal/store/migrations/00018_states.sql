-- +goose Up

-- One state model for requests and blockers. Both get the same
-- status, named by whose turn it is: not_ready (nobody yet), open (the user's: "Ready for you"), ready (replied, not
-- sent: "Needs review"), review (an agent's), done, dropped. step says why or how far.
--
-- blockers.resolved_at is set exactly when a blocker is done or dropped, except a task blocker, which stays NULL as
-- before: open_blockers, and so what holds tasks up, needs no new rule. A replied blocker that isn't reviewed yet has
-- an outcome and no resolved_at.
--
-- No updated_at changes here: unfinished_runs compares it with when a run started.
--
-- A blocker's status follows from the rest of its row and from what it waits on, so the history doesn't record status or
-- step: the triggers and Restore stay as they are, and gad works the status out again after every write
-- (blockers_stale_status below). Nothing here touches a plan blocker's other columns, so no history is recorded.

ALTER TABLE requests ADD COLUMN step TEXT;  -- open: questions, draft or failed; ready: answers; review: queued, checking or applying; done: changed or unchanged. NULL when dropped (no CHECK: see guideline)
ALTER TABLE blockers ADD COLUMN status TEXT NOT NULL DEFAULT 'open';  -- not_ready, open, ready, review, done or dropped (no CHECK: see guideline)
ALTER TABLE blockers ADD COLUMN step TEXT;  -- open: failed; ready and review: clarify or changes when the reply sends it back. NULL otherwise

-- What the requests were, for the blockers' backfill.
CREATE TEMP TABLE was AS SELECT id, status FROM requests;

-- The newest thing the user said on each request blocker, and when a check last looked at it.
CREATE TEMP TABLE said AS
SELECT b.id,
  (SELECT c.kind FROM comments c WHERE c.blocker_id = b.id AND c.kind IN ('answer', 'send_back') ORDER BY c.updated_at DESC, c.id DESC LIMIT 1) AS kind,
  (SELECT max(c.updated_at) FROM comments c WHERE c.blocker_id = b.id AND c.kind IN ('answer', 'send_back')) AS at,
  (SELECT max(c.created_at) FROM comments c WHERE c.request_id = b.request_id AND c.kind = 'check') AS checked_at
FROM blockers b WHERE b.request_id IS NOT NULL;

-- Request blockers follow their request.
UPDATE blockers SET status = (
  SELECT CASE
    WHEN s.kind IS NOT NULL AND r.status IN ('waiting', 'queued', 'checking') AND (s.checked_at IS NULL OR s.checked_at < s.at)
      THEN CASE r.status WHEN 'waiting' THEN 'ready' ELSE 'review' END
    WHEN blockers.resolved_at IS NOT NULL THEN 'done'
    WHEN r.status IN ('done', 'cancelled') THEN 'dropped'
    ELSE 'open' END
  FROM was r, said s WHERE r.id = blockers.request_id AND s.id = blockers.id)
WHERE request_id IS NOT NULL;

UPDATE blockers SET step = 'clarify'
WHERE request_id IS NOT NULL AND status IN ('ready', 'review') AND (SELECT s.kind FROM said s WHERE s.id = blockers.id) = 'send_back';

UPDATE blockers SET resolved_at = NULL WHERE status IN ('ready', 'review', 'open') AND request_id IS NOT NULL;
-- A resolved question has an outcome.
UPDATE blockers SET resolved_at = updated_at, outcome = coalesce(outcome, 'Dropped: the request ended without an answer.')
WHERE status = 'dropped' AND resolved_at IS NULL;

-- Requests. drafted is today's Request.Drafted: a proposal with at least one change.
CREATE TEMP TABLE drafted AS
SELECT id FROM requests WHERE check_only = 1 AND proposal IS NOT NULL AND json_valid(proposal) AND coalesce(json_array_length(proposal, '$.changes'), 0) > 0;

UPDATE requests SET step = CASE status
    WHEN 'queued' THEN 'queued'
    WHEN 'checking' THEN CASE WHEN proposal IS NULL OR check_only = 1 THEN 'checking' ELSE 'applying' END
    WHEN 'waiting' THEN CASE
      WHEN EXISTS (SELECT 1 FROM blockers b WHERE b.request_id = requests.id AND b.status = 'open') THEN 'questions'
      WHEN EXISTS (SELECT 1 FROM blockers b WHERE b.request_id = requests.id AND b.status = 'ready') THEN 'answers'
      WHEN id IN (SELECT id FROM drafted) THEN 'draft'
      ELSE 'answers' END
    WHEN 'checked' THEN CASE WHEN id IN (SELECT id FROM drafted) THEN 'draft' ELSE 'unchanged' END
    WHEN 'failed' THEN 'failed'
    WHEN 'done' THEN CASE WHEN EXISTS (SELECT 1 FROM changes c WHERE c.request_id = requests.id)
      OR EXISTS (SELECT 1 FROM comments c WHERE c.request_id = requests.id AND c.kind = 'step') THEN 'changed' ELSE 'unchanged' END
  END;

UPDATE requests SET status = CASE
    WHEN status IN ('queued', 'checking') THEN 'review'
    WHEN step = 'answers' THEN 'ready'
    WHEN step IN ('questions', 'draft', 'failed') THEN 'open'
    WHEN status = 'cancelled' THEN 'dropped'
    ELSE 'done' END;

-- Failed and drafted requests were finished and now wait on the user. A plan takes one unfinished request, so one that
-- a newer request on the same plan has overtaken is dropped instead.
UPDATE requests SET status = 'dropped', step = NULL
WHERE finished_at IS NOT NULL AND status = 'open' AND EXISTS (
  SELECT 1 FROM request_plans mine JOIN request_plans theirs ON theirs.plan_id = mine.plan_id
  JOIN requests n ON n.id = theirs.request_id
  WHERE mine.request_id = requests.id AND n.created_at > requests.created_at);
UPDATE requests SET finished_at = NULL WHERE status = 'open';

DROP TABLE drafted;
DROP TABLE said;
DROP TABLE was;

DROP VIEW open_blockers;
-- One row for each task that waits on it, or one with task_id NULL when none does (00014), now with status and step.
CREATE VIEW open_blockers AS
SELECT b.id, b.plan_id, b.request_id, w.task_id, b.watched_task_id, b.slug, b.title, b.kind, b.body,
  b.relevant_files, b.status, b.step, b.outcome, b.resolved_at, b.created_at, b.updated_at
FROM blockers b
LEFT JOIN tasks t ON t.id = b.watched_task_id
LEFT JOIN blocker_waits w ON w.blocker_id = b.id AND w.task_id IS NOT NULL
WHERE b.resolved_at IS NULL
  AND (b.kind <> 'task' OR t.status IS NULL OR t.status NOT IN ('completed', 'skipped'));

-- The plan blockers whose stored status or step isn't what the rest says, with what they should be. gad reads it at the
-- end of every write and fixes each row (Tx.syncBlockers), which keeps task, wait and reply changes in one rule. A
-- request's blockers are moved by Go instead, with their request. It scans blockers, a few hundred rows.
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

-- The backfill of the plan blockers: the view's own rule.
UPDATE blockers SET
  status = (SELECT s.status FROM blockers_stale_status s WHERE s.id = blockers.id),
  step = (SELECT nullif(s.step, '') FROM blockers_stale_status s WHERE s.id = blockers.id)
WHERE id IN (SELECT id FROM blockers_stale_status);

-- No index on either status: gad lists requests and a plan's blockers whole, and both tables are small.

-- +goose Down

-- The old words again. done with step unchanged was checked only when the request just checked.
DROP VIEW blockers_stale_status;
UPDATE requests SET status = CASE
    WHEN status = 'review' THEN CASE step WHEN 'queued' THEN 'queued' ELSE 'checking' END
    WHEN status = 'ready' THEN 'waiting'
    WHEN status = 'open' THEN CASE step WHEN 'draft' THEN 'checked' WHEN 'failed' THEN 'failed' ELSE 'waiting' END
    WHEN status = 'dropped' THEN 'cancelled'
    WHEN check_only = 1 AND step = 'unchanged' THEN 'checked'
    ELSE 'done' END;
UPDATE requests SET finished_at = updated_at WHERE status IN ('checked', 'failed') AND finished_at IS NULL;
-- A replied request blocker counted as answered.
UPDATE blockers SET resolved_at = updated_at WHERE request_id IS NOT NULL AND status IN ('ready', 'review') AND step IS NULL AND outcome IS NOT NULL;

DROP VIEW open_blockers;
CREATE VIEW open_blockers AS
SELECT b.id, b.plan_id, b.request_id, w.task_id, b.watched_task_id, b.slug, b.title, b.kind, b.body,
  b.relevant_files, b.outcome, b.resolved_at, b.created_at, b.updated_at
FROM blockers b
LEFT JOIN tasks t ON t.id = b.watched_task_id
LEFT JOIN blocker_waits w ON w.blocker_id = b.id AND w.task_id IS NOT NULL
WHERE b.resolved_at IS NULL
  AND (b.kind <> 'task' OR t.status IS NULL OR t.status NOT IN ('completed', 'skipped'));
ALTER TABLE blockers DROP COLUMN step;
ALTER TABLE blockers DROP COLUMN status;
ALTER TABLE requests DROP COLUMN step;
