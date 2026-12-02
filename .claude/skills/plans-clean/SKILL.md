---
name: plans-clean
description: Periodic cleanup, by entity type. `/plans-clean branches` lists local git branches older than `plans.stale_after_days` days and already merged into the default branch, then asks before deleting them. `/plans-clean plans` sweeps the plans directory for stale plans (no git activity in `plans.stale_after_days` days), runs /plan-complete on ones with nothing left, asks keep/pause/archive/delete for the rest (pause sets a plan aside in gad), handles plans paused partway, and moves orphaned research and mocks to the `plans/archive/` folder. Use when the user types /plans-clean, or asks to clean up branches, plans, stale plans, or the plans directory.
argument-hint: <branches|plans>
allowed-tools: Bash, Read, Edit, Write, Glob, Grep, AskUserQuestion, Skill
---

# Plans Clean

Cleans up one kind of entity per run. The first argument is the type:

| Type | What it cleans | Section |
|------|----------------|---------|
| `branches` | merged, untouched local git branches | [Type: branches](#type-branches) |
| `plans` | stale and paused plans, orphaned research and mocks | [Type: plans](#type-plans) |

If the argument is missing or isn't one of these, ask which type with `AskUserQuestion`; don't
guess. Run only the section for the chosen type.

---

# Type: branches

Lists **local** branches that are older than `plans.stale_after_days` days (14 by default; `gad config show`) and already merged into the project's
default branch, then asks before deleting any. It never touches remote branches (`origin/*`) and
never pushes.

## STEP 1: FIND CANDIDATES

Detect the default branch (call it `$base`): the target of `origin/HEAD`, falling back to `main`,
then `master`.

```bash
base=$(git symbolic-ref --quiet --short refs/remotes/origin/HEAD 2>/dev/null | sed 's|^origin/||')
[ -n "$base" ] || for b in main master; do
  git show-ref -q --verify "refs/heads/$b" || git show-ref -q --verify "refs/remotes/origin/$b" && base=$b && break
done
base_ref=refs/heads/$base                  # the ref to check ancestry against
git show-ref -q --verify "$base_ref" || base_ref=refs/remotes/origin/$base
```

If none of these exists, ask the user which branch to treat as the base. `$base` is the branch
name, used to exclude the branch itself; `$base_ref` is what merges are checked against. It's the
local branch when there is one, else `origin/$base`, so a clone without a local default branch
still finds candidates.

Read today's date from context and compute the cutoff `plans.stale_after_days` days back (14 by default, and without gad). A candidate must satisfy
**all** of these:

- Its last commit is older than the cutoff.
- It is merged into `$base`: `git merge-base --is-ancestor <branch> "$base_ref"`.
- It isn't `$base`, `main` or `master`.
- It isn't checked out in any worktree (including this one).

```bash
days=14   # plans.stale_after_days
cutoff=$(date -d "$days days ago" +%s 2>/dev/null || date -v-"$days"d +%s)   # GNU, then BSD/macOS
wt=$(git worktree list --porcelain | sed -n 's|^branch refs/heads/||p')
git for-each-ref --sort=committerdate --format='%(committerdate:unix)|%(committerdate:short)|%(objectname)|%(refname:lstrip=2)' refs/heads |
  while IFS='|' read -r ts d tip b; do
    [ "$ts" -lt "$cutoff" ] || continue
    case "$b" in "$base"|main|master) continue;; esac
    printf '%s\n' "$wt" | grep -qxF -- "$b" && continue
    git merge-base --is-ancestor "refs/heads/$b" "$base_ref" && echo "$d  $tip  $b"
  done
```

## STEP 2: SHOW THE LIST

Show the candidates as a table (last commit date, branch, whether an `origin/<branch>` still
exists). Also report, without listing, how many other branches are older than that but **not**
merged into `$base`, and how many are skipped for being worktree branches.

"Merged" means an ancestor of `$base`. Squash-merged or rebased-and-merged PRs don't count, so
some landed branches won't show up. Don't try to detect those here; mention it once if the
unmerged count is large, and offer a `gh pr list --state merged --head <branch>` check on request.

If there are no candidates, say so and stop.

## STEP 3: ASK, THEN DELETE

Ask with `AskUserQuestion`, as a multiSelect listing the candidates. Options are capped at 4, so
when there are more than 4 candidates, split them into batches of up to 4 and ask one multiSelect
question per batch. Delete only what the user selects.

Keep each candidate's tip SHA from Step 1. The user may take a while to answer, so immediately
before deleting a branch, re-check that its tip is unchanged and that it is still an ancestor of
`$base`. Skip it, and say so, if either check fails. Then force-delete it: `git branch -d` would
refuse whenever `origin/<branch>` still exists and differs, and the ancestor check already proves
no commits are lost.

```bash
[ "$(git rev-parse --verify "refs/heads/$b")" = "$tip" ] &&
  git merge-base --is-ancestor "refs/heads/$b" "$base_ref" &&
  git branch -D "$b"
```

## STEP 4: REPORT

List what was deleted (with the SHA each pointed at, so it can be recovered with
`git branch <name> <sha>`) and what was kept. Don't delete unmerged branches, `backup/*`
branches that aren't merged, or anything remote, even if asked in passing; say that's out of scope
for `/plans-clean branches`.

---

# Type: plans

Sweeps the project's plans directory (the one its AGENTS.md or CLAUDE.md names, often `plans/`;
the examples below use `plans/`) for stale plans (no git activity in `plans.stale_after_days` days) and either closes
them out via `/plan-complete` (if they're essentially done) or asks the user what to do with them
(if not). This is `/plan-complete` applied across a batch, with a triage step in front for plans
that aren't actually finished. If the project has no plans directory, say so and stop.

Plans that got more than halfway and then paused can stay in `plans/` indefinitely. Phase 5
summarizes them and offers, per plan, to archive it, consolidate its open tasks into a themed
plan, or keep it.

It then sweeps `plans/research/` and `plans/mocks/`. Those files should exist only while they
support an active plan in `plans/`. Once they don't, they move to the archive (Phase 6).

If the project has plan conventions (check AGENTS.md, CLAUDE.md, or `plans/AGENTS.md`), follow
them where they differ from this skill. Otherwise, the rules this skill relies on are:

- Active plans sit directly in `plans/` as `YYYY-MM-DD-<name>.md`. Each has a `## Task List`
  table with one status marker per task: ⬜ TODO, ⌛ In Progress, ✅ Completed, ⏩ Skipped,
  ⏸️ Paused, 🚫 Blocked.
- Finished plans, and those archived unfinished, move to the **archive folder**, `plans/archive/`, flat,
  filename unchanged, so they're kept apart from live plans. Research and mocks go to
  `plans/archive/research/` and `plans/archive/mocks/`. An unfinished plan gets a
  `**Status**: Archived YYYY-MM-DD` line in its header instead of going to a separate subfolder.
- The archive is in the repo, so paths into it are ordinary relative paths and Markdown links work.

Paths here are relative to the repo root (use the project's plans directory if it names another):

```bash
ARCHIVE=plans/archive
mkdir -p "$ARCHIVE"
```

This skill decides, per plan, whether to hand off to `/plan-complete` or ask the user, then acts
on that decision. `/plan-complete` owns closing and archiving a single plan.

---

## PHASE 1: FIND STALE PLANS

1. List all `*.md` plans directly in `plans/` (exclude `AGENTS.md`, `CLAUDE.md` and `README.md`).
   **In a project that uses gad**, also run `gad plans list` (`bin/gad` when gad isn't on PATH) and
   match its items to the files by `slug` (the filename without `.md`). An active plan of gad's with no file is
   one to look at as well, and only gad knows about it. Decide per plan:
   - **gad says `stale: true`**: it's stale (`updated_at` is at least `plans.stale_after_days` old,
     14 by default), unless it has a file and step 2 finds a newer commit or uncommitted changes. Its last activity is the later of
     `updated_at` and the last commit.
   - **gad says `stale: false`**: confirm with step 2's `git log`. A plan first pushed to a new
     database looks recent however old it is, so go by git when the two disagree.
   - **gad doesn't list it**: it was never pushed to this checkout's database. Use step 2.
   - **Its `status` is paused**: the user set it aside on purpose, to come back to. Leave it out of
     Phases 2–5, however old it is, and list it in the Phase 7 summary under "Set aside in gad".
   - **Its `status` is completed or archived but the file is still here**: it was closed and its
     file never moved. Report it, and offer to finish the move with `/plan-complete`.
2. For each, find its most recent commit touching it:
   ```bash
   git log -1 --format=%cd --date=format:%Y-%m-%d -- plans/<file>
   ```
   - If a plan has **no commits yet** (freshly created, untracked or uncommitted), treat it as
     active, not stale.
   - If a plan has **uncommitted changes** (`git status --porcelain -- plans/<file>` prints
     anything), treat it as active too, however old its last commit is: someone may be editing it
     now.
3. **Stale** = last commit touching the file is more than `plans.stale_after_days` days (14 by default) before today (read the actual
   current date from context; don't hardcode).
4. Anything not stale is out of scope for Phases 2–4. Skip it silently there, except that plans
   with every task ✅ or ⏩ go in the Phase 7 summary as "Finished, not stale yet" (count them as
   Phase 2 says). List them only; the user can run `/plan-complete` on any of them. Phase 5 has its own
   test for which plans to look at.

## PHASE 2: CLASSIFY EACH STALE PLAN

For each stale plan, count its tasks. For a plan gad lists, take them from `counts` in the same
`gad plans list` output: done is `counts.done` (completed + skipped) of `counts.total`, and Future
to-dos aren't counted. Count the file instead when gad doesn't list the plan:

- **With a `## Task List` table**: count rows by the marker in the Status column (⬜ ⌛ ✅ ⏩ ⏸️ 🚫);
  a task's title may hold one too. ✅ and ⏩ count as done.
- **Playbook-style, with checkboxes and no table**: count ticked `- [x]` boxes as done, against
  all boxes.
- **Neither** (no countable tasks): classify it **needs a decision**, show `—` in the Done
  column, and in Phase 4 summarize what the plan covers instead of its task counts.

- **Every task is ✅ Completed or ⏩ Skipped, or what's open is a trailing to-do** → **auto-complete** candidate.
- **More than 50% done, but with real work left** → **paused partway**, handled in Phase 5.
- **50% or less** → **needs a decision** from the user.

Before touching anything, show the full batch as a summary table so the user sees the whole
sweep up front (invented example):

```
| Plan | Last activity | Done | Classification |
|------|---------------|------|-----------------|
| 2026-11-03-search-autocomplete.md | 2026-11-09 | 12/12 (100%) | auto-complete |
| 2026-11-05-dark-mode-toggle.md | 2026-11-10 | 6/9 (67%) | paused partway |
| 2026-11-06-csv-export.md | 2026-11-11 | 2/8 (25%) | needs decision |
```

Then work through it plan by plan.

## PHASE 3: AUTO-COMPLETE CANDIDATES

For each plan classified **auto-complete**, hand it to `/plan-complete` rather than
re-implementing any of its phases here. That skill owns the full close-out workflow (extract
learnings, testing audit, summarize to parent, move to the archive folder, update references):

```
Skill(skill="plan-complete", args="<plan-filename>")
```

Before handing it off, list the plan's tasks that are still open (⬜ ⌛ ⏸️ 🚫, or unticked boxes).
`/plan-complete` carries only the plan's `## Future to-dos`, so an open task would otherwise reach
the archive under a "Completed" header with nothing tracking it. If there are any, ask once for
the plan, naming each task: carry them into the plan's `## Future to-dos` (so `/plan-complete`
moves them to the parent or a follow-up doc), mark them ⏩ dropped, or downgrade the plan to
"paused partway".

Task counts are a heuristic, not a substitute for reading the plan. If a plan looks finished
on raw count but a quick read shows what's left is actually load-bearing (e.g. the
one open task is a blocker, not a trailing skip), downgrade it to "paused partway" instead of
auto-completing it.

## PHASE 4: PLANS THAT NEED A DECISION

For each stale plan classified **needs a decision** (paused-partway plans wait for Phase 5),
summarize its tasks (done/total, what's still outstanding; see Phase 2 for plans with
none), then ask via `AskUserQuestion`:

- **Keep**: leave it in `plans/` untouched; it's still being worked.
- **Pause** (in a project that uses gad): keep it, set aside, with
  `gad plans update <slug> '{"status": "paused"}'`. It leaves the Blockers page and the lists of active
  plans, and agents don't start its tasks, until the user makes it `active` again; its questions
  still go to agents, and nothing is archived or moved. Offer it first when the user means to come
  back to the plan, but not now. Only a plan stored in gad can be paused: for one that is only a
  file, store it first (`gad sync push <file>`), or offer Keep instead.
- **Archive**: hand it to `/plan-complete`, saying it's archived unfinished. It adds
  `**Status**: Archived YYYY-MM-DD` to the header and moves the plan to the archive folder,
  filename unchanged.
- **Delete**: remove the plan file outright. This is a real `rm`, not a move. Plans are normally
  worth keeping as execution history, so confirm the irreversibility in your response before
  deleting, even though the user already chose "Delete" from the menu.

Ask **one plan at a time**. Don't batch multiple plans into a single `AskUserQuestion` call,
since the context needed to decide differs per plan. Apply each decision immediately after the
answer rather than collecting all answers first, so a mistake on a later plan can't undo work
already confirmed on an earlier one.

## PHASE 5: PLANS PAUSED PARTWAY

Run this after Phases 3–4, so it only sees plans still in `plans/`. It covers plans that started
and then seem to have stopped, whether or not they're old enough to count as stale.

### Step 1: Find the paused plans

A plan is **paused partway** if all of these are true. This means it stopped, not gad's `paused`
status: Phase 1 already left out the plans the user paused in gad.

- More than 50% of its tasks are ✅ or ⏩. For playbook-style plans, count ticked `- [x]` boxes
  against all boxes.
- No commit has touched it in the last 3 days.
- It has no uncommitted changes (`git status`); someone may be working on it now.

### Step 2: Check the open tasks against git and GitHub

Plan statuses go out of date, so don't report them unchecked. Use whatever evidence the
repository has:

- **With a remote** (`git remote` lists one, usually `origin`): fetch it, with a time limit where
  one is available (`timeout 60 git fetch origin`; stock macOS has no `timeout`, so run plain
  `git fetch origin` there), and look on `origin/$base` (the default branch, detected as in
  [Type: branches](#type-branches)).
- **Without one**: look on the local `$base` branch instead.
- **With GitHub** (`gh repo view` works): also check `gh pr list`/`gh pr view`, including any
  related repos the plan names. Otherwise, skip the PR check.

If a check can't run (no remote, no network, `gh` missing or not signed in), say so once and call
the tasks it would have confirmed **unconfirmed**; don't stop the sweep. Keep this read-only, and
don't touch live cloud accounts or other remote infrastructure. Call anything that depends on
those **unconfirmed** too.

### Step 3: Summarize

Show every paused plan before asking anything. Group the open tasks by what the work is about and
what it waits on, not by source plan, and propose a theme for each plan (invented example):

```
| Plan | Last activity | Done | Still open | Waiting on | Done but not marked | Proposed theme |
|------|---------------|------|------------|------------|---------------------|----------------|
| 2026-11-05-dark-mode-toggle.md | 2026-11-10 | Phases 1–3 of 4 | 4.1: contrast review (human); 4.2: docs | Design review | 3.2 (PR #42 merged) | UI polish |
| 2026-11-07-settings-page-cleanup.md | 2026-11-12 | 9/13 (69%) | 5.2: remove old flag; 6.1: changelog | — | 4.1 (PR #45 merged) | UI polish |
```

Give each open task's number and short name, and say who it's for (human or agent).

If no plan is paused partway, skip this phase silently.

### Step 4: Ask, one question per plan

Use `AskUserQuestion` with one question per plan, up to 4 questions per call. Each question must
name the plan, its done count, its open tasks and its proposed theme, because the summary table may
be off screen. The options are:

- **Archive**: archive it and keep none of its open tasks.
- **Consolidate**: archive it, and move its open tasks into a themed plan.
- **Keep**: don't touch it: no archive, and its tasks aren't grouped anywhere.
- **Pause** (in a project that uses gad): keep it as Keep does, and set it aside in gad
  (`gad plans update <slug> '{"status": "paused"}'`), so it leaves the Blockers page and the active lists
  until the user resumes it. As in Phase 4, a plan that is only a file is stored in gad first.

A plan with no open tasks gets only Archive and Keep.

### Step 5: Archive the plans marked Archive

First mark each task Step 2 confirmed as done ✅, citing its evidence in the Brief comment and a
Work Log entry. Then mark each row still open ⏩ with
`Dropped when archived on YYYY-MM-DD; not carried forward`, and run
`/plan-complete` on the plan. Skip its follow-up extraction: no follow-up doc and no tasks added
to a parent plan. Its other steps still apply, including removing live references.

### Step 6: Consolidate the plans marked Consolidate

Group these plans into one or more themed target plans, using the Step 3 themes and any change the
user asked for. A plan alone in its theme gets its own new plan holding only its open tasks.

For each theme, hand off to `/plan-consolidate` in Merge mode. It owns the procedure: correcting
source statuses, the themed filename, which context to carry, ⏸️ vs 🚫, waits and deadlines,
pointing the sources at the new plan, removing live dependencies, archiving, and verifying.

```
Skill(skill="plan-consolidate", args="merge theme=<theme> fate=archive <plan-a.md> <plan-b.md> ...")
```

Pass along what this sweep already settled, so `/plan-consolidate` doesn't ask again:

- Every source's fate is **Archive**, because that is what Consolidate means here.
- The statuses Step 2 confirmed, with their evidence.

## PHASE 6: SWEEP RESEARCH AND MOCKS

Run this after Phases 3–5: archiving plans is what usually orphans these files. Unlike plans,
they're classified by what they support, not by git age.

### Step 1: Inventory

List every file under `plans/research/` and `plans/mocks/`, recursing into subdirectories. Skip
the folders' own instruction and placeholder files (`AGENTS.md`, `README.md`, `.gitkeep`), which
stay, and anything untracked or uncommitted (`git status`); it's work in progress. A mock's
`<name>.html` + `<name>.md` pair counts as one item.

**In a project that uses gad**, run `gad plans files` (no plan ID; it reads the whole plans
directory). Each plan's `files` lists its supporting files, with `linked` saying whether it's one of
the plan's artifacts (`gad artifacts`), and `orphans` lists the files that aren't an artifact of any
plan: `no_plan` (named after no plan), `plan_not_in_dir` (the plan it's named after is stored but its
file is gone, usually archived) and `unlinked` (the plan it's named after is there). A file that belongs
to an active plan but isn't linked needs linking, not archiving: see "Linking files and web pages in
gad" in `/plan-create`'s `plan-conventions.md`. Notes and research marked `gad:no-plan` belong to no
plan on purpose, so treat them as standing references. Use the list as the starting
point for Step 2, not the verdict: it doesn't recurse into subdirectories or look for links from the
repo's docs and code or from the archive. Report its orphans in other folders (`notes/`, `tasks/`)
and its `missing` links in the Phase 7 summary, but don't move or edit anything for them.

### Step 2: Find what each file supports

- **Active plans**: a `plans/*.md` links it (by path or filename), its own header
  (`Parent`, `Related plan`, `Origin`) names a plan still in `plans/`, or its name starts with the
  filename stem of a plan still in `plans/` and a file that plan links to names it (a script
  behind a research note).
- **Live links in the repo**:
  `git grep --untracked -n -F -e '<filename>' -- . ':!plans/research' ':!plans/mocks' ':!plans/archive'` across docs,
  `AGENTS.md`, `CLAUDE.md`, `.claude/` and code. `--untracked` also catches new, uncommitted files
  that link it. Check the matched path, not just the basename: a research file and a doc can
  share one.
- **Archived plans only**: its links come from `$ARCHIVE`, or its header names a plan that's now
  archived there. A plan that's merely gone from `plans/` (e.g. deleted in Phase 4) doesn't count;
  with nothing else supporting it, the file is an orphan.

### Step 3: Classify

| Class | Meaning | Action |
|-------|---------|--------|
| **Supports an active plan** | an active plan links it, or its header names one | keep; skip silently |
| **Done** | supports only archived plans; nothing live in the repo links it | archive, no prompt |
| **Orphan** | no plan, active or archived, and no live link in the repo | ask (Step 5) |
| **Standing reference** | no active plan, but the repo's docs or code link it | ask (Step 6) |

Before moving anything, show every item that isn't "supports an active plan" (invented example):

```
| File | Last commit | Supports | Linked from | Class |
|------|-------------|----------|-------------|-------|
| research/2026-11-03-search-autocomplete-research-suggestion-sources.md | 2026-11-08 | archived search-autocomplete | — | done |
| research/caching/2026-11-04-response-cache-notes.md | 2026-11-06 | — | — | orphan |
| research/2026-10-20-rate-limit-options.md | 2026-10-22 | — | AGENTS.md, docs/api.md | standing reference |
```

### Step 4: Archive "done" items

Archive them straight away (procedure below).

### Step 5: Ask about orphans

Ask with a multiSelect `AskUserQuestion` listing each orphan and a one-line description:
selected → archive, unselected → keep. Options are capped at 4, so when there are more than 4
orphans, split them into batches of up to 4 and ask one multiSelect question per batch (up to 4
questions per call). A batch prompt is fine here, unlike plans, because each item's context fits
in a sentence. Mention how recently each was committed: a new orphan may be
groundwork for a plan that doesn't exist yet. When an archived orphan ends with next steps or
"possible follow-ups", also write them to `$ARCHIVE/todos/YYYY-MM-DD-<name>-followup.md`.

### Step 6: Ask about standing references

Ask per item:

- **Keep**: leave it where it is. This is the usual answer when live docs depend on it.
- **Move to the project's docs** (often `docs/`): it's a standing reference, not plan support.
  Move it and update every link to it.
- **Archive**: only after embedding what each linking doc or file needs at its own call site,
  since archived files may be pruned later.

### Archive procedure

1. **Destination**: `$ARCHIVE/research/` or `$ARCHIVE/mocks/` (create with `mkdir -p`).
2. **Name**: keep the filename unchanged.
   - Flatten subdirectories: `research/caching/x.md` → `$ARCHIVE/research/x.md`. Don't flatten a file
     that an archived plan's `## Artifacts` table lists: its link there needs the same relative path.
   - Keep a mock pair together under matching names.
   - Check that the destination doesn't exist. On a clash, stop and ask the user.
3. **Move** with `git mv` (or plain `mv` for an untracked file).
4. **Rewrite references** across the repo, archive included. Turn `plans/research/<file>`
   (and the `mocks/` equivalents) into `plans/archive/research/<file>`.
   - A Markdown link with a relative target (`](../../plans/research/...)`) gets the new
     relative target, written from the file that contains it.
   - Leave bare sibling filenames between files that moved together.
   - Leave historical mentions of a file's even-older location alone.
5. **Verify**:
   - Nothing in the repo still names an old path.
   - Every `plans/archive/(research|mocks)/` path mentioned anywhere exists.
   - The folders' instruction or `.gitkeep` files stay, so `plans/research/` and `plans/mocks/`
     remain even when everything in them is archived.

## PHASE 7: SUMMARY

Report what happened to every stale plan found in Phase 1, every paused plan from Phase 5, and
every research/mock item that wasn't "supports an active plan":

```
Plan sweep (stale > <plans.stale_after_days> days, as of YYYY-MM-DD):

Auto-completed (via /plan-complete):
  - plan-a.md → plans/archive/plan-a.md

Needs-decision plans:
  - plan-b.md → kept in plans/
  - plan-c.md → archived to plans/archive/plan-c.md
  - plan-d.md → deleted
  - plan-j.md → paused in gad

Paused plans:
  - plan-e.md, plan-f.md → consolidated into plans/YYYY-MM-DD-<theme>.md, archived (next wait: <date>)
  - plan-g.md → archived to plans/archive/plan-g.md (2 open tasks dropped)
  - plan-h.md → kept in plans/ (3 open tasks)

Set aside in gad (paused; left alone):
  - plan-k.md

Research and mocks:
  - research/foo.md → plans/archive/research/foo.md (done: archived plan X)
  - mocks/bar.{html,md} → plans/archive/mocks/ (orphan, user chose archive)
  - research/baz.md → kept (standing reference: docs/x.md)

Finished, not stale yet (nothing done; run /plan-complete to close one):
  - plan-i.md (12/12)

Commits:
  - <short sha> <title>

No stale plans found. [only if Phase 1 found none]
```

---

## NOTES

- **Commit without asking**, unless the project's AGENTS.md or CLAUDE.md says otherwise.
  `/plan-complete` already commits its own moves; do the same for any Phase 4 delete, Phase 5
  consolidation and Phase 6 moves, archive included. List the
  short SHAs in the summary. Never amend, rebase, switch branches or push.
- **Staleness is about git activity, not filename date**: a plan created weeks ago but edited
  yesterday is still active and stays out of scope for this sweep.
- **Task counts are a starting heuristic, not a rule**: always sanity-check what's actually left before
  auto-completing.
- **Staleness applies to plans, not research or mocks**. Those are judged by whether they
  support an active plan (Phase 6), however recently they were edited.
- **This skill moves plans, research and mocks, and rewrites references to them**. Phase 5 may
  also edit comments that cite a moved plan. It never changes behavior, so there's no build/test
  step. Verify by confirming files ended up where expected and that no link dangles.
- **Companion skills**: `/plan-create` authors plans, `/plan-complete` closes or archives a single
  plan, `/plan-consolidate` carries open tasks into a new plan; this skill is a batch triage layer
  in front of `/plan-complete` and `/plan-consolidate` for plans that went stale or paused.
