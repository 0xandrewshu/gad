-- +goose Up

-- Workspaces, and the commit of every change.
--
-- Exception to docs/guidelines/schema.md: a workspace has no title, since its slug is made from what it is.

-- Where gad was run: one branch, checked out in one directory of one machine. gad adds a row at the first write from
-- there, and never deletes one. When it was first used is created_at, and when it was last used is its newest change.
-- Whether the directory and the branch still exist isn't stored: gad looks when it's asked.
CREATE TABLE workspaces (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  slug        TEXT NOT NULL UNIQUE,  -- host, directory and branch joined by "_", lowercase, other characters than a-z, 0-9, _ and - as one "-" ("sams-macbook-pro-local_code-shop-search_feat-search"); "detached" for no branch. Made once, in Go. Ends in "-2", "-3"... when another workspace has it
  host        TEXT NOT NULL,         -- the machine's hostname, as in changes
  repo        TEXT NOT NULL,         -- the repo, as in plans.repo ("github.com/acme/shop"). Outside a git repo there's no workspace
  directory   TEXT NOT NULL,         -- the checkout's root, home directory written as ~, as in plans.worktree ("~/code/shop-search")
  branch      TEXT,                  -- the branch checked out ("feat/search"), during a rebase the one being rebased; NULL on a detached HEAD
  created_at  TEXT NOT NULL,         -- when gad first wrote from there (RFC 3339, UTC)
  updated_at  TEXT NOT NULL          -- when the row's contents last changed (RFC 3339, UTC)
);

-- One row for each place: two are the same only when all four match. Every write looks its workspace up here, and two
-- first writes at once can't make two. Not a UNIQUE in the table, since that takes two NULL branches for different ones.
CREATE UNIQUE INDEX workspaces_place ON workspaces (repo, directory, host, COALESCE(branch, ''));

-- Where each change was made, next to its session, host and cwd. Those two stay: changes recorded before this have
-- only them, and cwd can be a folder inside the checkout.
ALTER TABLE changes ADD COLUMN workspace_id TEXT REFERENCES workspaces(id);  -- where it was made; NULL outside a git repo or recorded before this column
ALTER TABLE changes ADD COLUMN commit_hash TEXT;                             -- the commit checked out then, in full, or the one named with `gad tasks finish --commit`; NULL as for workspace_id, and in a repo with no commits

-- Why: a workspace's last use and its changes are read by workspace_id, for `gad workspaces list` and the page. Without
-- it, both scan every change ever made. The id gives the newest one without a sort.
CREATE INDEX changes_workspace_id ON changes (workspace_id, id);

-- +goose Down

DROP INDEX changes_workspace_id;
ALTER TABLE changes DROP COLUMN commit_hash;
ALTER TABLE changes DROP COLUMN workspace_id;
DROP TABLE workspaces;
