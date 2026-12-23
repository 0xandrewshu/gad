-- name: ListQueuedBlockers :many
-- The questions and actions of the plans of some repos, or of every plan when every_repo is set (gad inbox wait --scope
-- global), that are queued for an agent (gad inbox wait): the user sent their
-- reply to the agents (status review) and nobody has resolved it; its outcome is the user's own words, which is what
-- tells it from an agent's answer that waits for its review. held_since is when another session started on it, if that one
-- hasn't finished: gad runs start refuses it to this one then (StartRun, unfinished_runs), else "". A recent start
-- counts also when the question looks changed since, as it does when the clock was set back in between. What a copy left to
-- the shared database's agents (copied_work) isn't queued here. Read only.
SELECT p.slug AS plan_slug, CAST(COALESCE(p.repo, '') AS TEXT) AS repo, b.slug AS number, b.id, CAST(COALESCE(b.step, '') AS TEXT) AS step, b.updated_at,
  CAST(COALESCE((SELECT s.created_at FROM runs s WHERE s.entity = 'blockers' AND s.row_id = b.id AND s.action = 'started'
    AND s.id = (SELECT max(l.id) FROM runs l WHERE l.entity = 'blockers' AND l.row_id = b.id)
    AND s.session <> sqlc.arg(session) AND (s.created_at > sqlc.arg(recent) OR b.updated_at <= s.created_at)), '') AS TEXT) AS held_since
FROM blockers b JOIN plans p ON p.id = b.plan_id
WHERE b.status = 'review' AND b.resolved_at IS NULL AND b.outcome IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM copied_work w WHERE w.row_id = b.id AND w.row_updated_at = b.updated_at)
  AND EXISTS (SELECT 1 FROM comments c WHERE c.blocker_id = b.id AND c.body = b.outcome AND (c.actor = 'user' OR c.session = 'human'))
  AND (CAST(sqlc.arg(every_repo) AS INTEGER) OR p.repo IN (sqlc.slice(repos))) -- last: sqlc numbers the others ?1 to ?3, and the slice's marks come after them
ORDER BY b.updated_at, b.id;

-- name: ListQueuedRequests :many
-- Requests whose newest message from the user has no answer, for an agent to answer: a request about a plan of one of
-- the repos, or about no plan (any agent may take it), or any with every_repo; a plan taken off the request doesn't
-- count. repos lists the repos of its plans, one a line, for a wait on every repo to leave it to their own listeners. A message is a plain comment on the request with no parent, by
-- anyone but an agent; its answer is a plain comment that names it as its parent (Unanswered). One that a copy left to the
-- shared database's agents (copied_work) isn't queued here. It only reads.
SELECT r.slug AS number, r.id, m.updated_at,
  CAST(COALESCE((SELECT group_concat(d.repo, char(10)) FROM (SELECT DISTINCT p.repo FROM request_plans rp JOIN plans p ON p.id = rp.plan_id
    WHERE rp.request_id = r.id AND rp.role <> 'removed' AND p.repo IS NOT NULL ORDER BY p.repo) d), '') AS TEXT) AS repos
FROM requests r
JOIN comments m ON m.request_id = r.id AND m.kind = 'comment' AND m.parent_id IS NULL AND m.actor <> 'agent'
WHERE m.id = (SELECT max(x.id) FROM comments x WHERE x.request_id = r.id AND x.kind = 'comment' AND x.parent_id IS NULL AND x.actor <> 'agent')
  AND NOT EXISTS (SELECT 1 FROM comments a WHERE a.request_id = r.id AND a.parent_id = m.id AND a.kind = 'comment')
  AND NOT EXISTS (SELECT 1 FROM copied_work w WHERE w.row_id = m.id AND w.row_updated_at = m.updated_at)
  AND (CAST(sqlc.arg(every_repo) AS INTEGER)
       OR EXISTS (SELECT 1 FROM request_plans rp JOIN plans p ON p.id = rp.plan_id WHERE rp.request_id = r.id AND rp.role <> 'removed' AND p.repo IN (sqlc.slice(repos)))
       OR NOT EXISTS (SELECT 1 FROM request_plans rp WHERE rp.request_id = r.id AND rp.role <> 'removed'))
ORDER BY m.updated_at, m.id;
