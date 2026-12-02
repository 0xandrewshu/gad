-- name: ListBlockersByPlan :many
-- A plan's blockers, oldest first (slug order would sort blocker-10 before blocker-2).
SELECT * FROM blockers WHERE plan_id = ? ORDER BY created_at, id;

-- name: ListBlockersByTask :many
-- The blockers a task holds, oldest first.
SELECT * FROM blockers WHERE task_id = ? ORDER BY created_at, id;

-- name: ListBlockersByBlockingTask :many
-- The task blockers waiting on a task, in any plan: what finishing it unblocks.
SELECT * FROM blockers WHERE blocking_task_id = ? ORDER BY created_at, id;

-- name: ListOpenBlockersByPlan :many
-- A plan's open blockers, by the rule in the open_blockers view.
SELECT * FROM open_blockers WHERE plan_id = ? ORDER BY created_at, id;

-- name: ListOpenBlockersByKind :many
-- Open blockers of one kind across every plan. kind 'user' is the "waiting on me" list.
SELECT * FROM open_blockers WHERE kind = ? ORDER BY created_at, id;

-- name: GetBlockerByID :one
SELECT * FROM blockers WHERE id = ?;

-- name: InsertBlocker :exec
INSERT INTO blockers (id, plan_id, task_id, blocking_task_id, slug, title, kind, not_before, outcome, cleared_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SetBlockerSlug :exec
-- A blocker's slug, which the store recomputes at the end of every save. A label, not a content
-- change, so updated_at stays.
UPDATE blockers SET slug = ? WHERE id = ?;

-- name: UpdateBlocker :exec
-- plan_id never changes, and the slug is set by SetBlockerSlug; task_id can move within the plan.
UPDATE blockers SET task_id = ?, blocking_task_id = ?, title = ?, kind = ?, not_before = ?, outcome = ?, cleared_at = ?, updated_at = ?
WHERE id = ?;

-- name: DeleteBlocker :exec
DELETE FROM blockers WHERE id = ?;
