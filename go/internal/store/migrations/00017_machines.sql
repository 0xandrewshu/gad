-- +goose Up

-- Machines: every change, workspace, run and
-- comment is tied to the machine it came from, which gad knows by an ID and, once it has joined a server, by a token.
-- A hostname changes with the network and any client can claim one, so it stays only as what was seen then.
--
-- Machines have no history: they aren't part of a plan, and are never deleted (a revoked one keeps its rows, since
-- the history points at them). A rename shows everywhere, history included, since rows name the machine by its ID.

-- A computer that gad runs on. gad makes the row at the first write from a machine it doesn't know, with the ID in that
-- machine's ~/.config/gad/machine.toml. The backfill below makes one for each hostname already recorded.
CREATE TABLE machines (
  id            TEXT PRIMARY KEY,      -- UUIDv7, the machine's ID, as in its ~/.config/gad/machine.toml
  slug          TEXT NOT NULL UNIQUE,  -- its name in commands and workspace slugs, from the hostname at first: lowercase, ".local" dropped, other characters than a-z, 0-9 and - as "-" ("sams-macbook-pro"). Ends in "-2", "-3"... when another machine has it. UNIQUE: `gad machines get <slug>` finds one
  title         TEXT NOT NULL,         -- its name for people, from the hostname at first with ".local" dropped ("Sams-MacBook-Pro"); `gad machines rename` changes it and the slug
  host          TEXT NOT NULL,         -- the hostname it was first seen with, as os.Hostname gave it; never changes. A machine without a machine.toml takes the row with its hostname, once
  token_hash    TEXT,                  -- hex SHA-256 of the token `gad machines join` gave it; the server keeps no token itself. NULL for a machine that has never joined this server (every machine in a local database)
  joined_at     TEXT,                  -- when it last joined (RFC 3339, UTC): a join again after a lost token replaces token_hash and sets this. NULL as for token_hash
  last_seen_at  TEXT,                  -- when it last ran a command here (RFC 3339, UTC). Not a change of its contents: setting it leaves updated_at alone. NULL before its first command
  revoked_at    TEXT,                  -- when `gad machines revoke` stopped its token (RFC 3339, UTC); a join with a new invite clears it. NULL while it may run commands
  created_at    TEXT NOT NULL,         -- when gad first saw it (RFC 3339, UTC)
  updated_at    TEXT NOT NULL          -- when the row's contents last changed (RFC 3339, UTC)
);

-- A one-time code that `gad machines invite` printed on the server, for one `gad machines join`. A log table
-- (docs/guidelines/schema.md): no slug or title, since nothing names an invite but its code. Rows are kept after use,
-- so the server can say which invite let a machine in.
CREATE TABLE machine_invites (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  machine_id  TEXT REFERENCES machines(id),  -- the machine that joined with it; NULL until it's used. Machines are never deleted, so no cascade
  code_hash   TEXT NOT NULL UNIQUE,  -- hex SHA-256 of the code; the code itself is shown once and not kept. UNIQUE: a join finds its invite by the code
  expires_at  TEXT NOT NULL,         -- after this a join with it is refused (RFC 3339, UTC)
  used_at     TEXT,                  -- when a machine joined with it (RFC 3339, UTC); a second join with it is refused. NULL until then
  created_at  TEXT NOT NULL,         -- when it was made (RFC 3339, UTC)
  updated_at  TEXT NOT NULL          -- when the row's contents last changed: when it was used (RFC 3339, UTC)
);

-- Where things were made, by machine. SQLite can't add a NOT NULL column with a REFERENCES clause, and rebuilding
-- workspaces would point changes and runs at the renamed old table. So machine_id is nullable in the schema; the
-- backfill fills every row, and gad always sets it from here on.
ALTER TABLE workspaces ADD COLUMN machine_id TEXT REFERENCES machines(id);  -- the machine the checkout is on. host stays, as the hostname seen when it was first used. NULL never after this migration
ALTER TABLE changes    ADD COLUMN machine_id TEXT REFERENCES machines(id);  -- the machine it came from: on a server, the one its token names; a change outside a git repo has no workspace but has one. NULL for the store's own changes (a baseline) and for those recorded before machines with no host
ALTER TABLE runs       ADD COLUMN machine_id TEXT REFERENCES machines(id);  -- the machine the agent runs on, as in changes. NULL when recorded before machines outside a git repo
ALTER TABLE comments   ADD COLUMN machine_id TEXT REFERENCES machines(id);  -- the machine it was written on, as in changes; the page shows it beside host. NULL when not known

