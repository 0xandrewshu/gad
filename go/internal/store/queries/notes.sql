-- name: ListNotesByPlan :many
-- Unordered: callers sort by kind, then rank, in Go (plan.Document.Sort).
SELECT * FROM notes WHERE plan_id = ?;

-- name: GetNoteByID :one
SELECT * FROM notes WHERE id = ?;

-- name: InsertNote :exec
INSERT INTO notes (id, plan_id, task_id, slug, title, kind, body, rank, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateNote :exec
UPDATE notes SET task_id = ?, title = ?, kind = ?, body = ?, updated_at = ? WHERE id = ?;

-- name: SetNoteSlug :exec
-- A note's slug, which the store recomputes at the end of every save. A label, not a content
-- change, so updated_at stays.
UPDATE notes SET slug = ? WHERE id = ?;

-- name: SetNoteRank :exec
-- A note's place in its section. Not a content change, so updated_at stays.
UPDATE notes SET rank = ? WHERE id = ?;

-- name: DeleteNote :exec
DELETE FROM notes WHERE id = ?;
