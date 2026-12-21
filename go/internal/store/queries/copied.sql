-- What a copy of the shared database leaves to that database's agents (copied_work, CopyFile).

-- name: ListWorkToLeave :many
-- What's with the agents now: requests, a request's newest message from the user with no answer (as ListQueuedRequests has
-- it), and questions and actions, also those that are checked before the user is asked.
SELECT CAST('requests' AS TEXT) AS entity, r.id, r.updated_at FROM requests r WHERE r.status = 'review'
UNION ALL
SELECT CAST('comments' AS TEXT), m.id, m.updated_at FROM comments m
WHERE m.request_id IS NOT NULL AND m.kind = 'comment' AND m.parent_id IS NULL AND m.actor <> 'agent'
  AND m.id = (SELECT max(x.id) FROM comments x WHERE x.request_id = m.request_id AND x.kind = 'comment' AND x.parent_id IS NULL AND x.actor <> 'agent')
  AND NOT EXISTS (SELECT 1 FROM comments a WHERE a.parent_id = m.id AND a.kind = 'comment')
UNION ALL
SELECT CAST('blockers' AS TEXT), b.id, b.updated_at FROM blockers b
WHERE b.resolved_at IS NULL AND (b.status = 'review' OR b.checking_until > strftime('%Y-%m-%dT%H:%M:%f000Z', 'now'));

-- name: InsertCopiedWork :exec
-- A copy of a copy has a row already: the newer look counts.
INSERT INTO copied_work (id, entity, row_id, row_updated_at, created_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (row_id) DO UPDATE SET row_updated_at = excluded.row_updated_at, created_at = excluded.created_at;

-- name: ListCopiedWork :many
SELECT row_id, row_updated_at FROM copied_work;

-- name: ForgetCopied :exec
-- Sent again here, it's this database's: its status changes, but not its updated_at, which the mark compares.
DELETE FROM copied_work WHERE row_id = ?;

-- name: ForgetListeners :exec
-- The sessions that listen to the shared database don't listen to its copy.
DELETE FROM listeners;

-- name: ForgetLiveStages :exec
-- Nor does anything run here that ran there: a live stage would keep what's sent again here from starting.
DELETE FROM run_stages WHERE ended_at IS NULL;

-- name: ForgetLiveJobs :exec
-- As ForgetLiveStages, for what another machine runs.
DELETE FROM agent_jobs WHERE ended_at IS NULL;
