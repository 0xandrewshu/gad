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

-- name: ListPointingAt :many
-- The links other plans have to a plan or its tasks. For archiving a plan whose copy goes on in its place, so not a
-- copy's own origin. What waits on its tasks is ListWaitsPointingAt.
SELECT p.slug AS plan_slug, l.slug AS slug FROM links l JOIN plans p ON p.id = l.plan_id
WHERE l.plan_id <> sqlc.arg(plan_id) AND l.to_plan_id = sqlc.arg(plan_id) AND NOT (l.kind = 'origin' AND l.title = 'copy')
ORDER BY 1, 2;

-- name: ListWaitsPointingAt :many
-- The waits of other plans' tasks and questions on a plan's tasks, by the plan they're in, which names them in its
-- document. No index on watched_task_id alone: a scan of blockers is cheap.
SELECT w.* FROM blocker_waits w JOIN blockers b ON b.id = w.blocker_id
WHERE w.plan_id <> CAST(sqlc.arg(plan_id) AS TEXT)
  AND b.watched_task_id IN (SELECT t.id FROM tasks t WHERE t.plan_id = CAST(sqlc.arg(plan_id) AS TEXT))
ORDER BY w.plan_id, w.created_at, w.id;

-- name: ListCopies :many
-- Each plan that's a copy of another, with the other's slug: its plan-level origin link titled "copy".
SELECT l.plan_id, p.slug AS copy_of FROM links l JOIN plans p ON p.id = l.to_plan_id
WHERE l.kind = 'origin' AND l.title = 'copy' AND l.from_task_id IS NULL;
