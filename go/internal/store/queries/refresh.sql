-- What a database has been written, to tell whether a copy of it has fallen behind or has writes of its own (refresh.go).

-- name: ListChangeIDs :many
SELECT id FROM changes;

-- name: ListRunIDs :many
-- The log of what agents started, which isn't in a change.
SELECT id FROM runs;

-- name: ListStamps :many
-- Requests aren't in a change either: a new one, or a later update, is told by its updated_at. Nor is what's written on
-- one or on its blockers, which leaves the request's own updated_at as it was: those comments have no plan. And a
-- machine that joined, or was renamed or revoked: a refresh would drop one that joined the copy, whose tokens are its own.
SELECT id, updated_at FROM requests
UNION ALL
SELECT id, updated_at FROM comments WHERE plan_id IS NULL
UNION ALL
SELECT id, updated_at FROM machines;

-- name: ListOpenInvites :many
-- The invites nobody has used yet, which haven't expired. A copy has none of the original's (CopyFile), so one there was
-- made in the copy, for a machine that hasn't joined yet: a refresh would take it away.
SELECT id FROM machine_invites WHERE used_at IS NULL AND expires_at > strftime('%Y-%m-%dT%H:%M:%f000Z', 'now');
