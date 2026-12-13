-- +goose Up

-- Undo. An undo is an ordinary change, and can undo
-- several, so each undone change names it. A change is undone when this is set and the change it names isn't undone itself.
ALTER TABLE changes ADD COLUMN undone_by TEXT REFERENCES changes(id);  -- the change that undid this one, the newest if there were several; NULL if none did

-- Why: what an undo undid is read by this, for the history. Nearly every change has none, so those aren't in it.
CREATE INDEX changes_undone_by ON changes (undone_by) WHERE undone_by IS NOT NULL;

-- +goose Down

DROP INDEX changes_undone_by;
ALTER TABLE changes DROP COLUMN undone_by;
