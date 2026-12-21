-- name: MachineExists :one
SELECT EXISTS (SELECT 1 FROM machines WHERE id = ?) AS found;

-- name: FindMachineByHost :one
-- The machine first seen with a hostname, for a machine without a machine.toml: an upgrade from before machines made one per
-- hostname. The oldest, if two share it.
SELECT id, title FROM machines WHERE host = ? ORDER BY id LIMIT 1;

-- name: GetMachineSlug :one
SELECT slug FROM machines WHERE id = ?;

-- name: MachineSlugTaken :one
SELECT EXISTS (SELECT 1 FROM machines WHERE slug = ?) AS taken;

-- name: InsertMachine :exec
INSERT INTO machines (id, slug, title, host, last_seen_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: SeeMachine :exec
-- Not a change to what the machine is, so updated_at stays.
UPDATE machines SET last_seen_at = ? WHERE id = ?;

-- name: ListMachines :many
-- Every machine, by slug (`gad machines list`). The token's hash is the server's alone: never read here.
SELECT id, slug, title, host, joined_at, last_seen_at, revoked_at, created_at, updated_at, polled_at FROM machines ORDER BY slug;

-- name: SetMachineName :exec
UPDATE machines SET slug = ?, title = ?, updated_at = ? WHERE id = ?;

-- name: InsertInvite :exec
INSERT INTO machine_invites (id, for_machine_id, code_hash, expires_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?);

-- name: FindInvite :one
-- An invite by its code's hash, through the UNIQUE index on code_hash.
SELECT id, for_machine_id, expires_at, used_at FROM machine_invites WHERE code_hash = ?;

-- name: UseInvite :exec
UPDATE machine_invites SET machine_id = ?, used_at = ?, updated_at = ? WHERE id = ?;

-- name: SetMachineToken :exec
-- A join: the new token's hash, when, and a revoke undone (the invite named this machine: the user saying yes again).
UPDATE machines SET token_hash = ?, joined_at = ?, revoked_at = NULL, updated_at = ? WHERE id = ?;

-- name: FindMachineByToken :one
-- The machine a token was given to, by its hash. No index: a server has a handful of machines.
SELECT id FROM machines WHERE token_hash = ?;

-- name: RevokeMachine :exec
-- Its token stops working; token_hash stays, so a call with it is refused with the machine's name.
UPDATE machines SET revoked_at = ?, updated_at = ? WHERE id = ? AND revoked_at IS NULL;

-- name: ForgetTokens :exec
-- For a copy of a server's database (CopyFile): no machine has joined the copy, polled it or reviews for it. updated_at stays, so that this isn't taken
-- for a write of the copy's own (refresh.go).
UPDATE machines SET token_hash = NULL, joined_at = NULL, polled_at = NULL, reviewer_at = NULL;

-- name: ForgetInvites :exec
-- As ForgetTokens: a code that the server made lets nobody in at its copy. A used one is kept, as a record.
DELETE FROM machine_invites WHERE used_at IS NULL;

-- name: MachineHasToken :one
-- Whether a machine's token still works: joined, and not revoked.
SELECT EXISTS (SELECT 1 FROM machines WHERE id = ? AND token_hash IS NOT NULL AND revoked_at IS NULL) AS live;

-- name: MergeClashingWorkspaces :many
-- The workspaces of one machine that the other has a workspace for, in the same repo, directory and branch.
SELECT a.slug FROM workspaces a JOIN workspaces b
  ON b.repo = a.repo AND b.directory = a.directory AND COALESCE(b.branch, '') = COALESCE(a.branch, '') AND b.machine_id = ?
WHERE a.machine_id = ? ORDER BY a.slug;

-- name: MergeMachineWorkspaces :exec
UPDATE workspaces SET machine_id = ? WHERE machine_id = ?;

-- name: MergeMachineChanges :exec
UPDATE changes SET machine_id = ? WHERE machine_id = ?;

-- name: MergeMachineRuns :exec
UPDATE runs SET machine_id = ? WHERE machine_id = ?;

-- name: MergeMachineRunStages :exec
UPDATE run_stages SET machine_id = ? WHERE machine_id = ?;

-- name: MergeMachineComments :exec
UPDATE comments SET machine_id = ? WHERE machine_id = ?;

-- name: MergeMachineJobs :exec
UPDATE agent_jobs SET machine_id = ? WHERE machine_id = ?;

-- name: MergeMachineInvites :exec
UPDATE machine_invites SET machine_id = ? WHERE machine_id = ?;

-- name: MergeMachineInviteTargets :exec
UPDATE machine_invites SET for_machine_id = ? WHERE for_machine_id = ?;

-- name: DeleteMachine :exec
DELETE FROM machines WHERE id = ?;

-- name: SeeReviewer :exec
-- A gad serve with a reviewer runs there. Not a change to what the machine is, so updated_at stays.
UPDATE machines SET reviewer_at = ? WHERE id = ?;

-- name: AnyReviewer :one
-- Whether one ran somewhere since a time. A database has a handful of machines.
SELECT EXISTS (SELECT 1 FROM machines WHERE reviewer_at >= ? AND revoked_at IS NULL) AS found;
