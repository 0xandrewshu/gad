-- name: ListLinksByPlan :many
-- The links a plan starts (plan-level and from its tasks), oldest first.
SELECT * FROM links WHERE plan_id = ? ORDER BY created_at, id;

-- name: ListLinksByTask :many
-- The links a task starts, oldest first.
SELECT * FROM links WHERE from_task_id = ? ORDER BY created_at, id;

-- name: ListLinksToPlan :many
-- Links from other plans into a plan or its tasks: a related link read from the other end, or
-- the plans that name it as their origin.
SELECT * FROM links WHERE to_plan_id = ? AND plan_id <> to_plan_id ORDER BY created_at, id;

-- name: ListLinksToTask :many
-- Links into a task, from any plan.
SELECT * FROM links WHERE to_task_id = ? ORDER BY created_at, id;

-- name: GetLinkByID :one
SELECT * FROM links WHERE id = ?;

-- name: InsertLink :exec
INSERT INTO links (id, plan_id, from_task_id, to_plan_id, to_task_id, slug, title, kind, orphan, to_ref, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SetLinkSlug :exec
-- A link's slug, which the store recomputes at the end of every save. A label, not a content
-- change, so updated_at stays.
UPDATE links SET slug = ? WHERE id = ?;

-- name: UpdateLink :exec
-- plan_id never changes, and the slug is set by SetLinkSlug; from_task_id can move within the plan.
UPDATE links SET from_task_id = ?, to_plan_id = ?, to_task_id = ?, title = ?, kind = ?, orphan = ?, to_ref = ?, updated_at = ?
WHERE id = ?;

-- name: DeleteLink :exec
DELETE FROM links WHERE id = ?;

-- name: ListOrphanLinks :many
-- Every orphan link, in any plan: the ones a newly stored plan may resolve.
SELECT * FROM links WHERE orphan = 1 ORDER BY created_at, id;
