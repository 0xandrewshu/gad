-- +goose Up

-- The migration of the release after v0.23.0. Until that release, the rest of its changes are added to this file, not
-- to new ones, so that the release has one migration as v0.23.0 did: a prerelease that shipped an earlier form of it is
-- named by bin/release_cli.sh when the next one changes it (docs/release_migrations.md).

-- What this migration writes is recorded as one change of the store's own, a baseline, which can't be undone: it has
-- what the triggers add to change_pending during Up (see the end), so the next command isn't charged with it, and the
-- history goes on from the rows as Up leaves them. A database with no history yet records none: its first command
-- records every row as the baseline.
CREATE TEMP TABLE pending_before AS SELECT coalesce(max(seq), 0) AS seq FROM change_pending;

-- ---- Review times, in place of the "Is this plan ready to start?" question

ALTER TABLE plans ADD COLUMN last_human_review_at TEXT;  -- when the user last marked the plan reviewed (RFC 3339, UTC); NULL if never, or cleared. Shown only: nothing waits on it
ALTER TABLE plans ADD COLUMN last_ai_review_at TEXT;     -- when an AI review of the plan last finished (RFC 3339, UTC); NULL if never
ALTER TABLE plans ADD COLUMN last_ai_review_model TEXT;  -- the model of that review, as gad names it ("opus_5.5"); NULL if never

-- The question gad's plan skills filed, by its exact title: a question of the user's own that begins the same way is
-- theirs, and stays. One still open, or sent back, is dropped with an outcome that says where it went. A plan whose
-- question was answered Approve was reviewed then (below, once history records the review times).
-- One row per readiness question still open, which this migration drops; gone at the end of this part.
CREATE TEMP TABLE ready_dropped AS
SELECT id FROM blockers
WHERE kind = 'user_question' AND title = 'Is this plan ready to start?' AND resolved_at IS NULL AND plan_id IS NOT NULL;

UPDATE blockers SET status = 'dropped', step = NULL,
  outcome = 'Dropped: the plan''s page shows when you last reviewed it, in place of this question; nothing waits on a review.',
  resolved_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE id IN (SELECT id FROM ready_dropped);

-- A task those questions held, with no other open blocker, can start, as gad does on a resolve: blocked becomes
-- in_progress if the task has a Work Log entry, else todo.
UPDATE tasks SET status = CASE WHEN EXISTS (SELECT 1 FROM notes n WHERE n.task_id = tasks.id AND n.kind = 'log')
    THEN 'in_progress' ELSE 'todo' END,
  updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE status = 'blocked'
  AND id IN (SELECT w.task_id FROM blocker_waits w WHERE w.blocker_id IN (SELECT id FROM ready_dropped))
  AND NOT EXISTS (
    SELECT 1 FROM blocker_waits w JOIN blockers b ON b.id = w.blocker_id
    WHERE w.task_id = tasks.id AND b.resolved_at IS NULL
      AND NOT (b.kind = 'task' AND EXISTS (SELECT 1 FROM tasks t WHERE t.id = b.watched_task_id AND t.status IN ('completed', 'skipped')))
  );
DROP TABLE ready_dropped;

-- History records the review times with the rest of the plan's row.
DROP TRIGGER plans_history_insert;
DROP TRIGGER plans_history_update;
DROP TRIGGER plans_history_delete;

