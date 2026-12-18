---
name: plan-complete
description: Close out a finished plan, or archive one that stopped unfinished. Extracts its learnings and to-dos, offers a quick testing audit, summarizes it into its parent plan, embeds any context that code or docs depend on, then moves the plan into the archive folder, plans/archive/, and updates references to it. Use when a plan is done and ready to archive, or when asked to complete, close or archive a plan.
allowed-tools: Bash, Read, Write, Edit, Glob, Grep
---

# Plan Complete

Closes out an implementation plan by:

1. Reviewing it for learnings (design decisions, gotchas, future to-dos)
2. Auditing its changes for testing opportunities
3. Adding a summary to the parent plan, or writing a follow-up doc when there's no parent
4. Preparing its header and links for the archive
5. Moving the plan into the archive folder, `plans/archive/`
6. Updating every reference to it
7. In a project that uses gad, closing the plan there, last

Plans live in the project's plans directory: the one its AGENTS.md or CLAUDE.md names, else
`plans/`. **In a project that uses gad**, they're in gad's database, and are changed there, not in a file: see "Plans in gad" in
`/plan-create`'s `plan-conventions.md`. Such a plan stays in gad when it's closed, with its files, and nothing moves. If the project has plan conventions (check AGENTS.md, CLAUDE.md, or `plans/AGENTS.md`)
that say where finished plans go, follow them instead of the archive folder below.

---

## THE ARCHIVE FOLDER

In a project that uses gad there's none: a closed plan stays in gad's database with its files. Skip this section.

