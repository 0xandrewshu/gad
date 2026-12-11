-- name: ListTasksByPlan :many
-- Unordered: callers sort by phase, then slug, in Go (plan.Document.Sort); todos by rank.
SELECT * FROM tasks WHERE plan_id = ?;

-- name: GetTaskByID :one
SELECT * FROM tasks WHERE id = ?;

-- name: InsertTask :exec
INSERT INTO tasks (id, plan_id, phase_id, slug, title, kind, status, priority, comments,
  design, relevant_files, unknowns, verification, rank, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateTask :exec
UPDATE tasks
SET phase_id = ?, slug = ?, title = ?, kind = ?, status = ?, priority = ?, comments = ?,
  design = ?, relevant_files = ?, unknowns = ?, verification = ?, updated_at = ?
WHERE id = ?;

-- name: SetTaskSlug :exec
-- Moves a slug out of the way during a save that swaps slugs; see store.Save.
UPDATE tasks SET slug = ? WHERE id = ?;

-- name: SetTaskRank :exec
-- A todo's place in Future to-dos. Not a content change, so updated_at stays.
UPDATE tasks SET rank = ? WHERE id = ?;

-- name: DeleteTask :exec
DELETE FROM tasks WHERE id = ?;

-- name: GetTaskBySlug :one
-- A Task List row (not a to-do) by its plan's slug and its own: how a markdown plan names a task in
-- another plan ("plan-b:1.1").
SELECT t.* FROM tasks t JOIN plans p ON p.id = t.plan_id
WHERE p.slug = sqlc.arg(plan_slug) AND t.slug = sqlc.arg(task_slug) AND t.kind <> 'todo'
ORDER BY t.id
LIMIT 1;

-- name: SetTaskWorkedIn :exec
-- Where a task was worked, as someone recorded it (migration 00020), or NULLs to clear it. A content change: updated_at moves.
UPDATE tasks SET worked_in_workspace_id = ?, worked_in_at = ?, updated_at = ? WHERE id = ?;
