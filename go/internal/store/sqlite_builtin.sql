-- For sqlc only, never run: tables that SQLite has built in and sqlc doesn't know. Not a migration.
CREATE TABLE pragma_quick_check (quick_check TEXT NOT NULL);
