-- name: ListCommentsByPlan :many
-- A plan's comments, oldest first. Ones saved by the same command are in the order of their IDs.
SELECT * FROM comments WHERE plan_id = ? ORDER BY created_at, id;

-- name: ListCommentsByBlocker :many
-- One question's or action's thread, replies included (a reply is on its parent's blocker), oldest first, in the
-- order ListCommentsByPlan gives them.
SELECT * FROM comments WHERE blocker_id = ? ORDER BY created_at, id;

-- name: GetCommentByID :one
SELECT * FROM comments WHERE id = ?;

-- name: InsertComment :exec
INSERT INTO comments (id, plan_id, blocker_id, request_id, parent_id, kind, verdict, body, actor, agent, session, host, repo, cwd, machine_id, started_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SetComment :exec
-- What it's on, what it replies to and who posted it never change. Its kind does only when the user
-- answers a question that they had sent back, or the reverse, before anyone replied.
UPDATE comments SET kind = ?, body = ?, updated_at = ? WHERE id = ?;

-- name: DeleteComment :exec
-- Its replies go with it (ON DELETE CASCADE).
DELETE FROM comments WHERE id = ?;

-- name: ListCommentReplies :many
-- The replies to a comment, oldest first: what deleting it deletes too, on a plan or a request alike.
SELECT * FROM comments WHERE parent_id = ? ORDER BY created_at, id;