-- The backfill: one machine for each hostname recorded before this, so that no row loses where it came from. The
-- hostnames that one Mac had on different networks stay different machines (an assumption: merging two
-- machines rewrites history, and isn't built). Each takes its ID from the oldest row with that hostname, with the last
-- hex digit moved on by one, as 00009 and 00014 do: still a UUIDv7, sorting from when the machine was first seen.
CREATE TEMP TABLE seen (host TEXT NOT NULL, row_id TEXT NOT NULL, at TEXT NOT NULL);
INSERT INTO seen SELECT host, id, created_at FROM workspaces;
INSERT INTO seen SELECT host, id, created_at FROM changes WHERE host IS NOT NULL AND host <> '';
INSERT INTO seen SELECT host, id, created_at FROM comments WHERE host IS NOT NULL AND host <> '';

-- The slug as Go makes it, for the characters a hostname can have: letters, digits, "-" and ".".
CREATE TEMP TABLE found AS
SELECT host,
  substr(min(row_id), 1, 35) || substr('123456789abcdef0', instr('0123456789abcdef', substr(min(row_id), 36, 1)), 1) AS id,
  CASE WHEN lower(host) LIKE '%.local' THEN substr(host, 1, length(host) - 6) ELSE host END AS title,
  min(at) AS first_at, max(at) AS last_at
FROM seen GROUP BY host;

-- Two hostnames that differ only in case or punctuation get "-2", "-3"... in the order they were first seen. Such a slug
-- can be another hostname's own ("mini.local", "MINI.local" and "mini-2.local"): that one keeps it, and the numbered one
-- also takes the end of its machine ID ("mini-2-000000000004"), which no other slug here can have, since IDs are unique.
CREATE TEMP TABLE named AS
SELECT id, title, host, first_at, last_at, n,
  base || CASE WHEN n > 1 THEN '-' || n ELSE '' END AS slug
FROM (
  SELECT id, title, host, first_at, last_at,
    replace(replace(replace(lower(title), '.', '-'), '_', '-'), ' ', '-') AS base,
    row_number() OVER (PARTITION BY replace(replace(replace(lower(title), '.', '-'), '_', '-'), ' ', '-') ORDER BY id) AS n
  FROM found
);
UPDATE named SET slug = slug || '-' || substr(id, 25)
WHERE n > 1 AND EXISTS (SELECT 1 FROM named o WHERE o.slug = named.slug AND o.n = 1);

INSERT INTO machines (id, slug, title, host, token_hash, joined_at, last_seen_at, revoked_at, created_at, updated_at)
SELECT id, slug, title, host, NULL, NULL, last_at, NULL, first_at, first_at FROM named;

UPDATE workspaces SET machine_id = (SELECT m.id FROM machines m WHERE m.host = workspaces.host);
UPDATE changes    SET machine_id = (SELECT m.id FROM machines m WHERE m.host = changes.host) WHERE host IS NOT NULL;
UPDATE comments   SET machine_id = (SELECT m.id FROM machines m WHERE m.host = comments.host) WHERE host IS NOT NULL;
UPDATE runs       SET machine_id = (SELECT w.machine_id FROM workspaces w WHERE w.id = runs.workspace_id) WHERE workspace_id IS NOT NULL;

DROP TABLE named;
DROP TABLE found;
DROP TABLE seen;

-- One row for each place, now by machine: a new hostname on the same machine is the same workspace, and the same
-- hostname on two machines is two. As before, not a UNIQUE in the table, since that takes two NULL branches for
-- different ones. Every write looks its workspace up here.
DROP INDEX workspaces_place;
CREATE UNIQUE INDEX workspaces_place ON workspaces (repo, directory, machine_id, COALESCE(branch, ''));

-- Why: `gad changes list --machine` and a machine's last activity on the page read a machine's changes, newest first.
-- Without it, both scan every change ever made. changes gets one insert per command, so the extra write is small.
CREATE INDEX changes_machine_id ON changes (machine_id, id);

-- No index on runs.machine_id or comments.machine_id: nothing lists them by machine. What's in progress on a machine
-- comes from unfinished_runs, a handful of rows, joined to runs by id. The view itself isn't changed.

-- Comments have history, so their triggers name the new column (docs/guidelines/schema.md, Log tables). Task 1.5 also
-- adds machine_id to the comments queries in queries/changes.sql (StageAll and Restore); TestHistoryHasEveryColumn
-- names any it misses. These are 00014's triggers with machine_id after cwd.
DROP TRIGGER comments_history_insert;
DROP TRIGGER comments_history_update;
DROP TRIGGER comments_history_delete;

-- +goose StatementBegin
CREATE TRIGGER comments_history_insert AFTER INSERT ON comments WHEN NEW.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'blocker_id', NEW.blocker_id, 'request_id', NEW.request_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'machine_id', NEW.machine_id, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_update AFTER UPDATE ON comments
WHEN NEW.plan_id IS NOT NULL AND NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.blocker_id IS NEW.blocker_id AND OLD.request_id IS NEW.request_id AND OLD.parent_id IS NEW.parent_id AND OLD.kind IS NEW.kind AND OLD.verdict IS NEW.verdict AND OLD.body IS NEW.body AND OLD.actor IS NEW.actor AND OLD.agent IS NEW.agent AND OLD.session IS NEW.session AND OLD.host IS NEW.host AND OLD.repo IS NEW.repo AND OLD.cwd IS NEW.cwd AND OLD.machine_id IS NEW.machine_id AND OLD.started_at IS NEW.started_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'blocker_id', NEW.blocker_id, 'request_id', NEW.request_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'machine_id', NEW.machine_id, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_delete AFTER DELETE ON comments WHEN OLD.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'blocker_id', OLD.blocker_id, 'request_id', OLD.request_id, 'parent_id', OLD.parent_id, 'kind', OLD.kind, 'verdict', OLD.verdict, 'body', OLD.body, 'actor', OLD.actor, 'agent', OLD.agent, 'session', OLD.session, 'host', OLD.host, 'repo', OLD.repo, 'cwd', OLD.cwd, 'machine_id', OLD.machine_id, 'started_at', OLD.started_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- +goose Down

-- 00014's triggers again, without machine_id. History recorded since keeps a machine_id that Restore ignores.
DROP TRIGGER comments_history_insert;
DROP TRIGGER comments_history_update;
DROP TRIGGER comments_history_delete;

-- +goose StatementBegin
CREATE TRIGGER comments_history_insert AFTER INSERT ON comments WHEN NEW.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'blocker_id', NEW.blocker_id, 'request_id', NEW.request_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_update AFTER UPDATE ON comments
WHEN NEW.plan_id IS NOT NULL AND NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.blocker_id IS NEW.blocker_id AND OLD.request_id IS NEW.request_id AND OLD.parent_id IS NEW.parent_id AND OLD.kind IS NEW.kind AND OLD.verdict IS NEW.verdict AND OLD.body IS NEW.body AND OLD.actor IS NEW.actor AND OLD.agent IS NEW.agent AND OLD.session IS NEW.session AND OLD.host IS NEW.host AND OLD.repo IS NEW.repo AND OLD.cwd IS NEW.cwd AND OLD.started_at IS NEW.started_at AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'blocker_id', NEW.blocker_id, 'request_id', NEW.request_id, 'parent_id', NEW.parent_id, 'kind', NEW.kind, 'verdict', NEW.verdict, 'body', NEW.body, 'actor', NEW.actor, 'agent', NEW.agent, 'session', NEW.session, 'host', NEW.host, 'repo', NEW.repo, 'cwd', NEW.cwd, 'started_at', NEW.started_at, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_history_delete AFTER DELETE ON comments WHEN OLD.plan_id IS NOT NULL BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('comments', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'blocker_id', OLD.blocker_id, 'request_id', OLD.request_id, 'parent_id', OLD.parent_id, 'kind', OLD.kind, 'verdict', OLD.verdict, 'body', OLD.body, 'actor', OLD.actor, 'agent', OLD.agent, 'session', OLD.session, 'host', OLD.host, 'repo', OLD.repo, 'cwd', OLD.cwd, 'started_at', OLD.started_at, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- Two workspaces that differ only by machine (one hostname on two machines) can't both stay under the old index: down
-- refuses then, rather than lose one.
DROP INDEX changes_machine_id;
DROP INDEX workspaces_place;
CREATE UNIQUE INDEX workspaces_place ON workspaces (repo, directory, host, COALESCE(branch, ''));

ALTER TABLE comments   DROP COLUMN machine_id;
ALTER TABLE runs       DROP COLUMN machine_id;
ALTER TABLE changes    DROP COLUMN machine_id;
ALTER TABLE workspaces DROP COLUMN machine_id;
DROP TABLE machine_invites;
DROP TABLE machines;
