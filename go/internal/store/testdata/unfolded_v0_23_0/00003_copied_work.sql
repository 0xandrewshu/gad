-- +goose Up

-- What was with the agents in the shared database when this one was copied from it (store.CopyFile): that database's
-- server and sessions have that work, so the ones here leave it alone. Empty in a database that isn't a copy. A row counts
-- only while what it names is as it was copied: once the user changes it or sends it again here, it's work of this
-- database. A log table: rows are written once, with the copy, and go with it. Not part of a plan, so it has no history.
CREATE TABLE copied_work (
  id              TEXT PRIMARY KEY,  -- UUIDv7
  entity          TEXT NOT NULL,     -- which table it's in: requests, comments (a message on a request) or blockers (no CHECK: see guideline)
  row_id          TEXT NOT NULL UNIQUE,  -- the id of the row it names. Not a foreign key, as in change_items. UNIQUE: it's marked once, and found by it
  row_updated_at  TEXT NOT NULL,     -- the row's updated_at when it was copied (RFC 3339, UTC)
  created_at      TEXT NOT NULL      -- when the copy was made (RFC 3339, UTC)
);

-- +goose Down
DROP TABLE copied_work;
