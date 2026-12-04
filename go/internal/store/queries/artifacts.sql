-- name: ListArtifactsByPlan :many
-- A plan's artifacts, oldest first; Go sorts them by label.
SELECT * FROM artifacts WHERE plan_id = ? ORDER BY created_at, id;

-- name: ListArtifactTasksByPlan :many
-- The ties between a plan's artifacts and its tasks.
SELECT * FROM artifact_tasks WHERE plan_id = ? ORDER BY created_at, id;

-- name: GetArtifactByID :one
SELECT * FROM artifacts WHERE id = ?;

-- name: ListArtifactSlugsEver :many
-- Every label a plan's artifacts have had, deleted ones included, so that a number isn't used
-- again. change_pending has the rows this command has deleted so far.
SELECT slug FROM artifacts WHERE artifacts.plan_id = sqlc.arg(plan_id)
UNION
SELECT CAST(json_extract(change_items.row, '$.slug') AS TEXT) FROM change_items
WHERE change_items.plan_id = sqlc.arg(plan_id) AND change_items.entity = 'artifacts'
UNION
SELECT CAST(json_extract(change_pending.row, '$.slug') AS TEXT) FROM change_pending
WHERE change_pending.plan_id = sqlc.arg(plan_id) AND change_pending.entity = 'artifacts';

-- name: InsertArtifact :exec
INSERT INTO artifacts (id, plan_id, slug, title, kind, target, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateArtifact :exec
-- plan_id and kind never change: the label says the kind, and people refer to the label. Its number
-- changes only when two branches each gave it out, and one is renumbered in the plan file.
UPDATE artifacts SET slug = ?, title = ?, target = ?, updated_at = ? WHERE id = ?;

-- name: DeleteArtifact :exec
DELETE FROM artifacts WHERE id = ?;

-- name: InsertArtifactTask :exec
INSERT INTO artifact_tasks (id, plan_id, artifact_id, task_id, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: DeleteArtifactTask :exec
DELETE FROM artifact_tasks WHERE id = ?;

-- name: ListArtifactTargets :many
-- Where every plan's artifacts are, to find the files no plan has.
SELECT plans.slug, plans.repo, artifacts.target FROM artifacts
JOIN plans ON plans.id = artifacts.plan_id
ORDER BY plans.slug, artifacts.target;