Finished plans move to `plans/archive/`, inside the plans directory, so they're kept apart from live
plans. The folder is part of the repo, so the move is committed like any other change. Paths here are
relative to the repo root (use the project's plans directory in place of `plans/` if it names another):

```bash
ARCHIVE=plans/archive
```

Its layout is flat:

```text
plans/archive/
  2026-11-03-search-autocomplete.md     archived plans, filename unchanged
  research/                             research write-ups that moved with a plan
  mocks/                                mockups that moved with a plan
  todos/                                follow-up docs for plans with no parent
```

Create the folder (and the subfolders, as needed) if it doesn't exist.

---

## TERMINOLOGY

- The plan template's section for deferred work is **`## Future to-dos`**. **TODO**, **todo** and
  **FUTURE TODO** mean the same thing.
- When extracting, look for every variation: `Future to-dos`, `TODO`, `FUTURE TODO`,
  `> **FUTURE TODO**`, inline todos, and so on.

---

## WHAT TO CHECK

gad checks the same things when the user asks it to close or archive a plan (`gad requests create`, or the Plans page):
a read-only agent checks, and gad makes the changes. This text is compiled into gad, and a test keeps the two the same, so
change both together (`go/api/steps/`). The phases below carry the steps out by hand. A request asks nothing that the
check settles: tests to add are to-dos, the request is the go-ahead, and only what the user alone can settle is an issue.

<!-- steps:close -->
To close a plan that's finished, check:

1. **Every task is done or skipped.** A finished task's code has reached main (`gad tasks check <task>`): one finished on a
   branch that isn't merged is an issue. Finished work that isn't marked done gets its status.
2. **Nobody is on it.** An agent working on it now, or another plan that waits on its open work, is an issue.
3. **Tests worth adding**, from what the plan changed: each is a to-do in the plan, with the files.
4. **Work it put off** (Future to-dos, "later", "follow-up"): each is a to-do in the plan, unless one is there already.
5. **Code and docs that name the plan:** each one that relies on the plan's text is a to-do to put that context where it's
   used, with the file and line.
6. **Files it left behind** (scratch files, mockups, research that only it used): a to-do, or an issue when only the user
   can say whether to keep them.
7. **The parent plan,** from its Origin: a section there, `Child Plan: <title>`, with a summary, the design decisions and
   the gotchas. With no parent, or one that's closed already (it takes no changes), that section goes in the plan itself.

Then its status is completed. Its open questions can't be answered once it's closed.
<!-- /steps:close -->

<!-- steps:archive -->
To archive a plan that stopped unfinished, check:

1. **Why it stopped,** from its text, the code and the git history: that's the reason, in a section `Archived` in the plan.
   When nothing says why, it's an issue.
2. **Nobody is on it.** An agent working on it now is an issue. Other plans that wait on it are named in the reason.
3. **Work that was done** but isn't marked: its status. Open tasks stay open.
4. **The parent plan,** from its Origin: a section there, `Child Plan: <title>`, that says it was archived and why. With a
   parent that's closed already, it goes in the plan itself.

Then its status is archived.
<!-- /steps:archive -->

---

## PHASE 1: REVIEW AND EXTRACT

**With gad, check first that nobody else is on the plan:** `gad runs list <plan> --unfinished`. If another session is on
it, stop and ask, before changing anything.

1. **Read the plan in full** (with gad, `gad plans render <plan>`), looking for:
   - **Design decisions**: architectural choices and their rationale
   - **Gotchas and pain points**: issues hit and how they were resolved
   - **To-dos**: deferred work, under any of the names above
   - **Key files created or changed**
2. **Find the parent plan**, from the plan's **Origin** line. If there's none, note it for
   PHASE 3.
3. **Find references to this plan** (by its filename stem), across the whole repo:
   ```bash
   git grep --untracked -n -F -e "<plan-filename-stem>"
   ```

---

## PHASE 2: AUDIT FOR TESTING OPPORTUNITIES

Closing a plan is a natural checkpoint to look for tests worth adding. Keep it light: a quick
menu, then the user's choice. Don't let it block completion.

1. **Review the plan's aggregate changes.** Find the project's default branch
   (`git symbolic-ref --short refs/remotes/origin/HEAD`, else `main` or `master`), then:
   ```bash
   git diff --stat origin/<default-branch>...HEAD
   ```
   If the work already merged, use the commits the Work Log names instead.
2. **Pick candidates** that match these criteria. If the project has testing guidelines, use
   them too.

   | Criteria | Why it's worth testing |
   |----------|------------------------|
   | **Non-trivial business logic** | Complex calculations, transformations, edge cases |
   | **Pure functions (or easily made pure)** | Fast tests, no database or API mocking |
   | **Important features** | Billing, auth, data integrity: bugs are costly |
   | **Unlikely to change soon** | The test won't be thrown away by a rewrite |
   | **Has caused bugs before** | Regression protection |

   Skip simple CRUD, trivial pass-through functions, prototype code likely to change, and code
   where the test setup costs more than the test is worth.
3. **Present a numbered menu**:

   ```
   ## Testing Opportunities

   | # | File/Function | Criteria | Effort | Notes |
   |---|---------------|----------|--------|-------|
   | 1 | `suggest.ts:rankSuggestions` | Pure function, complex logic | Low | Fixture data exists |
   | 2 | `search_service.py:merge_results` | Data transformation | Medium | Needs the query split from the logic |
   | - | `routes.ts:suggestPath` | Simple string concat | - | Skip: trivial |

   Would you like to:
   A) Write tests now for any of these
   B) Add them as to-dos for later
   C) Skip: no testing needed for this plan
   ```
4. **Handle the choice.** A: write the tests, then continue. B: add them to the to-dos from
   PHASE 1 (`- [ ] Add tests for rankSuggestions: pure function, low effort`). C: continue.

---

## PHASE 3: SUMMARIZE TO THE PARENT (or write a follow-up doc)

### If the plan has a parent

Add a summary section to the parent plan:

```markdown
---

## Child Plan: <Plan Title>

**Plan**: `plans/archive/YYYY-MM-DD-plan-name.md`
**Status**: Completed YYYY-MM-DD
**Origin**: <why the child plan was started>

### Summary

<2-4 bullets of what was accomplished>

### Design Decisions

| Decision | Rationale |
|----------|-----------|
| <decision> | <why> |

### Gotchas & Pain Points

| Issue | Resolution |
|-------|------------|
| <issue> | <how it was fixed> |

### To-dos (from child plan)

| Item | Priority |
|------|----------|
| <to-do> | <priority> |
```

Then **gather the to-dos** at the bottom of the parent: merge them into its `## Future to-dos`
section (also accept a legacy `## TODOs` or `## FUTURE TODOs`), or create `## Future to-dos` at
the end if it has none. That keeps all outstanding work in one place for the next agent.

If the parent is already in the archive, still add the summary there. **In a project that uses gad**, a parent that's
closed in gad (completed or archived) takes no changes: put the `Child Plan` section in the plan itself instead.

### If the plan has no parent

**In a project that uses gad**, put the `Child Plan` section above in the plan itself, and its to-dos in the plan as
to-dos (`gad tasks create`, kind `todo`). Otherwise, if it has to-dos, write a follow-up doc to
`$ARCHIVE/todos/YYYY-MM-DD-<plan-name>-followup.md` (completion date), with a task summary table at the top:

```markdown
# <Original Plan Name>: Follow-up To-dos

**Origin**: `plans/archive/YYYY-MM-DD-plan-name.md`
**Created**: YYYY-MM-DD

## Task Summary

| # | Task | Priority | Effort | Status |
|---|------|----------|--------|--------|
| **<Category>** | | | | |
| 1 | <to-do> | High | Medium | Pending |
| 2 | <to-do> | Medium | Low | Pending |

---

## Summary

<what the original plan accomplished>

## Design Decisions (for reference)

| Decision | Rationale |
|----------|-----------|
| <decision> | <why> |

## Gotchas (for reference)

| Issue | Resolution |
|-------|------------|
| <issue> | <how it was fixed> |

---

## <Category>

### <To-do>

<detailed description>

**Priority**: High
**Effort**: Medium
**Origin**: <task reference from the original plan>
```

---

## PHASE 4: PREPARE THE PLAN FOR THE ARCHIVE

In a project that uses gad, don't set the plan's status here: PHASE 7 does, after everything else that changes the plan.

1. Without gad, add to the plan's header:
   ```markdown
   - **Status**: Completed YYYY-MM-DD
   ```
   For a plan that stopped unfinished, write `Archived YYYY-MM-DD` and a one-line reason. It goes
   to the same archive folder as completed plans.
2. The plan is about to leave the repo, so rewrite its links to files that stay behind (code,
   docs, other active plans, artifacts left in place, but not the `## Artifacts` table) as `<repo>/<path>`, for example
   `./search-ranking.md` becomes `todo-app/plans/search-ranking.md`. Links to other archived plans
   stay relative.
   In a project that uses gad, skip the rewrite (the plan doesn't move), but link the plan's files that aren't yet, so the
   closed plan has them: `gad plans files <plan-name>` lists them with `"linked": false`, and "Linking files and web
   pages in gad" in `/plan-create`'s `plan-conventions.md` has the command.

---

## PHASE 5: MOVE THE PLAN TO THE ARCHIVE

**In a project that uses gad**, there's nothing to move: the plan stays in gad's database with its files, and PHASE 7 marks
it. Skip steps 1 and 2 and do this instead, once the user has chosen `Close it` (ask now, as PHASE 7 says, before
anything in the checkout changes; on `Not yet`, stop here):

- **Its files still only in the checkout** (`gad artifacts get <plan>:<label> --text` prints `"file"` for one gad has no
  text of): give gad their text, `gad artifacts import <plans dir>`. The import leaves out some files and lists them under
  `skipped` (too big, not text): keep those. Delete a file from the checkout only once `gad artifacts get <plan>:<label>
  --text` prints its text with no `"file"`, and only if code, docs or another active plan don't need it.
- **A file of the plan in the checkout** (`plans/<plan-name>.md`): write it once more with `gad sync pull <plan-name> --dir
  plans`, which is refused when it has edits gad doesn't have (settle those first: "When the plan also has a file" in the
  conventions), then remove it with its hidden files: `rm -f plans/<plan-name>.md plans/.<plan-name>.gad.json
  plans/.<plan-name>.gad.base.json`.

Then go on with PHASE 6, for the references in code and docs.

1. **Move the plan**, keeping its filename:
   ```bash
   mkdir -p "$ARCHIVE" && git mv "plans/<plan-name>.md" "$ARCHIVE/"
   ```
   If a file with that name is already in the archive, stop and ask; never overwrite it.
2. **Move the plan's artifacts that served only this plan**: files in `plans/research/` and
   `plans/mocks/` that start with the plan's filename stem go to `$ARCHIVE/research/` and
   `$ARCHIVE/mocks/`. Leave in place any that the repo's code or docs still link to. Check the
   other artifact folders (`tasks/`, `logs/`, `notes/`, `todos/`) for the stem too, and ask the
   user what to do with anything you find there.

PHASE 6 still edits links in the files that just moved, so commit after it.

---

## PHASE 6: UPDATE REFERENCES

Once it moves, the plan is archived and may be pruned later. So **any context the repo's code or
docs depend on must be embedded where it's used before the move.** Plan-to-plan references just get the new path.

**A plan in gad doesn't move**, so leave references to it as they are: skip step 3 for it.

1. **Sort the references** from PHASE 1:
   - In the plans directory: plan-to-plan references. Update the path.
   - Everywhere else (code, docs, AGENTS.md, CLAUDE.md, migrations, tests): embed the context.
2. **Embed context, don't just update the path.** Pull out what the reference relied on:
   - **Short (1–3 sentences)**: a comment at the reference.
     ```python
     # Suggestions are debounced at 150 ms: below that, the request rate doubled for no
     # visible gain in the load test.
     ```
   - **Medium (a paragraph)**: the file's module or header docs.
   - **Long (several paragraphs, tables)**: a new page in the project's docs, linked from the
     reference.
3. **Update plan-to-plan paths**:
   - `plans/<plan-name>.md` → `plans/archive/<plan-name>.md`
   - Research, mocks and other files that moved with the plan → `plans/archive/research/<name>`,
     `plans/archive/mocks/<name>` and so on, including the links inside the moved plan. Leave its
     `## Artifacts` table and the short links in Brief comments as they are when they're relative to
     the plan and still work.
   - Markdown links stay Markdown links: write each one relative to the file that contains it.
     From `plans/a.md` to an archived plan it's `archive/<plan-name>.md`; from
     `plans/archive/<plan-name>.md`, a moved research file is `research/<name>`.

---

## PHASE 7: CLOSE THE PLAN IN GAD

Skip this phase when the project doesn't use gad. Do it last: a closed plan is off the active lists, and its page takes no
more answers. Finish every other change to the plan first (the `Child Plan` section, to-dos, file links, references).

**Ask, then close it.** Ask before PHASE 5, and set the status here. When the caller passes `archiving agreed via /plan-consolidate`, the user already settled it, so
don't ask. Otherwise show:

- the plan's tasks grouped as closed, in progress and open (an unfinished plan's open tasks stay as they are), and its open
  questions, which can't be answered once it's closed
