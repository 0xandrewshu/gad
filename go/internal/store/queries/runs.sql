-- name: InsertRun :exec
INSERT INTO runs (id, plan_id, workspace_id, machine_id, entity, row_id, action, session, agent, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListUnfinishedRuns :many
-- The last start on each task and question of a plan that isn't finished, with where it was (the machine from its runs
-- row) and when its session last wrote to the plan ('' when it hasn't).
SELECT u.id, u.workspace_id, u.entity, u.row_id, u.session, u.agent, u.created_at,
  CAST(COALESCE(w.slug, '') AS TEXT) AS workspace, CAST(COALESCE(w.directory, '') AS TEXT) AS directory, CAST(COALESCE(w.branch, '') AS TEXT) AS branch,
  CAST(COALESCE(m.id, '') AS TEXT) AS machine_id, CAST(COALESCE(m.title, '') AS TEXT) AS machine_title,
  CAST(COALESCE((SELECT c.created_at FROM changes c WHERE c.session = u.session
    AND EXISTS (SELECT 1 FROM change_items i WHERE i.plan_id = u.plan_id AND i.change_id = c.id) ORDER BY c.id DESC LIMIT 1), '') AS TEXT) AS last_write
FROM unfinished_runs u LEFT JOIN workspaces w ON w.id = u.workspace_id
  JOIN runs r ON r.id = u.id LEFT JOIN machines m ON m.id = r.machine_id
WHERE u.plan_id = ? ORDER BY u.id;

-- name: LastRun :one
-- The last row about one thing, through the runs_row index.
SELECT action, session FROM runs WHERE entity = ? AND row_id = ? ORDER BY id DESC LIMIT 1;

-- name: ListRuns :many
-- Every row of the log, newest first, with what it's about as it's called now ('' for what was deleted since).
SELECT r.*, CAST(COALESCE(w.slug, '') AS TEXT) AS workspace,
  CAST(COALESCE(p.slug, '') AS TEXT) AS plan_slug, p.repo AS plan_repo, CAST(COALESCE(t.slug, b.slug, '') AS TEXT) AS row_slug,
  CAST(EXISTS (SELECT 1 FROM unfinished_runs u WHERE u.id = r.id) AS INTEGER) AS unfinished
FROM runs r
LEFT JOIN workspaces w ON w.id = r.workspace_id
LEFT JOIN plans p ON p.id = r.plan_id
LEFT JOIN tasks t ON r.entity = 'tasks' AND t.id = r.row_id
LEFT JOIN blockers b ON r.entity = 'blockers' AND b.id = r.row_id
ORDER BY r.id DESC;

-- name: ListCutOffServeRuns :many
-- The questions that a gad serve's agent was on when that server stopped (api.RecoverRuns): still with the agents
-- (status review) and unchanged since the last start on them, which a gad serve's agent made ("serve-...") before a time,
-- and with nothing after it but its own end. ended is 1 when the server that stopped logged that end, and 0 when it
-- didn't: it crashed, or it's another server that's still running it. Driven by the questions in review, which are few.
-- since is when the stage it's in began, for a run that has gone on to another one after its start. In a copy, one that was
-- at work in the shared database is that server's still (copied_work).
SELECT s.id, CAST(COALESCE(s.plan_id, '') AS TEXT) AS plan_id, s.row_id, s.session, s.created_at,
  CAST(COALESCE((SELECT g.created_at FROM run_stages g WHERE g.entity = 'blockers' AND g.row_id = b.id AND g.session = s.session
    AND g.ended_at IS NULL ORDER BY g.id DESC LIMIT 1), s.created_at) AS TEXT) AS since,
  CAST(EXISTS (SELECT 1 FROM runs e WHERE e.entity = 'blockers' AND e.row_id = b.id AND e.id > s.id) AS INTEGER) AS ended
FROM blockers b
JOIN runs s ON s.id = (SELECT max(l.id) FROM runs l WHERE l.entity = 'blockers' AND l.row_id = b.id AND l.action = 'started')
WHERE b.status = 'review' AND NOT EXISTS (SELECT 1 FROM copied_work w WHERE w.row_id = b.id AND w.row_updated_at = b.updated_at)
  AND b.updated_at <= s.created_at AND s.session LIKE 'serve-%' AND s.created_at < ?
  AND NOT EXISTS (SELECT 1 FROM runs o WHERE o.entity = 'blockers' AND o.row_id = b.id AND o.id > s.id
    AND (o.session <> s.session OR o.action <> 'ended'))
ORDER BY s.id;
