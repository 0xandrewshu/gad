-- +goose Up

-- The folders a request opens to its agent, besides those of
-- delegation.read_dirs: it reads the git repos in each.

ALTER TABLE requests ADD COLUMN folders TEXT;  -- the folders the user opened to its agent, as a JSON array of absolute paths with the home directory written as ~ (["~/co"]); NULL when none

-- +goose Down

ALTER TABLE requests DROP COLUMN folders;