-- +goose StatementBegin
CREATE TRIGGER plans_history_insert AFTER INSERT ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'create',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'priority', NEW.priority, 'last_human_review_at', NEW.last_human_review_at, 'last_ai_review_at', NEW.last_ai_review_at, 'last_ai_review_model', NEW.last_ai_review_model, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_history_update AFTER UPDATE ON plans
WHEN NOT (OLD.id IS NEW.id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.objective IS NEW.objective AND OLD.status IS NEW.status AND OLD.repo IS NEW.repo AND OLD.branch IS NEW.branch AND OLD.worktree IS NEW.worktree AND OLD.created_at IS NEW.created_at AND OLD.inserted_at IS NEW.inserted_at AND OLD.tags IS NEW.tags AND OLD.priority IS NEW.priority AND OLD.last_human_review_at IS NEW.last_human_review_at AND OLD.last_ai_review_at IS NEW.last_ai_review_at AND OLD.last_ai_review_model IS NEW.last_ai_review_model)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'update',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'priority', NEW.priority, 'last_human_review_at', NEW.last_human_review_at, 'last_ai_review_at', NEW.last_ai_review_at, 'last_ai_review_model', NEW.last_ai_review_model, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_history_delete AFTER DELETE ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', OLD.id, OLD.id, 'delete',
    json_object('id', OLD.id, 'slug', OLD.slug, 'title', OLD.title, 'objective', OLD.objective, 'status', OLD.status, 'repo', OLD.repo, 'branch', OLD.branch, 'worktree', OLD.worktree, 'created_at', OLD.created_at, 'inserted_at', OLD.inserted_at, 'tags', OLD.tags, 'priority', OLD.priority, 'last_human_review_at', OLD.last_human_review_at, 'last_ai_review_at', OLD.last_ai_review_at, 'last_ai_review_model', OLD.last_ai_review_model, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

-- The review times, set after the triggers above so that history records them with the plan's row: a plan whose
-- readiness question was answered Approve was reviewed when it was answered. Plans without one stay NULL: nobody
-- recorded a review of them.
UPDATE plans SET last_human_review_at = (
  SELECT max(b.resolved_at) FROM blockers b
  WHERE b.plan_id = plans.id AND b.kind = 'user_question' AND b.title = 'Is this plan ready to start?'
    AND b.outcome LIKE 'Approve%' AND b.resolved_at IS NOT NULL
)
WHERE EXISTS (
  SELECT 1 FROM blockers b
  WHERE b.plan_id = plans.id AND b.kind = 'user_question' AND b.title = 'Is this plan ready to start?'
    AND b.outcome LIKE 'Approve%' AND b.resolved_at IS NOT NULL
);

-- ---- Sections: Project Background and Agent Instructions as text, the Work Log as a table, the rest in a note

-- The notes table goes. A plan keeps two text sections, as columns: Project Background and Agent
-- Instructions. The Work Log becomes a table of its own, one row per entry. To-dos are already
-- tasks of kind todo, and a task's details are already its fields. gad writes the rest of a rendered plan itself:
-- its header items from created_at and links, the Task Update Workflow, and the intros of the Task Breakdown, the
-- Work Log and the Future to-dos.
--
-- Where the other text goes. Real text of the sections that go (the header's other lines, text above the Task List,
-- the Task Breakdown's entries about a phase or the whole plan, text in the Future to-dos, the plan's own sections,
-- and a plan's own copy of the Task Update Workflow, which gad stopped showing when it began writing its own) moves to
-- one note artifact per plan, under the headings it had, in the plan's order. Nothing is lost. Dropped: what gad
-- wrote itself (the intros of the Work Log, the Task Breakdown and the Future to-dos, the empty headings of the
-- standard sections, the header items it makes, and the error text an old `gad convert` left as a section).
--
-- History records each changed section alone, as entity plan_sections (row_id "<plan id>/<column>"), and the plan's
-- row without its text; a Work Log entry is one row. Old history keeps entity 'notes': nothing rewrites
-- change_items. The move is recorded (see the top): every note deleted, every section and entry created, so a plan
-- rebuilt as of a later change has them. Undoing a change from before this release that touched notes is refused by
-- the Go code, saying the plan's sections changed shape in this release.

ALTER TABLE plans ADD COLUMN background TEXT;    -- the Project Background section, as markdown without its heading; NULL if none
ALTER TABLE plans ADD COLUMN instructions TEXT;  -- the plan's Agent Instructions, as markdown without its heading; NULL if none. Only the user's words change it (--user-asked)

-- The Work Log: entries are only ever added, so each is a row and history records that entry alone.
CREATE TABLE work_log (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan it belongs to; goes with the plan
  task_id     TEXT REFERENCES tasks(id) ON DELETE SET NULL,          -- the task it's about; NULL for an entry about the plan. Kept when the task goes
  slug        TEXT NOT NULL,         -- derived by gad at every save: "log_task_1.2", "log_task_1.2_2", "log_3"
  title       TEXT NOT NULL,         -- the entry's heading without its #s ("Task 1.2"); "" for none
  body        TEXT NOT NULL,         -- the entry's markdown, without its heading
  rank        TEXT NOT NULL,         -- its place in the plan's Work Log (fractional index, sorts as text)
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- One entry per slug within a plan. Its index (plan_id first) also serves listing a plan's Work Log and the cascade
  -- from plans.
  UNIQUE (plan_id, slug)
);

-- Why: deleting a task sets work_log.task_id to NULL, and SQLite finds those rows by scanning it; a re-import can
-- delete many tasks. It also serves a task's own entries (gad tasks start shows them). The cost is one small index.
CREATE INDEX work_log_task_id ON work_log (task_id, rank);

-- History: the plan's row leaves its text out, and each section that changed is an item of its own. The triggers go
-- in before the text moves, so that the move is recorded (see the end).
DROP TRIGGER plans_history_insert;
DROP TRIGGER plans_history_update;
DROP TRIGGER plans_history_delete;

-- +goose StatementBegin
CREATE TRIGGER plans_history_insert AFTER INSERT ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'create',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'priority', NEW.priority, 'last_human_review_at', NEW.last_human_review_at, 'last_ai_review_at', NEW.last_ai_review_at, 'last_ai_review_model', NEW.last_ai_review_model, 'updated_at', NEW.updated_at));
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  SELECT 'plan_sections', NEW.id, NEW.id || '/' || s.field, 'create', json_object('plan_id', NEW.id, 'field', s.field, 'body', s.body)
  FROM (SELECT 'background' AS field, NEW.background AS body UNION ALL SELECT 'instructions', NEW.instructions) AS s
  WHERE s.body IS NOT NULL;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_history_update AFTER UPDATE ON plans
