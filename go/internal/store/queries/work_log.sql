-- name: ListWorkLogByPlan :many
-- A plan's Work Log in its order; uses the UNIQUE (plan_id, slug) index to find the plan's rows.
SELECT * FROM work_log WHERE plan_id = ? ORDER BY rank, id;

-- name: GetWorkLogByID :one
SELECT * FROM work_log WHERE id = ?;

-- name: InsertWorkLog :exec
INSERT INTO work_log (id, plan_id, task_id, slug, title, body, rank, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateWorkLog :exec
UPDATE work_log SET task_id = ?, title = ?, body = ?, updated_at = ? WHERE id = ?;

-- name: SetWorkLogSlug :exec
-- An entry's slug, which the store recomputes at the end of every save. A label, not a content change, so
-- updated_at stays.
UPDATE work_log SET slug = ? WHERE id = ?;

-- name: SetWorkLogRank :exec
-- An entry's place in the Work Log. Not a content change, so updated_at stays.
UPDATE work_log SET rank = ? WHERE id = ?;

-- name: DeleteWorkLog :exec
DELETE FROM work_log WHERE id = ?;
