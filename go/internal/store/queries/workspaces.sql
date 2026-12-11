-- name: ListWorkspaces :many
-- Every workspace, with its newest change's time and commit. The changes_workspace_id index gives the newest.
SELECT w.*,
  CAST(COALESCE((SELECT c.created_at FROM changes c WHERE c.workspace_id = w.id ORDER BY c.id DESC LIMIT 1), '') AS TEXT) AS last_used_at,
  CAST(COALESCE((SELECT c.commit_hash FROM changes c WHERE c.workspace_id = w.id ORDER BY c.id DESC LIMIT 1), '') AS TEXT) AS last_commit
FROM workspaces w ORDER BY w.slug;

-- name: FindWorkspace :one
-- The workspace of a place on a machine; branch is '' on a detached HEAD. Without a machine (the store's tests), the one
-- of the hostname that has none. The workspaces_place index finds the repo and directory.
SELECT id FROM workspaces
WHERE repo = sqlc.arg(repo) AND directory = sqlc.arg(directory) AND COALESCE(branch, '') = CAST(sqlc.arg(branch) AS TEXT)
  AND (machine_id = sqlc.narg(machine_id) OR (sqlc.narg(machine_id) IS NULL AND machine_id IS NULL AND host = sqlc.arg(host)));

-- name: WorkspaceSlugTaken :one
SELECT EXISTS (SELECT 1 FROM workspaces WHERE slug = ?) AS taken;

-- name: InsertWorkspace :exec
INSERT INTO workspaces (id, slug, host, machine_id, repo, directory, branch, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListInProgress :many
-- Every task in progress, in plans being worked (active: not paused, completed or archived), with its plan's slug.
SELECT t.id, t.plan_id, t.slug, p.slug AS plan_slug FROM tasks t
JOIN plans p ON p.id = t.plan_id
WHERE t.status = 'in_progress' AND p.status = 'active';

-- name: ListTaskStatuses :many
-- A task's status after each change to it, oldest first, with the workspace of the change.
SELECT i.change_id, i.op, CAST(COALESCE(json_extract(i.row, '$.status'), '') AS TEXT) AS status, c.workspace_id
FROM change_items i JOIN changes c ON c.id = i.change_id
WHERE i.plan_id = ? AND i.entity = 'tasks' AND i.row_id = ?
ORDER BY i.change_id, i.id;

-- name: ListPlanTaskStatuses :many
-- Every task's status after each change to it in one plan, oldest first, with where (machine too) and by whom the change was made.
-- The workspace is NULL for a change made outside a git repo or before workspaces.
SELECT i.row_id, CAST(COALESCE(json_extract(i.row, '$.status'), '') AS TEXT) AS status,
  c.created_at, COALESCE(c.session, '') AS session, COALESCE(c.host, '') AS host, COALESCE(c.commit_hash, '') AS commit_hash,
  COALESCE(w.directory, c.cwd, '') AS directory, w.branch,
  COALESCE(m.id, '') AS machine_id, COALESCE(m.title, '') AS machine_title
FROM change_items i JOIN changes c ON c.id = i.change_id LEFT JOIN workspaces w ON w.id = c.workspace_id
  LEFT JOIN machines m ON m.id = c.machine_id
WHERE i.plan_id = ? AND i.entity = 'tasks' AND c.undone_by IS NULL
ORDER BY i.change_id, i.id;

-- name: ListPlanWorkedInRecords :many
-- The plan's tasks that have a recorded worked-in (migration 00020), with its workspace and machine.
SELECT t.id, CAST(COALESCE(t.worked_in_at, '') AS TEXT) AS worked_at, w.host, w.directory, w.branch,
  CAST(COALESCE(w.machine_id, '') AS TEXT) AS machine_id, CAST(COALESCE(m.title, '') AS TEXT) AS machine_title
FROM tasks t
JOIN workspaces w ON w.id = t.worked_in_workspace_id
LEFT JOIN machines m ON m.id = w.machine_id
WHERE t.plan_id = ?;