WHEN NOT (OLD.id IS NEW.id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.objective IS NEW.objective AND OLD.status IS NEW.status AND OLD.repo IS NEW.repo AND OLD.branch IS NEW.branch AND OLD.worktree IS NEW.worktree AND OLD.created_at IS NEW.created_at AND OLD.inserted_at IS NEW.inserted_at AND OLD.tags IS NEW.tags AND OLD.priority IS NEW.priority AND OLD.last_human_review_at IS NEW.last_human_review_at AND OLD.last_ai_review_at IS NEW.last_ai_review_at AND OLD.last_ai_review_model IS NEW.last_ai_review_model)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'update',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'priority', NEW.priority, 'last_human_review_at', NEW.last_human_review_at, 'last_ai_review_at', NEW.last_ai_review_at, 'last_ai_review_model', NEW.last_ai_review_model, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- Each section that changed, alone. A section set to NULL is recorded as an update to null.
-- +goose StatementBegin
CREATE TRIGGER plans_sections_history_update AFTER UPDATE ON plans
WHEN NOT (OLD.background IS NEW.background AND OLD.instructions IS NEW.instructions)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  SELECT 'plan_sections', NEW.id, NEW.id || '/' || s.field, 'update', json_object('plan_id', NEW.id, 'field', s.field, 'body', s.body)
  FROM (SELECT 'background' AS field, NEW.background AS body, OLD.background AS old
        UNION ALL SELECT 'instructions', NEW.instructions, OLD.instructions) AS s
  WHERE s.body IS NOT s.old;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_history_delete AFTER DELETE ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', OLD.id, OLD.id, 'delete',
    json_object('id', OLD.id, 'slug', OLD.slug, 'title', OLD.title, 'objective', OLD.objective, 'status', OLD.status, 'repo', OLD.repo, 'branch', OLD.branch, 'worktree', OLD.worktree, 'created_at', OLD.created_at, 'inserted_at', OLD.inserted_at, 'tags', OLD.tags, 'priority', OLD.priority, 'last_human_review_at', OLD.last_human_review_at, 'last_ai_review_at', OLD.last_ai_review_at, 'last_ai_review_model', OLD.last_ai_review_model, 'updated_at', OLD.updated_at));
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  SELECT 'plan_sections', OLD.id, OLD.id || '/' || s.field, 'delete', json_object('plan_id', OLD.id, 'field', s.field, 'body', s.body)
  FROM (SELECT 'background' AS field, OLD.background AS body UNION ALL SELECT 'instructions', OLD.instructions) AS s
  WHERE s.body IS NOT NULL;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER work_log_history_insert AFTER INSERT ON work_log BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('work_log', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'slug', NEW.slug, 'title', NEW.title, 'body', NEW.body, 'rank', NEW.rank, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER work_log_history_update AFTER UPDATE ON work_log
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.body IS NEW.body AND OLD.rank IS NEW.rank AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('work_log', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'slug', NEW.slug, 'title', NEW.title, 'body', NEW.body, 'rank', NEW.rank, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER work_log_history_delete AFTER DELETE ON work_log BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('work_log', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'slug', OLD.slug, 'title', OLD.title, 'body', OLD.body, 'rank', OLD.rank, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd


-- Each Work Log note becomes an entry, with its ID, slug, place and times, but gad's intro ("Task-keyed log. Append
-- an entry...").
INSERT INTO work_log (id, plan_id, task_id, slug, title, body, rank, created_at, updated_at)
SELECT id, plan_id, task_id, slug, title, body, rank, created_at, updated_at FROM notes
WHERE kind = 'log'
  AND NOT (task_id IS NULL AND title = '' AND trim(body, char(10) || ' ') = 'Task-keyed log. Append an entry each time a task''s status changes.');

-- A plan's created_at from its header, where it has none and the header says a bare date.
UPDATE plans SET created_at = (
  SELECT trim(substr(line, 15)) FROM (
    SELECT substr(n.body, instr(n.body, '- **Created**:'), instr(substr(n.body, instr(n.body, '- **Created**:')) || char(10), char(10)) - 1) AS line
    FROM notes n WHERE n.plan_id = plans.id AND n.kind = 'header' AND instr(n.body, '- **Created**:') > 0
  ) WHERE trim(substr(line, 15)) GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'
)
WHERE created_at IS NULL
  AND EXISTS (SELECT 1 FROM notes n WHERE n.plan_id = plans.id AND n.kind = 'header' AND instr(n.body, '- **Created**:') > 0);

-- The header's lines but the items gad makes: Created when it's the plan's date alone, and Origin and Related Plans
-- when empty. The rest, such as an Inspiration list or "Created: 2026-01-05 (part 2 also 2026-01-07)", goes to the
-- note.
CREATE TEMP TABLE header_lines AS
WITH RECURSIVE split (plan_id, rank, n, line, rest) AS (
  SELECT notes.plan_id, notes.rank, 0, '', replace(notes.body, char(13), '') || char(10) FROM notes WHERE notes.kind = 'header'
  UNION ALL
  SELECT plan_id, rank, n + 1, substr(rest, 1, instr(rest, char(10)) - 1), substr(rest, instr(rest, char(10)) + 1)
  FROM split WHERE rest <> ''
)
SELECT split.plan_id, split.rank, split.n, split.line FROM split JOIN plans ON plans.id = split.plan_id
WHERE split.n > 0
  AND rtrim(split.line) NOT IN ('- **Origin**:', '- **Related Plans**:')
  AND NOT (substr(split.line, 1, 14) = '- **Created**:' AND trim(substr(split.line, 15)) IS plans.created_at);

-- Every note that moves, with where it goes: dest is a column (background, instructions), a task's design, or the
-- note (dest 'note', under heading sec, "" for the header's lines). A Task Breakdown entry on a task names its task
-- and isn't kept; its text, which only notes from before the task fields have, becomes the task's design. A section
-- note with a standard section's title is only that section's heading (all are empty) and is left out; one with
-- another title is a section of the plan's own, whole, under its title.
CREATE TEMP TABLE moved_blocks AS
SELECT m.owner, m.dest, m.sec, m.ord, m.rank, m.id, m.text,
  NOT m.titled AND (
    substr(m.item, 1, 1) IN ('-', '*', '+') AND (length(m.item) = 1 OR substr(m.item, 2, 1) = ' ')
    OR length(m.item) - length(ltrim(m.item, '0123456789')) BETWEEN 1 AND 9
      AND substr(ltrim(m.item, '0123456789'), 1, 1) IN ('.', ')')
      AND (length(ltrim(m.item, '0123456789')) = 1 OR substr(ltrim(m.item, '0123456789'), 2, 1) = ' ')
  ) AS list
FROM (
  SELECT n.owner, n.dest, n.sec, n.ord, n.rank, n.id, n.titled, n.text,
    CASE WHEN substr(n.top, 1, 1) = ' ' THEN substr(n.top, 2) ELSE n.top END AS item
  FROM (
    SELECT f.owner, f.dest, f.sec, f.ord, f.rank, f.id,
      f.title <> '' AND f.dest <> 'task_design' AS titled,
      CASE
        WHEN f.title <> '' AND f.dest <> 'task_design' THEN '### ' || f.title ||
          CASE WHEN trim(f.body, char(10)) <> '' THEN char(10) || char(10) || trim(f.body, char(10)) ELSE '' END
        ELSE trim(f.body, char(10))
      END AS text,
      substr(trim(f.body, char(10)) || char(10), 1, instr(trim(f.body, char(10)) || char(10), char(10)) - 1) AS top
    FROM (
      SELECT notes.id, notes.rank, notes.title,
        -- The Future to-dos' text without gad's intro, however its lines were wrapped.
        CASE WHEN notes.kind = 'todos'
            AND replace(substr(notes.body, 1, 110), char(10), ' ') = 'When the user tells you to save a task for later (not in scope of this plan), add it here as a checklist item.'
          THEN substr(notes.body, 111) ELSE notes.body END AS body,
        CASE WHEN notes.task_id IS NOT NULL AND notes.kind = 'breakdown' THEN notes.task_id ELSE notes.plan_id END AS owner,
        CASE
          WHEN notes.kind IN ('background', 'instructions') THEN notes.kind
          WHEN notes.kind = 'breakdown' AND notes.task_id IS NOT NULL THEN 'task_design'
          WHEN notes.kind = 'breakdown' AND notes.title = '' AND (trim(notes.body, char(10) || ' ') IN (
              'Implementation design doc, one entry per task (or per phase). For each, capture:',
              '- **Design**: the approach taken, with decisions and tradeoffs.',
              '- **Relevant files**: paths an implementer will touch or read.',
              '- **Verification**: how to confirm the task is done (a test, CLI command, or browser check).')
            OR trim(notes.body, char(10) || ' ') LIKE '- **Unknowns / risks**: risks, and assumptions made. A question for the user isn''t written here:%')
            THEN NULL
          WHEN notes.kind IN ('breakdown', 'todos', 'workflow', 'task_list', 'task_list_intro') THEN 'note'
          WHEN notes.kind = 'section' AND notes.title IN ('Work Log', 'Task List', 'Task Breakdown', 'Future to-dos',
            'Project Background', 'Task Update Workflow', 'Agent Instructions', 'Additional Notes', 'Blockers', 'Links',
            'Artifacts') AND trim(notes.body, char(10) || ' ') = '' THEN NULL
          -- The error an old gad convert printed, stored as a section when its output was imported.
          WHEN notes.kind = 'section' AND notes.title = 'Blockers" and "## Links" appendices; nothing was converted.'
            AND notes.body LIKE 'Add them at the end of the plan, then run convert again.%' THEN NULL
          WHEN notes.kind = 'section' THEN 'note'
        END AS dest,
        CASE notes.kind
          WHEN 'breakdown' THEN 'Task Breakdown' WHEN 'todos' THEN 'Future to-dos' WHEN 'workflow' THEN 'Task Update Workflow'
          WHEN 'task_list' THEN 'Task List' WHEN 'task_list_intro' THEN 'Task List'
          WHEN 'section' THEN notes.id  -- a section of the plan's own is a heading of its own, even if another has its title
        END AS sec,
        CASE WHEN notes.kind = 'task_list' THEN 1 ELSE 0 END AS ord
      FROM notes
    ) AS f WHERE f.dest IS NOT NULL
  ) AS n WHERE n.text <> '' OR n.dest = 'note' AND n.sec = n.id
) AS m;

-- A section of the plan's own keeps its heading in the note, and its body is the text under it.
UPDATE moved_blocks SET text = trim((SELECT notes.body FROM notes WHERE notes.id = moved_blocks.id), char(10)), list = 0
WHERE dest = 'note' AND sec = id;

-- A task's Task Breakdown heading is now its number and title. One worded otherwise ("Task 1.2 - Short name", "Tasks
-- 1.1-1.3 - Clean up") keeps its words in the note, under Task Breakdown, where the plan had it.
INSERT INTO moved_blocks (owner, dest, sec, ord, rank, id, text, list)
SELECT notes.plan_id, 'note', 'Task Breakdown', 0, notes.rank, notes.id, '### ' || notes.title, 0
FROM notes JOIN tasks ON tasks.id = notes.task_id
WHERE notes.kind = 'breakdown' AND notes.title <> ''
  AND notes.title <> 'Task ' || tasks.slug || ' ' || char(8212) || ' ' || tasks.title;

-- In order, each with the separator before it: none for the first, a newline between list items, else a blank line.
CREATE TEMP TABLE moved_pieces AS
SELECT b.owner, b.dest, b.sec, b.seq,
  CASE WHEN b.seq = 1 THEN '' WHEN b.list AND b.after_list THEN char(10) ELSE char(10) || char(10) END || b.text AS piece
FROM (
  SELECT moved_blocks.owner, moved_blocks.dest, moved_blocks.sec, moved_blocks.text, moved_blocks.list,
    row_number() OVER (PARTITION BY moved_blocks.owner, moved_blocks.dest, moved_blocks.sec ORDER BY moved_blocks.ord, moved_blocks.rank, moved_blocks.id) AS seq,
    coalesce(lag(moved_blocks.list) OVER (PARTITION BY moved_blocks.owner, moved_blocks.dest, moved_blocks.sec ORDER BY moved_blocks.ord, moved_blocks.rank, moved_blocks.id), 0) AS after_list
  FROM moved_blocks
) AS b;
-- For moved_text's recursive join, which finds each piece's next one by owner, dest, sec and seq.
CREATE INDEX temp.moved_pieces_key ON moved_pieces (owner, dest, sec, seq);

-- Each one's pieces joined in order (sec is NULL but for the note).
CREATE TEMP TABLE moved_text AS
WITH RECURSIVE joined (owner, dest, sec, seq, text) AS (
  SELECT moved_pieces.owner, moved_pieces.dest, moved_pieces.sec, moved_pieces.seq, moved_pieces.piece FROM moved_pieces WHERE moved_pieces.seq = 1
  UNION ALL
  SELECT moved_pieces.owner, moved_pieces.dest, moved_pieces.sec, moved_pieces.seq, joined.text || moved_pieces.piece
  FROM joined JOIN moved_pieces ON moved_pieces.owner = joined.owner AND moved_pieces.dest = joined.dest
    AND moved_pieces.sec IS joined.sec AND moved_pieces.seq = joined.seq + 1
)
SELECT joined.owner, joined.dest, joined.sec, joined.text FROM joined
WHERE NOT EXISTS (SELECT 1 FROM moved_pieces WHERE moved_pieces.owner = joined.owner AND moved_pieces.dest = joined.dest
  AND moved_pieces.sec IS joined.sec AND moved_pieces.seq = joined.seq + 1);
-- For the writes below, which look up a destination's text; UNIQUE: one text per owner, destination and section.
CREATE UNIQUE INDEX temp.moved_text_key ON moved_text (owner, dest, sec);

UPDATE plans SET
  background   = (SELECT text FROM moved_text WHERE owner = plans.id AND dest = 'background'),
  instructions = (SELECT text FROM moved_text WHERE owner = plans.id AND dest = 'instructions')
WHERE id IN (SELECT owner FROM moved_text WHERE dest IN ('background', 'instructions'));

UPDATE tasks SET design = (SELECT text FROM moved_text WHERE owner = tasks.id AND dest = 'task_design')
WHERE design IS NULL AND id IN (SELECT owner FROM moved_text WHERE dest = 'task_design');

-- The note: the header's lines first, then each heading where the plan had it (its section note's rank; a heading
-- the plan didn't have goes last, in the order of the list below), each as "## <heading>" and its text.
CREATE TEMP TABLE header_pieces AS
SELECT header_lines.plan_id, header_lines.line,
  row_number() OVER (PARTITION BY header_lines.plan_id ORDER BY header_lines.rank, header_lines.n) AS seq
FROM header_lines;
-- For header_text's recursive join, which finds each line's next one by plan_id and seq.
CREATE INDEX temp.header_pieces_key ON header_pieces (plan_id, seq);

-- One row per plan with header lines to keep: those lines, joined in order.
CREATE TEMP TABLE header_text AS
WITH RECURSIVE joined (plan_id, seq, text) AS (
  SELECT header_pieces.plan_id, header_pieces.seq, header_pieces.line FROM header_pieces WHERE header_pieces.seq = 1
  UNION ALL
  SELECT header_pieces.plan_id, header_pieces.seq, joined.text || char(10) || header_pieces.line
  FROM joined JOIN header_pieces ON header_pieces.plan_id = joined.plan_id AND header_pieces.seq = joined.seq + 1
)
SELECT joined.plan_id, joined.text FROM joined
WHERE NOT EXISTS (SELECT 1 FROM header_pieces WHERE header_pieces.plan_id = joined.plan_id AND header_pieces.seq = joined.seq + 1);

-- One row per part of a plan's note: the header's lines (heading ''), then each section with its place and heading.
CREATE TEMP TABLE note_sections AS
SELECT header_text.plan_id, '' AS place, '' AS heading, nullif(trim(header_text.text, char(10)), '') AS text
FROM header_text
UNION ALL
SELECT t.owner, coalesce(
    CASE WHEN t.sec IN (SELECT id FROM notes) THEN (SELECT rank FROM notes WHERE id = t.sec) END,
    (SELECT min(rank) FROM notes s WHERE s.plan_id = t.owner AND s.kind = 'section' AND s.title = t.sec),
    '~' || CASE t.sec WHEN 'Task Update Workflow' THEN 1 WHEN 'Task List' THEN 2 WHEN 'Task Breakdown' THEN 3 ELSE 4 END),
  CASE WHEN t.sec IN (SELECT id FROM notes) THEN (SELECT title FROM notes WHERE id = t.sec) ELSE t.sec END,
  t.text
FROM moved_text t WHERE t.dest = 'note';
DELETE FROM note_sections WHERE text IS NULL AND heading = '';

-- One row per part of a plan's note, numbered in the note's order (seq), as the text it becomes.
CREATE TEMP TABLE note_pieces AS
SELECT note_sections.plan_id,
  row_number() OVER (PARTITION BY note_sections.plan_id ORDER BY note_sections.place, note_sections.heading) AS seq,
  CASE WHEN note_sections.heading = '' THEN note_sections.text
    ELSE '## ' || note_sections.heading || coalesce(char(10) || char(10) || nullif(note_sections.text, ''), '') END AS piece
FROM note_sections;
-- For note_text's recursive join, which finds each piece's next one by plan_id and seq.
CREATE INDEX temp.note_pieces_key ON note_pieces (plan_id, seq);

-- One row per plan with a note: its parts joined into the note's text.
CREATE TEMP TABLE note_text AS
WITH RECURSIVE joined (plan_id, seq, text) AS (
  SELECT note_pieces.plan_id, note_pieces.seq, note_pieces.piece FROM note_pieces WHERE note_pieces.seq = 1
  UNION ALL
  SELECT note_pieces.plan_id, note_pieces.seq, joined.text || char(10) || char(10) || note_pieces.piece
  FROM joined JOIN note_pieces ON note_pieces.plan_id = joined.plan_id AND note_pieces.seq = joined.seq + 1
)
SELECT joined.plan_id, joined.text FROM joined
WHERE NOT EXISTS (SELECT 1 FROM note_pieces WHERE note_pieces.plan_id = joined.plan_id AND note_pieces.seq = joined.seq + 1);

-- One row per note artifact this migration makes: its plan, its text, and the ID and slug it gets.
CREATE TEMP TABLE moved_notes AS
SELECT note.plan_id, note.text,
  printf('%012x', CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)) AS t,
  'note-' || (1 + coalesce((
    SELECT max(CAST(substr(used.slug, 6) AS INTEGER)) FROM (
      SELECT artifacts.slug FROM artifacts WHERE artifacts.plan_id = note.plan_id
      UNION
      SELECT json_extract(change_items.row, '$.slug') FROM change_items
      WHERE change_items.plan_id = note.plan_id AND change_items.entity = 'artifacts'
      UNION
      SELECT json_extract(change_pending.row, '$.slug') FROM change_pending
      WHERE change_pending.plan_id = note.plan_id AND change_pending.entity = 'artifacts'
    ) AS used WHERE used.slug LIKE 'note-%'
  ), 0)) AS slug,
  'notes/' || plans.slug || '-sections' ||
    CASE WHEN EXISTS (SELECT 1 FROM artifacts WHERE artifacts.plan_id = note.plan_id
      AND artifacts.target = 'notes/' || plans.slug || '-sections.md') THEN '-moved' ELSE '' END || '.md' AS target
FROM note_text AS note JOIN plans ON plans.id = note.plan_id;

INSERT INTO artifacts (id, plan_id, request_id, slug, title, kind, target, text, created_at, updated_at)
SELECT substr(t, 1, 8) || '-' || substr(t, 9, 4) || '-7' || substr(lower(hex(randomblob(2))), 2, 3) || '-' ||
    substr('89ab', 1 + abs(random()) % 4, 1) || substr(lower(hex(randomblob(2))), 2, 3) || '-' || lower(hex(randomblob(6))),
  plan_id, NULL, slug, 'Sections moved from the plan', 'note', target, text,
  strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM moved_notes;

DROP TABLE moved_notes;
DROP TABLE note_text;
DROP TABLE note_pieces;
DROP TABLE note_sections;
DROP TABLE header_text;
DROP TABLE header_pieces;
DROP TABLE moved_text;
DROP TABLE moved_pieces;
DROP TABLE moved_blocks;
DROP TABLE header_lines;

DELETE FROM notes;
DROP TRIGGER notes_history_insert;
DROP TRIGGER notes_history_update;
DROP TRIGGER notes_history_delete;
DROP INDEX notes_task_id;
DROP TABLE notes;

-- ---- Listeners for every repo

-- A table can't drop NOT NULL in place, so it's rebuilt. A heartbeat table: no history, no triggers. One row per
-- session waiting with gad inbox wait: which session, where, for which repo, and when it last said it was waiting.
CREATE TABLE listeners_new (
  id           TEXT PRIMARY KEY,  -- UUIDv7
  machine_id   TEXT REFERENCES machines(id),  -- the machine it runs on; NULL when gad doesn't know it
  slug         TEXT NOT NULL UNIQUE,  -- the session ID that waits (a Claude Code session ID, or what GAD_SESSION says); UNIQUE: one row per session, found by it
  title        TEXT NOT NULL,         -- what the page shows: the folder it waits in, home directory written as ~ ("~/code/shop")
  repo         TEXT,                  -- the repo it waits for, as in plans.repo; NULL: it waits for every repo, and for plans and requests with none (gad inbox wait --scope global)
  directory    TEXT,                  -- the checkout it runs in, home directory written as ~; NULL when not known
  agent        TEXT,                  -- the coding agent ("claude-code"), as in changes.agent; NULL when not known
  seen_at      TEXT NOT NULL,         -- when the wait last said it was waiting (RFC 3339, UTC); fresh for 45 seconds
  created_at   TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at   TEXT NOT NULL          -- when the row's contents last changed, which excludes seen_at (RFC 3339, UTC)
);
INSERT INTO listeners_new SELECT id, machine_id, slug, title, repo, directory, agent, seen_at, created_at, updated_at FROM listeners;
DROP INDEX listeners_repo_seen;
DROP TABLE listeners;
ALTER TABLE listeners_new RENAME TO listeners;

-- The page asks, for a repo, which listeners were seen lately (its own and the NULL ones); it also serves deleting the old ones.
CREATE INDEX listeners_repo_seen ON listeners (repo, seen_at);

-- ---- End: the history the triggers wrote during Up, as one baseline change (see the top). Several writes to one row
-- are one item, its last state, as gad records them: a create if Up added the row, else an update or a delete. Item
-- IDs are UUIDv7 of the change's time, ordered by write.
CREATE TEMP TABLE up_change AS
SELECT printf('%012x', CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)) AS id,
  strftime('%Y-%m-%dT%H:%M:%fZ', 'now') AS made_at
WHERE EXISTS (SELECT 1 FROM changes) AND EXISTS (SELECT 1 FROM change_pending WHERE seq > (SELECT seq FROM pending_before));
UPDATE up_change SET id = substr(id, 1, 8) || '-' || substr(id, 9, 4) || '-7' || substr(lower(hex(randomblob(2))), 2, 3) || '-' ||
  substr('89ab', 1 + abs(random()) % 4, 1) || substr(lower(hex(randomblob(2))), 2, 3) || '-' || lower(hex(randomblob(6)));

INSERT INTO changes (id, actor, command, created_at) SELECT up_change.id, 'gad', 'baseline', up_change.made_at FROM up_change;

INSERT INTO change_items (id, change_id, plan_id, entity, row_id, op, row, created_at)
SELECT substr(c.id, 1, 19) || '8000-' || printf('%012x', l.seq), c.id, l.plan_id, l.entity, l.row_id,
  CASE WHEN f.op = 'create' THEN 'create' WHEN f.op = 'delete' AND l.op = 'create' THEN 'update' ELSE l.op END,
  l.row, c.made_at
FROM (
  SELECT change_pending.entity, change_pending.row_id, min(change_pending.seq) AS first_seq, max(change_pending.seq) AS last_seq
  FROM change_pending WHERE change_pending.seq > (SELECT pending_before.seq FROM pending_before)
  GROUP BY change_pending.entity, change_pending.row_id
) AS g
JOIN change_pending AS f ON f.seq = g.first_seq
JOIN change_pending AS l ON l.seq = g.last_seq
CROSS JOIN up_change AS c
WHERE NOT (f.op = 'create' AND l.op = 'delete');

DROP TABLE up_change;
DELETE FROM change_pending WHERE seq > (SELECT seq FROM pending_before);
DROP TABLE pending_before;

-- +goose Down

-- ---- Undo: listeners for every repo

-- One row per session waiting with gad inbox wait, as before this migration, when each waited for one repo.
CREATE TABLE listeners_old (
  id           TEXT PRIMARY KEY,  -- UUIDv7
  machine_id   TEXT REFERENCES machines(id),  -- the machine it runs on; NULL when gad doesn't know it
  slug         TEXT NOT NULL UNIQUE,  -- the session ID that waits (a Claude Code session ID, or what GAD_SESSION says); UNIQUE: one row per session, found by it
  title        TEXT NOT NULL,         -- what the page shows: the folder it waits in, home directory written as ~ ("~/code/shop")
  repo         TEXT NOT NULL,         -- the repo it waits for, as in plans.repo
  directory    TEXT,                  -- the checkout it runs in, home directory written as ~; NULL when not known
  agent        TEXT,                  -- the coding agent ("claude-code"), as in changes.agent; NULL when not known
  seen_at      TEXT NOT NULL,         -- when the wait last said it was waiting (RFC 3339, UTC); fresh for 45 seconds
  created_at   TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at   TEXT NOT NULL          -- when the row's contents last changed, which excludes seen_at (RFC 3339, UTC)
);
-- A listener for every repo has no place here; its session's next wait makes a row again.
INSERT INTO listeners_old SELECT id, machine_id, slug, title, repo, directory, agent, seen_at, created_at, updated_at FROM listeners WHERE repo IS NOT NULL;
DROP INDEX listeners_repo_seen;
DROP TABLE listeners;
ALTER TABLE listeners_old RENAME TO listeners;
-- The page asks, for a repo, which listeners were seen lately; it also serves deleting the old ones.
CREATE INDEX listeners_repo_seen ON listeners (repo, seen_at);

-- ---- Undo: sections

-- One row per note of a plan, as before this migration: a section's text, a Work Log entry, or a Task Breakdown entry.
CREATE TABLE notes (
  id          TEXT PRIMARY KEY,      -- UUIDv7
  plan_id     TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,  -- the plan it belongs to; goes with the plan
  task_id     TEXT REFERENCES tasks(id) ON DELETE SET NULL,          -- the task it's about (a Breakdown entry, a Work Log entry); NULL if none. Kept when the task goes
  slug        TEXT NOT NULL,         -- derived by gad at every save from what the note is: "log_task_1.2", "background_1"
  title       TEXT NOT NULL,         -- the heading the note starts with, without its #s (H2 for a section, H3 otherwise); "" for a note with no heading
  kind        TEXT NOT NULL,         -- which section it renders in: section, header, workflow, task_list, background, breakdown, log, additional, todos (no CHECK: see guideline)
  body        TEXT NOT NULL,         -- the note's markdown, without its heading; "" when it has none
  rank        TEXT NOT NULL,         -- its place among the plan's notes of the same kind (fractional index, sorts as text)
  created_at  TEXT NOT NULL,         -- when the row was inserted (RFC 3339, UTC)
  updated_at  TEXT NOT NULL,         -- when the row's contents last changed (RFC 3339, UTC)
  -- One note per slug within a plan. Its index (plan_id first) also serves listing a plan's notes
  -- and the cascade from plans.
  UNIQUE (plan_id, slug)
);

-- Why: deleting a task sets notes.task_id to NULL, and SQLite finds those notes by scanning
-- notes.task_id. A plan can hold hundreds of notes, and a re-import can delete many tasks, so
-- without this each task delete scans every note of every plan. The cost is one small index.
CREATE INDEX notes_task_id ON notes (task_id);

-- Work Log entries go back as they were, with their IDs; each section becomes one note, which the plan's next save
-- splits into notes again; the header gets its Created, Origin and Related Plans items. Not put back: the text Up
-- moved to the "Sections moved from the plan" notes, which stay as note artifacts, so nothing is lost; gad's intros;
-- and the Breakdown text that became a task's design (it stays the design). The backup gad makes before an upgrade
-- has them all where they were.
INSERT INTO notes (id, plan_id, task_id, slug, title, kind, body, rank, created_at, updated_at)
SELECT id, plan_id, task_id, slug, title, 'log', body, rank, created_at, updated_at FROM work_log;

INSERT INTO notes (id, plan_id, task_id, slug, title, kind, body, rank, created_at, updated_at)
SELECT substr(t, 1, 8) || '-' || substr(t, 9, 4) || '-7' || substr(lower(hex(randomblob(2))), 2, 3) || '-' ||
    substr('89ab', 1 + abs(random()) % 4, 1) || substr(lower(hex(randomblob(2))), 2, 3) || '-' || lower(hex(randomblob(6))),
  plan_id, NULL, slug, '', kind, body, 'V', strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM (
  SELECT printf('%012x', CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)) AS t, s.*
  FROM (
    SELECT id AS plan_id, 'header_1' AS slug, 'header' AS kind,
      '- **Created**: ' || coalesce(created_at, '') || char(10) || '- **Origin**:' || char(10) || '- **Related Plans**:' AS body FROM plans
    UNION ALL SELECT id, 'instructions_1', 'instructions', instructions FROM plans WHERE instructions IS NOT NULL
    UNION ALL SELECT id, 'background_1', 'background', background FROM plans WHERE background IS NOT NULL
  ) AS s
);

-- +goose StatementBegin
CREATE TRIGGER notes_history_insert AFTER INSERT ON notes BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('notes', NEW.plan_id, NEW.id, 'create',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'body', NEW.body, 'rank', NEW.rank, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER notes_history_update AFTER UPDATE ON notes
WHEN NOT (OLD.id IS NEW.id AND OLD.plan_id IS NEW.plan_id AND OLD.task_id IS NEW.task_id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.kind IS NEW.kind AND OLD.body IS NEW.body AND OLD.rank IS NEW.rank AND OLD.created_at IS NEW.created_at)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('notes', NEW.plan_id, NEW.id, 'update',
    json_object('id', NEW.id, 'plan_id', NEW.plan_id, 'task_id', NEW.task_id, 'slug', NEW.slug, 'title', NEW.title, 'kind', NEW.kind, 'body', NEW.body, 'rank', NEW.rank, 'created_at', NEW.created_at, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER notes_history_delete AFTER DELETE ON notes BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('notes', OLD.plan_id, OLD.id, 'delete',
    json_object('id', OLD.id, 'plan_id', OLD.plan_id, 'task_id', OLD.task_id, 'slug', OLD.slug, 'title', OLD.title, 'kind', OLD.kind, 'body', OLD.body, 'rank', OLD.rank, 'created_at', OLD.created_at, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

DROP TRIGGER work_log_history_insert;
DROP TRIGGER work_log_history_update;
DROP TRIGGER work_log_history_delete;
DROP INDEX work_log_task_id;
DROP TABLE work_log;

-- The plan's history triggers as the review times left them.
DROP TRIGGER plans_history_insert;
DROP TRIGGER plans_history_update;
DROP TRIGGER plans_sections_history_update;
DROP TRIGGER plans_history_delete;

-- +goose StatementBegin
CREATE TRIGGER plans_history_insert AFTER INSERT ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'create',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'priority', NEW.priority, 'last_human_review_at', NEW.last_human_review_at, 'last_ai_review_at', NEW.last_ai_review_at, 'last_ai_review_model', NEW.last_ai_review_model, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_history_update AFTER UPDATE ON plans
WHEN NOT (OLD.id IS NEW.id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.objective IS NEW.objective AND OLD.status IS NEW.status AND OLD.repo IS NEW.repo AND OLD.branch IS NEW.branch AND OLD.worktree IS NEW.worktree AND OLD.created_at IS NEW.created_at AND OLD.inserted_at IS NEW.inserted_at AND OLD.tags IS NEW.tags AND OLD.priority IS NEW.priority AND OLD.last_human_review_at IS NEW.last_human_review_at AND OLD.last_ai_review_at IS NEW.last_ai_review_at AND OLD.last_ai_review_model IS NEW.last_ai_review_model)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'update',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'priority', NEW.priority, 'last_human_review_at', NEW.last_human_review_at, 'last_ai_review_at', NEW.last_ai_review_at, 'last_ai_review_model', NEW.last_ai_review_model, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_history_delete AFTER DELETE ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', OLD.id, OLD.id, 'delete',
    json_object('id', OLD.id, 'slug', OLD.slug, 'title', OLD.title, 'objective', OLD.objective, 'status', OLD.status, 'repo', OLD.repo, 'branch', OLD.branch, 'worktree', OLD.worktree, 'created_at', OLD.created_at, 'inserted_at', OLD.inserted_at, 'tags', OLD.tags, 'priority', OLD.priority, 'last_human_review_at', OLD.last_human_review_at, 'last_ai_review_at', OLD.last_ai_review_at, 'last_ai_review_model', OLD.last_ai_review_model, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd

ALTER TABLE plans DROP COLUMN instructions;
ALTER TABLE plans DROP COLUMN background;

-- ---- Undo: review times
-- Not put back: the "Is this plan ready to start?" questions Up dropped stay dropped, and the tasks they held stay
-- todo. The backup gad makes before an upgrade has them.

DROP TRIGGER plans_history_insert;
DROP TRIGGER plans_history_update;
DROP TRIGGER plans_history_delete;
ALTER TABLE plans DROP COLUMN last_ai_review_model;
ALTER TABLE plans DROP COLUMN last_ai_review_at;
ALTER TABLE plans DROP COLUMN last_human_review_at;

-- +goose StatementBegin
CREATE TRIGGER plans_history_insert AFTER INSERT ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'create',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'priority', NEW.priority, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_history_update AFTER UPDATE ON plans
WHEN NOT (OLD.id IS NEW.id AND OLD.slug IS NEW.slug AND OLD.title IS NEW.title AND OLD.objective IS NEW.objective AND OLD.status IS NEW.status AND OLD.repo IS NEW.repo AND OLD.branch IS NEW.branch AND OLD.worktree IS NEW.worktree AND OLD.created_at IS NEW.created_at AND OLD.inserted_at IS NEW.inserted_at AND OLD.tags IS NEW.tags AND OLD.priority IS NEW.priority)
BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', NEW.id, NEW.id, 'update',
    json_object('id', NEW.id, 'slug', NEW.slug, 'title', NEW.title, 'objective', NEW.objective, 'status', NEW.status, 'repo', NEW.repo, 'branch', NEW.branch, 'worktree', NEW.worktree, 'created_at', NEW.created_at, 'inserted_at', NEW.inserted_at, 'tags', NEW.tags, 'priority', NEW.priority, 'updated_at', NEW.updated_at));
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER plans_history_delete AFTER DELETE ON plans BEGIN
  INSERT INTO change_pending (entity, plan_id, row_id, op, row)
  VALUES ('plans', OLD.id, OLD.id, 'delete',
    json_object('id', OLD.id, 'slug', OLD.slug, 'title', OLD.title, 'objective', OLD.objective, 'status', OLD.status, 'repo', OLD.repo, 'branch', OLD.branch, 'worktree', OLD.worktree, 'created_at', OLD.created_at, 'inserted_at', OLD.inserted_at, 'tags', OLD.tags, 'priority', OLD.priority, 'updated_at', OLD.updated_at));
END;
-- +goose StatementEnd