- its new status (`completed`, or `archived` with the reason)
- **Choices**: `Close it` or `Not yet`

A closed plan's questions can't be answered, so on `Close it`, first give every open question and action
(`gad blockers list <plan> --kind user --open`) an outcome: review and close an answered one, move one that still
matters to another plan, or drop it with the user's agreement. If one is left open, don't close the plan.

Then check again that no other session is on it (`gad runs list <plan> --unfinished`), and stop if one is. Set the
status: `completed` for a finished plan, `archived` for one that stopped unfinished:

```bash
gad plans update <plan-name> '{"status": "completed"}'   # or "archived"
```

The plan stays in gad's database, with its files: `gad plans list --status active` leaves it out.

---

## PHASE 8: SUMMARY

Print a summary:

```
Plan completed: <plan-name>

Actions:
  - Extracted N design decisions, N gotchas, N to-dos
  - Testing audit: <tests added for X | N testing to-dos logged | skipped>
  - <Added a summary to the parent plan <name> and merged its to-dos | Wrote follow-up doc <path> | No to-dos>
  - Moved: plans/<plan-name>.md → plans/archive/<plan-name>.md
  - Moved N of its files with it, and copied N that the repo still needs
  - gad: marked it <completed | archived> | not a gad project
  - Embedded context at N references, updated N plan links

Files changed:
  - <parent plan, archived plan and its files, files with embedded context, new tests>

Commit:
  - <short sha> <title>
```

---

## NOTES

- **Commit without asking.** Commit the move, parent summary and reference
  updates together in the project's commit style (the message names the plan and says it was completed and archived to
  `plans/archive/`). Never amend, rebase or push. If the
  project's AGENTS.md or CLAUDE.md says not to commit without asking, follow it.
- **Preserve all plan content.** Only add or update metadata and links; don't remove sections.
- **Use day-precision dates**: `YYYY-MM-DD`.
- **Always extract the to-dos**, into the parent or a follow-up doc, so they aren't lost in the
  archive.
- **Companion skills**: plans are written by `/plan-create`, which owns the template.
  `/plans-clean plans` finds stale plans and runs this skill on the nearly finished ones.
