-- +goose Up

-- A plan's notes are artifacts now, not a section: what each plan's "## Additional Notes" held becomes one note
-- artifact, with its text kept in gad, and the section goes. One artifact a plan, not one a note: most of these notes
-- have no title. Its text is the section as it rendered, without its H2 (mdplan's content and join): the notes
-- without a title, then the titled ones under an H3, each in rank order, with list items joined by one newline.
-- It's tied to every task those notes named. History records the move as a change made outside gad, on the next write.
-- Its label is one more than the highest note-N the plan has had, as gad numbers them (ListArtifactSlugsEver).
-- A second "## Additional Notes" in a plan, kept whole as a section of its own, stays as it is.
--
-- IDs are UUIDv7, built here from the time and random bytes as plan.NewID builds them: the time in milliseconds,
-- version 7, the variant bits, then random.
-- Each note's text as it renders, and whether it's a list item (mdplan's listItemRe on its first line).
CREATE TEMP TABLE moved_blocks AS
SELECT a.plan_id, a.rank, a.id, a.titled, a.text,
  NOT a.titled AND (
    substr(a.item, 1, 1) IN ('-', '*', '+') AND (length(a.item) = 1 OR substr(a.item, 2, 1) = ' ')
    OR length(a.item) - length(ltrim(a.item, '0123456789')) BETWEEN 1 AND 9
      AND substr(ltrim(a.item, '0123456789'), 1, 1) IN ('.', ')')
      AND (length(ltrim(a.item, '0123456789')) = 1 OR substr(ltrim(a.item, '0123456789'), 2, 1) = ' ')
  ) AS list
FROM (
  SELECT n.plan_id, n.rank, n.id, n.titled, n.text,
    CASE WHEN substr(n.top, 1, 1) = ' ' THEN substr(n.top, 2) ELSE n.top END AS item
  FROM (
    SELECT notes.plan_id, notes.rank, notes.id, notes.title <> '' AS titled,
      CASE WHEN notes.title <> '' THEN '### ' || notes.title ||
        CASE WHEN trim(notes.body, char(10)) <> '' THEN char(10) || char(10) || trim(notes.body, char(10)) ELSE '' END
      ELSE trim(notes.body, char(10)) END AS text,
      substr(trim(notes.body, char(10)) || char(10), 1, instr(trim(notes.body, char(10)) || char(10), char(10)) - 1) AS top
    FROM notes WHERE notes.kind = 'additional'
  ) AS n WHERE n.text <> ''
) AS a;

-- In the order they render, each with the separator before it: none for the first, a newline between list items.
CREATE TEMP TABLE moved_pieces AS
SELECT b.plan_id, b.seq,
  CASE WHEN b.seq = 1 THEN '' WHEN b.list AND b.after_list THEN char(10) ELSE char(10) || char(10) END || b.text AS piece
FROM (
  SELECT moved_blocks.plan_id, moved_blocks.text, moved_blocks.list,
    row_number() OVER (PARTITION BY moved_blocks.plan_id ORDER BY moved_blocks.titled, moved_blocks.rank, moved_blocks.id) AS seq,
    coalesce(lag(moved_blocks.list) OVER (PARTITION BY moved_blocks.plan_id ORDER BY moved_blocks.titled, moved_blocks.rank, moved_blocks.id), 0) AS after_list
  FROM moved_blocks
) AS b;

-- Each plan's pieces joined in order, with the artifact's label and file.
CREATE TEMP TABLE moved_notes AS
WITH RECURSIVE joined (plan_id, seq, text) AS (
  SELECT moved_pieces.plan_id, moved_pieces.seq, moved_pieces.piece FROM moved_pieces WHERE moved_pieces.seq = 1
  UNION ALL
  SELECT moved_pieces.plan_id, moved_pieces.seq, joined.text || moved_pieces.piece
  FROM joined JOIN moved_pieces ON moved_pieces.plan_id = joined.plan_id AND moved_pieces.seq = joined.seq + 1
)
SELECT joined.plan_id, joined.text,
  printf('%012x', CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)) AS t,
  'note-' || (1 + coalesce((
    SELECT max(CAST(substr(used.slug, 6) AS INTEGER)) FROM (
      SELECT artifacts.slug FROM artifacts WHERE artifacts.plan_id = joined.plan_id
      UNION
      SELECT json_extract(change_items.row, '$.slug') FROM change_items
      WHERE change_items.plan_id = joined.plan_id AND change_items.entity = 'artifacts'
      UNION
      SELECT json_extract(change_pending.row, '$.slug') FROM change_pending
      WHERE change_pending.plan_id = joined.plan_id AND change_pending.entity = 'artifacts'
    ) AS used WHERE used.slug LIKE 'note-%'
  ), 0)) AS slug,
  'notes/' || plans.slug || '-notes-additional' ||
    CASE WHEN EXISTS (SELECT 1 FROM artifacts WHERE artifacts.plan_id = joined.plan_id
      AND artifacts.target = 'notes/' || plans.slug || '-notes-additional.md') THEN '-moved' ELSE '' END || '.md' AS target
FROM joined JOIN plans ON plans.id = joined.plan_id
WHERE joined.seq = (SELECT max(moved_pieces.seq) FROM moved_pieces WHERE moved_pieces.plan_id = joined.plan_id);

-- Each artifact's ID, made once so that its ties to tasks can name it.
ALTER TABLE moved_notes ADD COLUMN id TEXT;
UPDATE moved_notes SET id = substr(t, 1, 8) || '-' || substr(t, 9, 4) || '-7' || substr(lower(hex(randomblob(2))), 2, 3) || '-' ||
    substr('89ab', 1 + abs(random()) % 4, 1) || substr(lower(hex(randomblob(2))), 2, 3) || '-' || lower(hex(randomblob(6)));

INSERT INTO artifacts (id, plan_id, request_id, slug, title, kind, target, text, created_at, updated_at)
SELECT id, plan_id, NULL, slug, 'Additional Notes (moved from the plan)', 'note', target, text,
  strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM moved_notes;

INSERT INTO artifact_tasks (id, plan_id, artifact_id, task_id, created_at, updated_at)
SELECT substr(t, 1, 8) || '-' || substr(t, 9, 4) || '-7' || substr(lower(hex(randomblob(2))), 2, 3) || '-' ||
    substr('89ab', 1 + abs(random()) % 4, 1) || substr(lower(hex(randomblob(2))), 2, 3) || '-' || lower(hex(randomblob(6))),
  plan_id, artifact_id, task_id, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM (
  SELECT DISTINCT notes.plan_id, moved_notes.id AS artifact_id, notes.task_id, moved_notes.t
  FROM notes JOIN moved_notes ON moved_notes.plan_id = notes.plan_id
  WHERE notes.kind = 'additional' AND notes.task_id IS NOT NULL
);

DELETE FROM notes WHERE kind = 'additional';
DELETE FROM notes WHERE kind = 'section' AND lower(trim(title)) = 'additional notes' AND body = '';
DROP TABLE moved_notes;
DROP TABLE moved_pieces;
DROP TABLE moved_blocks;

-- +goose Down

-- Puts each moved artifact's text back as one Additional Notes entry of its plan, and deletes the artifact. The
-- entry's H3s split it into notes again at the plan's next save. A note is about one task at most, so the entry gets
-- the artifact's task when it has exactly one; ties to several tasks aren't put back (the backup gad makes before an
-- upgrade has them).
INSERT INTO notes (id, plan_id, task_id, slug, title, kind, body, rank, created_at, updated_at)
SELECT substr(t, 1, 8) || '-' || substr(t, 9, 4) || '-7' || substr(lower(hex(randomblob(2))), 2, 3) || '-' ||
    substr('89ab', 1 + abs(random()) % 4, 1) || substr(lower(hex(randomblob(2))), 2, 3) || '-' || lower(hex(randomblob(6))),
  plan_id, task_id, 'additional_1', '', 'additional', coalesce(text, ''), 'V',
  strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM (
  SELECT artifacts.plan_id, artifacts.text, printf('%012x', CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)) AS t,
    (SELECT min(artifact_tasks.task_id) FROM artifact_tasks WHERE artifact_tasks.artifact_id = artifacts.id
      HAVING count(*) = 1) AS task_id
  FROM artifacts
  WHERE plan_id IS NOT NULL AND kind = 'note' AND title = 'Additional Notes (moved from the plan)'
    AND target LIKE 'notes/%-notes-additional%.md'
);
DELETE FROM artifacts
WHERE plan_id IS NOT NULL AND kind = 'note' AND title = 'Additional Notes (moved from the plan)'
  AND target LIKE 'notes/%-notes-additional%.md';
