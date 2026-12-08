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
