-- +goose Up

-- A plan that was stopped unfinished is archived, where it was shelved. plans.status is now active (being worked), completed (done) or archived (stopped unfinished; it keeps its open
-- tasks). The comment in 00001_schema.sql still has the old name.
--
-- The history is renamed too, although its rows never change otherwise: a plan rebuilt from it, or a change that's undone,
-- would bring back a status that gad doesn't know. The plans aren't edited, so updated_at stays, and no change is recorded.
UPDATE plans SET status = 'archived' WHERE status = 'shelved';

-- What the plans' trigger just copied. No earlier row can have the new name, and a write from outside gad stays.
DELETE FROM change_pending WHERE entity = 'plans' AND json_extract(row, '$.status') = 'archived';

UPDATE change_pending SET row = json_set(row, '$.status', 'archived')
WHERE entity = 'plans' AND json_extract(row, '$.status') = 'shelved';

UPDATE change_items SET row = json_set(row, '$.status', 'archived')
WHERE entity = 'plans' AND json_extract(row, '$.status') = 'shelved';

-- +goose Down

UPDATE plans SET status = 'shelved' WHERE status = 'archived';

DELETE FROM change_pending WHERE entity = 'plans' AND json_extract(row, '$.status') = 'shelved';

UPDATE change_pending SET row = json_set(row, '$.status', 'shelved')
WHERE entity = 'plans' AND json_extract(row, '$.status') = 'archived';

UPDATE change_items SET row = json_set(row, '$.status', 'shelved')
WHERE entity = 'plans' AND json_extract(row, '$.status') = 'archived';
