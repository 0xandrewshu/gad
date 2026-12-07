-- name: ListArtifactsByPlan :many
-- A plan's artifacts, oldest first; Go sorts them by label.
SELECT * FROM artifacts WHERE plan_id = CAST(sqlc.arg(plan_id) AS TEXT) ORDER BY created_at, id;

-- name: ListArtifactTasksByPlan :many
-- The ties between a plan's artifacts and its tasks.
SELECT * FROM artifact_tasks WHERE plan_id = ? ORDER BY created_at, id;

-- name: GetArtifactByID :one
SELECT * FROM artifacts WHERE id = ?;

-- name: ListArtifactSlugsEver :many
-- Every label a plan's artifacts have had, deleted ones included, so that a number isn't used
-- again. change_pending has the rows this command has deleted so far.
SELECT slug FROM artifacts WHERE artifacts.plan_id = CAST(sqlc.arg(plan_id) AS TEXT)
UNION
SELECT CAST(json_extract(change_items.row, '$.slug') AS TEXT) FROM change_items
WHERE change_items.plan_id = sqlc.arg(plan_id) AND change_items.entity = 'artifacts'
UNION
SELECT CAST(json_extract(change_pending.row, '$.slug') AS TEXT) FROM change_pending
WHERE change_pending.plan_id = sqlc.arg(plan_id) AND change_pending.entity = 'artifacts';

-- name: InsertArtifact :exec
INSERT INTO artifacts (id, plan_id, slug, title, kind, target, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertRequestArtifact :exec
-- A request's note or link. A request has no history, so its numbers come from the artifacts it has.
INSERT INTO artifacts (id, request_id, slug, title, kind, target, text, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListArtifactsByRequest :many
-- A request's artifacts, oldest first. The UNIQUE (request_id, slug) index finds them.
SELECT * FROM artifacts WHERE request_id = ? ORDER BY created_at, id;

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

-- name: SetArtifactText :exec
-- A file's text; NULL takes it away. Only text and updated_at change.
UPDATE artifacts SET text = ?, updated_at = ? WHERE id = ?;

-- name: ListArtifactIDsWithText :many
-- A plan's artifacts that have a file's text, for the page to tell which files it can show.
SELECT id FROM artifacts WHERE plan_id = CAST(sqlc.arg(plan_id) AS TEXT) AND text IS NOT NULL;

-- name: CopyArtifactTexts :exec
-- A plan's copy gets the texts of the original's files, matched by label: the copy has the same labels.
UPDATE artifacts SET text = (SELECT o.text FROM artifacts o WHERE o.plan_id = CAST(sqlc.arg(from_plan_id) AS TEXT) AND o.slug = artifacts.slug)
WHERE artifacts.plan_id = CAST(sqlc.arg(to_plan_id) AS TEXT);
