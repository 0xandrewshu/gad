---
name: plan-review
description: Brief the user on a plan stored in gad as both a design document and an implementation plan, in one structured message they can review fast. Opens with highlighted Plan, Summary (the objective), Status, Related plans and Needs from you paragraphs, then a phase table with X of Y tasks done, a preflight of what the plan touches (backend API or background jobs, frontend pages, CLI, database and other storage, config and new dependencies, cloud infrastructure and CI/CD), a watch list of migrations, persistence and third-party interfaces, a design-first audit (every UI change needs a mockup, as a standalone HTML page or design artifact, and every database migration a sketch with the actual migration code, both attached to the plan in gad and made as High-priority tasks), the security and rollout risks, a privacy audit, and the open design questions explained for a reader without context. Ends with a What Next table of the recommended task order and a Your Choices list (Elaborate, Research, Implementation, Update Tasks), answers drill-downs in the same layered format, records each research request as a task in the plan, and on Update Tasks adds recommended steps the plan doesn't cover as new tasks via /update-tasks, including a High-priority task for each UI change with no mockup and each migration with no sketch. Use when the user types /plan-review, or asks to review, summarize, brief them on, or explain a plan, or asks "what does this plan touch?" or "what are the risks in this plan?".
allowed-tools: Bash, Read, Glob, Grep, AskUserQuestion, Skill
---

# Plan Review

Plans, stored in gad, are written for whoever implements them: task lists, file paths, work logs. The reviewer needs
something else: what the plan is for, where it stands, which parts of the system it changes, and what could go wrong.
This skill reads a plan from gad and writes that briefing, then answers follow-ups in the same structure instead of
freeform prose.

**Plans come only from gad.** Don't look for, read, edit or commit markdown plan files. If gad has no plan for the work
say so, point to `/plan-create`, and stop. If gad isn't available, say the review needs it, and stop.

The goal is to speed up the reviewer's understanding, not to restate the plan. Leave detail
out until they ask for it. A wall of text defeats the purpose.

The review itself is read-only: don't run builds or carry on with implementation. It changes the
plan in gad only when the user asks for research (Step 5) or picks Update Tasks (Step 6).

If the project has plan conventions (check AGENTS.md, CLAUDE.md, or `plans/AGENTS.md`), follow
them where they differ from this skill. If it has review checklists or a style guide for agent
messages, use them too. Otherwise the rules below are enough.

## Task priority and placement

This skill uses one rule for prioritizing, placing and choosing tasks (the project's plan
conventions win if they have their own):

- **Priority.** High: research (its answer affects another task in this plan), mockups and
  migrations (a sketch, or a migration that adds tables, columns or indexes). Low: optional, not
  needed for the plan's main objective; a question that affects no task in this plan is an
  exploration, and is Low. Medium: everything else, including a backfill and a step that drops
  old tables or columns. Highest (the user said it comes first, or the user or another plan is
  stuck until it's done) and Lowest (an idea kept so it isn't lost) are rare. One that the user set stays.
- **Next task.** Finish an ⌛ In Progress task first unless it's waiting on something; then open
  tasks Highest first, from any phase, then High, Medium, Low and Lowest, and within a priority the one highest
  in the Task List. Skip a task that's ⏸️ Paused, 🚫 Blocked, or waiting on another task, the
  user, a review or a date.
- **Placement.** In a plan under way, a new task goes in a new phase at the end, unless an open
  task needs it first (research, mockups and migrations always do): then it goes in a new phase
  right before the first phase with an open task that needs it, and the two tasks' Brief comments
  name each other (`Before 3.1`, `Waits on 2B.1`). Never renumber; an inserted phase gets a label
  that sorts between its neighbours (after Phase 2 it's 2B, before Phase 1 it's 0). Never add a
  task to a phase whose tasks are all ✅ or ⏩.

## Step 1: Pick the plan

A plan is named by its slug. `gad plans list --status active` lists this repo's.

- If the user passed a slug or a name, use it (match a partial name against the slugs and titles). If no active plan
  matches, look in `gad plans list`, which has closed and paused ones too.
- Otherwise, use the plan this conversation has been working on.
- Otherwise, go by `updated_at` in the list. If exactly one plan changed recently, use it; if several did, or none, ask
  with AskUserQuestion, offering the most recently changed.
- If there's no gad plan, say so, point to `/plan-create`, and stop.

## Step 2: Research before writing

Read enough to state facts, not guesses. Every claim in the briefing should trace to the plan,
the code, or git.

1. **The whole plan** (`gad plans render <plan>`): header (Created, Origin, Related Plans), Task List, Task Breakdown
   (especially **Relevant files** and **Unknowns / risks**), Work Log, Future to-dos.
2. **Artifacts** (`gad artifacts list <plan>`; `gad artifacts get <plan>:<label> --text` reads one gad holds). Skim them
   for decisions and scope; don't summarize them.
3. **Related work**: the Origin and Related Plans (`gad links list <plan>`, then render each), the plan's history
   (`gad changes list <plan>`), and recent git history: `git log --oneline -20` and
   `git log --oneline -10 -- <a few of the plan's relevant files>` to find the PRs and plans this
   builds on. Name the most relevant one or two, not all of them.
4. **Status**: count the Task List per phase from `gad tasks list <plan>` (each item's `slug` starts with its phase's
   number, `2B.1` in phase 2B). ✅ counts as done; report ⏩ Skipped, 🚫 Blocked and ⏸️ Paused separately. If commits
   exist for the work, note whether they're only on this branch or already on the project's default branch on the remote
   (merged counts as done).
5. **What it touches**: use the plan's file paths and the code they point at to fill the
   preflight (Layer 3). Map each path to an area from the Scope of change list, and count what
   the plan implies but doesn't say: a new endpoint the frontend needs, a config key or feature
   flag, a new dependency, a background job, a backfill.
6. **Risks, privacy and open questions**: go through the Watch list (Layer 3), Security and
   Rollout (Layer 4) and Privacy (Layer 5) checklists below against the design, reading the code
   the design changes where the plan is vague. Don't review code that isn't written yet, such as
   a backfill script: that belongs in a code review after implementation.
7. **Mockups and migration sketches**: list every UI change the design needs (a new or changed
   page, tab, panel, dialog, chart or empty state) and every database migration (a new or changed
   table, column or index), including the ones the plan implies but doesn't say. For each UI
   change, look for a mockup that covers it: a task whose name or Design says it mocks that surface, a
   link in the plan to a design tool, or a `mock` artifact (`gad artifacts list <plan> --kind mock`).
   For each migration, look for a sketch: a task that sketches it, or a `task_doc` artifact that covers it. Migration
   code written into the plan's Design counts too. Note where a new draft would go, by the placement rule above.
8. **Open asks**: `gad blockers list <plan> --open --kind user` gives the questions and actions waiting on the user,
   with their B numbers.

## Step 3: Write the briefing

One message, layered so the reader can stop at any point and still have the most important part.
Layers 1 to 3 should fit on one screen; the whole message should stay under about 100 lines.
When it runs long, cut low-importance rows and bullets, not whole layers. Use this order.

### Section headings

Open each section with a plain level-2 heading: `## Plan review` (above Layer 1), `## Phases`, `## Scope of
change`, `## Risks and gotchas`, `## Privacy audit`, `## Open design questions`, `## What next`, `## Your choices`.
Subsections inside a section, such as the watch list, stay bold labels. A drill-down answer (Step 4) opens with one
heading naming its topic.

### Layer 1: Plan, summary, status, related plans, and what's needed

Under the `Plan review` heading come five labeled paragraphs, each its own paragraph with a blank
line between. Each label is the first words of the paragraph, in inline code:

```markdown
`Plan:` YYYY-MM-DD-plan-name

`Summary:` <one sentence: the objective>

`Status:` <one or two sentences: where it stands>

`Related plans:` <one sentence: what it builds on>

`Needs from you:` <what the user has to decide or do>
```

- `Plan:` is followed by the plan's slug.
- `Summary:` is the objective in one sentence: what the plan delivers and for whom, in plain
  words.
- `Status:` says where it stands, e.g. "In progress: 12 of 20 tasks done, Phase 3 (frontend) is
  underway, nothing blocked." Say whether the work is committed, on this branch only, or merged,
  and how the finished tasks were verified when it falls short of what the change needs, e.g.
  "two of them checked only by unit tests, not in the browser". A ✅ is a claim; the Work Log
  and the task's Verification say what backs it.
- `Related plans:` says what the plan builds on or follows from: a parent or sibling plan by
  slug, and a recent PR by number and what it did. If there are none, write "Standalone; no
  recent related plan or PR."

`Needs from you:` is one line saying what the user needs to do, in priority order, pointing to
where each item is explained below:

> `Needs from you:` 2 open questions (below) and 1 action: approve the infrastructure change for
> Task 1.4 (add the storage bucket). Also, Task 2.3 (admin check) is marked ✅ but the code
> doesn't do it.

- Count the open questions from Layer 6 and the actions, from the plan's open blockers and Layer 4, that only the user
  can take. Name a filed one by its B number.
- Put a contradiction between the plan and the code here too, since the reader may already be
  relying on the plan. Explain it in the layer where it belongs.
- If nothing is needed, say so: "`Needs from you:` nothing yet; your choices are at the end."

### Layer 2: Phases

| #   | Phase | What it does | Done |
|-----|-------|--------------|------|

- One row per phase, in plan order. **What it does** is one short clause.
- **Done** is `X/Y`, with skipped or blocked tasks noted, e.g. `4/6 (1 skipped)` or `2/5, 🚫 2.3`.
- Below the table, one line naming the next task by the next-task rule (Task priority and
  placement, above), by ID and name, e.g. "Next: Task 3.2 (suggestion dropdown)." Take it from
  `gad tasks next <plan> --dry-run` (without `--dry-run` it saves status updates). If that task builds a UI change or a migration that has no mockup or
  sketch yet (Step 2.7), name the draft as the next step instead.

### Layer 3: Preflight

**Scope of change.** Check every area below, but give a row only to the ones the plan really
changes. **Never add a row for an area with no changes or only comment changes.** List those
areas on one line directly under the table instead, e.g. "No changes: Backend: background jobs,
CLI, Config, New dependencies, Cloud / infra, CI/CD".

| Area               | What                                                          |
|--------------------|---------------------------------------------------------------|
| Backend: API       | `GET /api/search/suggest` (public), Task 2.1                  |
| Frontend           | Search box: suggestion dropdown, Tasks 3.1–3.3                |
| Database / storage | Reads only: products table; no writes, no migration           |

- The areas: Backend: API, Backend: background jobs, Frontend, CLI, Database / storage, Config,
  New dependencies, Cloud / infra, CI/CD. Leave an area out only after checking it.
- **What** starts with "Reads only:" for a database the plan reads but doesn't write, and with
  "Unclear:" when the plan is silent but the design suggests the area might change; say why.
- **What** names the concrete thing (endpoint, page and route, job, table, key, package)
  and the task ID. Keep it to one line.
- **Backfill scripts.** When the design needs a backfill script, give it its own row right
  after Database / storage, named `Database: backfill`: what it fills, roughly how many rows,
  and the task that writes it, e.g. "Fills `normalized_name` on about 2M existing `products`
  rows, Task 1.3 (backfill normalized names)". Count the backfills the design implies but
  doesn't say: a new column existing rows need filled, data moved between tables, or a new table
  that must start populated. One with no task starts with "Unclear:", and gets a What next row to
  add it. Only list it: the script isn't written yet, so don't review how it should be built.

**Watch list.** The parts the reader cares most about. Give each one the plan touches its own
short bullet group; list the ones it doesn't in a footnote line the same way, e.g.
*Not touched: third-party interfaces.* Flag where the plan doesn't say.

- **Migrations and persistence**: which tables, columns and indexes change; whether each change
  is additive or destructive, and reversible; whether it locks or rewrites a large table on a
  live database; whether the deploy order is safe (expand first, drop only after the code stops
  using it); and for a backfill, how many rows, how long it runs, and whether it can resume and
  be rerun safely.
- **Third-party interfaces**: which external APIs, webhooks or services it calls or receives;
  how it authenticates and verifies them; rate limits and quotas; what happens when the service
  is slow or down (timeouts, retries); and what data leaves the system.

**Mockups and migration sketches.** UI and schema changes get drafted before they're built, so the
user can change the design while it's still cheap. Mockup and migration tasks are High priority, in
an inserted phase right before the first phase with an open task that needs them (Task priority
and placement, above):

- **UI mockup**: a standalone HTML page or a design artifact, one per surface, with static sample data, attached to the
  plan in gad (`gad artifacts create`, kind `mock`). If the project has mockup conventions (check AGENTS.md or
  CLAUDE.md), follow them.
- **Migration sketch**: the actual code in the project's migration framework: the migration (create or alter table,
  indexes, and the down step where it can't reverse itself), the model or schema changes, and, if a backfill is needed,
  its outline. Attach it to the plan as text (`gad artifacts create`, kind `task_doc`, with `text`), tied to the task
  that writes the migration, whose Design names its label. It's for review, not a file in the repo.

Using Step 2.7, give one bullet per UI surface and per migration:

- **Drafted**: the mockup or sketch task by ID and name, or the artifact by its label or URL. Say so if it's only in
  the plan's text and isn't an artifact, and give the `gad artifacts create` command that attaches it.
- **No mockup** or **No sketch**: one is needed. It gets a What next row and an Update Tasks
  option (Layers 7 and 8).
- **Built already**: the task that builds it is ✅ or ⌛, so a draft now would only document
  what exists. Say so, and don't recommend one.

If the plan has no UI or schema changes, write one line instead: *No UI or schema changes, no
mockups or migration sketches needed.*

### Layer 4: Risks and gotchas

A pass over the design for what could go wrong in security or in rollout. Report only real
risks for this plan, most serious first, at most about six rows. List the checklist themes below
that turned up nothing in one footnote line under the table, e.g. *Checked, no risk found:
secrets, LLM calls, cloud permissions, migrations on a live database.* If nothing turned up at
all, skip the table and write only that line.

| #   | Kind | Where | Risk | Handled? |
|-----|------|-------|------|----------|

- **Kind** is `Security` or `Rollout`. **Where** is the task ID or file.
- **Risk** is one plain sentence: what goes wrong and who it hurts.
- **Handled?** is `Yes: <how>`, `Partly: <gap>`, `No`, or `Needs you: <action>` when the fix
  depends on a step only the user can take: an infrastructure change, a secret or config value
  in production, a merge or deploy, a CLI release, a setting in an external service's console, a
  login, real spend. Say which environment (staging, production, or both). Each `Needs you` row
  counts toward the `Needs from you:` line.

Check every theme:

- **Security**: authentication and authorization on every new endpoint, job and page, scoped to
  the right user, team or tenant; input validation and injection; secrets (where they live, never
  in code or logs); data sent to third parties, including LLM calls (what's sent, prompt
  injection from user content); cloud permissions (least privilege, nothing made public by
  accident); new dependencies (maintained, trusted).
- **Rollout**: deploy order (migration before the code that reads it, old code still working
  during the deploy); a feature flag or staged rollout for user-facing changes; compatibility with
  clients or CLI versions already out there; long-running jobs against timeouts and restarts;
  migrations on a live database; the rollback path; steps only the user can take.

### Layer 5: Privacy audit

What a privacy-minded user of the product would want to know about this change. Give a row only
to the questions where the plan changes something or leaves a gap. Put the questions where
nothing changes in one footnote line under the table, e.g. *No change: third parties, masking,
logs, telling users.* If the plan doesn't touch user data at all, skip the table and say so in
one line.

| Question | Answer | Where |
|----------|--------|-------|

Check every question, each as a row or in the footnote:

- **New data**: does it collect or store new personal or sensitive data, and does it respect any
  privacy setting or opt-out the product offers?
- **Who sees it**: which users, roles or staff can see it?
- **Where it goes**: third parties, analytics, other systems?
- **Masking**: is it minimized, redacted or aggregated where full detail isn't needed?
- **Logs**: does it end up in logs, error reports or traces?
- **Retention and deletion**: how long is it kept, and is it deleted when the user or their
  account is?
- **Telling users**: does the privacy policy, a setting or the UI need to say something new?

### Layer 6: Open design questions

The decisions this plan still needs from the user: ones the plan lists as open, plus ones you
found that it doesn't mention (an "Unclear:" scope row, a risk marked `No`, a privacy gap).
Filed ones come from `gad blockers list <plan> --open --kind user`; give each its B number.
Number the list. At most about four; mention any others in one line.

Lead each one with the question itself as a highlighted label: a short question in inline code,
so a reader skimming the colored labels gets every decision without reading the rest. Then the
details as sub-bullets, written for a reader who has no context:

```markdown
1. `Do other shoppers' searches feed the suggestions?`
   - **Background:** Suggestions can come from product names only, or also from what other shoppers typed, which surfaces popular searches but can repeat something private.
   - **Options:** A: product names only (safe, misses popular phrasings). B: also queries typed by at least 20 different shoppers (popular phrasings, small leak risk).
   - **Recommendation:** B, because the threshold keeps one person's query from showing up.
   - **Affects:** Task 1.2 (popular queries job); undecided, the job can't be written.
```

- **The question** fits on one line, about ten words, and can be answered by choosing an option.
  Keep the detail out of it.
- **Background**: one or two sentences on what the thing is and why the question comes up.
  Define any term they may not know, such as "expand/contract", "debounce" or "soft delete", in
  plain words.
- **Options**, each with what it costs or risks, lettered A, B, C.
- **Recommendation**, with the reason.
- **Affects**: the tasks the answer blocks or changes, by ID and name, and what goes wrong if it
  isn't decided.

Number them so the user can answer "1: B, 2: wait".

### Layer 7: What next

The tasks you'd do first, in order, as a table, followed by one sentence on why this order (for
example: unblock other tasks first, land the migration before the code that reads it, do the
risky part while there's time to change course):

| Order | Task ID | Task name | What it involves | Waiting on |
|-------|---------|-----------|------------------|------------|

- **Order** follows the next-task rule (Task priority and placement, above): in-progress work
  first unless it's waiting on something, then open tasks Highest first, from any phase,
  then High, Medium, Low and Lowest. A task waiting on another task, the user, a review or a date comes after the
  work it waits for.
- **Waiting on** is `Me` (nothing blocks it), `You: question 2` or `You: <action>`, or another
  task by ID and name.
- Include recommended steps the plan doesn't have yet, such as the fix for a risk marked `No`.
  They get `—` as their ID and a description as their name; never invent an ID. These are what
  **Update Tasks** adds to the plan.
- Each **No mockup** item gets its own `—` row, `Mock up <surface>`, and each **No sketch**
  item one named `Sketch the <table> migration`. Order each row before the tasks that build
  that surface or write that migration, whose **Waiting on** names it.

### Layer 8: Your choices

The options, numbered straight through so the user can answer with one number, under these four
labels in this order and with this exact wording. Each label is a top-level bullet in inline code,
so it gets the same highlight as the labels at the top; each option is a sub-bullet under it,
one per line. Escape the period after each number (`- 1\. The backfill`): an unescaped `- 1.`
is read as a bullet holding a separate numbered list, which the terminal draws as an empty
bullet line followed by the item renumbered as `i.`, `ii.`:

```markdown
- `Elaborate`
  - 1\. The backfill and the job timeout
  - 2\. How suggestions are ranked, Task 2.1 (suggestions endpoint)
- `Research`
  - 3\. How many distinct queries a busy day produces
  - Anything else you want me to look into?
- `Implementation`
  - 4\. Start on the What next table, from step 1
- `Update Tasks`
  - 5\. Add "Filter personal data from suggestions" as Task 2B.2 (Medium), in a new Phase 2B before Phase 3
```

1. **Elaborate**: 3 to 5 areas to go deeper on, picked from this plan: the riskiest item on the
   watch list, a risk marked `No` or `Partly`, a phase that's underway.
2. **Research**: ambiguous topics you could look into, such as how existing code behaves, what a
   third-party API allows, or what the data looks like. Ask whether there are others.
3. **Implementation**: start on the What next table, in its order. Say which open questions must
   be answered first.
4. **Update Tasks**: add the What next rows marked `—` to the plan as tasks, naming them, via
   `/update-tasks` (Step 6). When the audit found any **No mockup** or **No sketch** items, the
   first sub-bullet tells the user the feature changes UI or the schema with no draft yet, and
   offers to add a High-priority task for each one, naming them all: "The plan changes 2 screens
   and 1 table with nothing drafted yet: add a High-priority task for each in a new Phase 2B,
   before Phase 3 (Mock up the suggestion dropdown, Mock up the no-results state, Sketch the
   `search_queries` migration)". If every step is already a task, its one sub-bullet is "Nothing
   to add; every step is already in the plan."

End with a short question asking which they want.

Don't mention in the briefing that research requests get added to the plan (Step 5 does that).

## Step 4: Drill-downs

When the user picks an area, or asks any follow-up about the plan, answer in the same layers
rather than freeform:

Open with a heading naming the topic, then:

1. **One or two sentences** that answer the question directly.
2. **A table or short list** one level deeper: the pieces, options, or steps, with task IDs and
   file paths.
3. **Detail only where it's needed**: a code excerpt, a data shape, an error message, kept short.
   Explain an error in plain words first, then quote it exactly in code formatting.

Then offer the next two or three drill-downs. Read the code when the plan isn't enough to answer,
and say when you're reporting the code rather than the plan. If the plan and the code disagree,
say so plainly: that is a finding the reviewer needs.

## Step 5: Research requests

When the user asks you to research a topic, record it in the plan before you start, so the open
question is tracked. Run each write with `--dry-run` first.

1. **Task**: add it with `gad tasks create` (`gad phases create` first if it needs a new phase), placed by the rule
   (Task priority and placement, above), with the brief comment `Research (reviewer): <question>`. It's High when the
   answer affects another task in this plan, and Low (an exploration) when it doesn't. Its **Design** states the
   question and why it matters; its **Verification** is "the answer is recorded in this plan and the user has seen it".
2. **Start it**: `gad tasks start <plan>:<task>`, and follow what it prints.
3. **Work Log**: with `gad notes create <plan>`, add an entry for the task saying the user opened
   the question during a plan review, with today's date.

A question only the user can answer is a blocker instead, not a task. File it with `gad blockers create` as "Questions
and actions" in `/plan-create`'s `plan-conventions.md` says, so that they can also answer it in `gad serve`.

Then do the research and report it in the Step 4 layers, and close the task:
`gad tasks finish <plan>:<task> --no-code --log "<answer>"`. A long answer also goes in the plan as an artifact
(`gad artifacts create`, with `text`). If the answer changes the design or other tasks, say so and ask before changing
them.

## Step 6: Update Tasks

When the user picks **Update Tasks**, hand the recommended steps the plan doesn't cover (the `—`
rows in What next) to the `/update-tasks` skill. It owns their priority and where they go (Task
priority and placement, above), the Task Breakdown and Work Log entries, and the check that they
can run where they land. Pass the plan's slug and one item per `—` row, each with its source:

```text
Skill(skill="update-tasks", args="plan=<plan slug> source=\"plan review\" items:
1. <step name>: <what it involves> (from risk 1, suggestions can expose personal data)
2. ...")
```

Name mockup and sketch items as mockups and migrations, so `/update-tasks` makes them High
priority and places them by the same rule:

```text
Skill(skill="update-tasks", args="plan=<plan slug> source=\"plan review\" items:
1. Mock up the suggestion dropdown: an HTML page attached to the plan as a mock artifact, before Task 3.1 (suggestion dropdown) (from the design-first audit)
2. Sketch the search_queries migration: migration and model code attached to the plan as a task_doc artifact, before Task 1.1 (search queries table) (from the design-first audit)
3. ...")
```

When it's done, show the What next table again with the new IDs in place of `—`, and the
sequencing decisions `/update-tasks` raised, if any.

If the user picks **Implementation**, the review is over: work the plan in the What next order, with
`gad tasks start` before each task, following what it prints.

## Writing rules

- **Name tasks with ID and short name**, every time: "Task 2.5 (rank by popularity)". Copy both
  from the Task List; don't number from memory or invent IDs.
- **Tasks in another plan also get the plan**, because IDs repeat across plans: "Task 2.1 (add
  the products index) in `2026-10-12-catalog-cleanup`".
- **Plans get their slug**, the main plan and every related one.
- **Every other identifier says what it is**: files by repo-relative path, "PR #214 (added the
  product name index)", "deploy run `4821` (the staging rollout)".
- **If you can't find a plan, task or PR, say so.** A guessed reference is worse than none.
- **Plain words.** Define a term the first time if it's unavoidable. Don't use labels from the
  plan's work log without explaining them.
- **Stay faithful.** Don't round "should work" up to "verified", or hide a 🚫 or a ⏩. If the
  Task List says ✅ but the Work Log records a failure, report both, and flag it in the
  `Needs from you:` line.
- **Don't invent risks to fill a table.** An empty layer with "None found" and what you checked
  is more useful than a padded one.
- **Align table columns** so the column markers line up.

## Example

Invented, to show the shape and length.

```markdown
## Plan review

`Plan:` 2026-11-03-search-autocomplete

`Summary:` This plan adds autocomplete suggestions to the product search box of a web store, behind a feature flag, so shoppers find products with fewer keystrokes.

`Status:` In progress: 6 of 11 tasks are done and committed on this branch, with the backend finished and the frontend next. The backend tasks were checked with unit tests only, not against production-sized data.

`Related plans:` It builds on PR #214 (added the product name index), which the suggestions query uses; no parent plan.

`Needs from you:` 2 open questions (below) and 1 action: create the `search_autocomplete` flag in staging and production (risk 3). Also, Task 2.2 (popular queries in suggestions) is marked ✅, but it returns any query, including ones that contain email addresses (risk 1).

## Phases

| #   | Phase           | What it does                                   | Done |
|-----|-----------------|------------------------------------------------|------|
| 1   | Data            | Store search queries and count popular ones    | 3/3  |
| 2   | Backend API     | Endpoint that returns the top 10 suggestions   | 3/3  |
| 3   | Frontend        | Suggestion dropdown in the search box          | 0/3  |
| 4   | Verify and docs | Browser check, load test, feature doc          | 0/2  |

Next: Mock up the suggestion dropdown (not a task yet; see What next).

## Scope of change

| Area                     | What                                                                  |
|--------------------------|-----------------------------------------------------------------------|
| Backend: API             | `GET /api/search/suggest` (public), Task 2.1 (suggestions endpoint)   |
| Backend: background jobs | Nightly `PopularQueries` job, Task 1.2 (popular queries job)          |
| Frontend                 | Search box on every page: new dropdown, Tasks 3.1–3.3                 |
| Database / storage       | New `search_queries` table, Task 1.1 (search queries table)           |
| Database: backfill       | Fills the new table from about 3M logged searches, Task 1.3           |
| Config                   | `search_autocomplete` feature flag, off by default, Task 2.3          |

No changes: CLI, New dependencies, Cloud / infra, CI/CD.

**Watch list**

- **Migrations and persistence:** new table `search_queries` (one row per normalized query with a count, indexed on the query prefix). Additive and reversible. The backfill in Task 1.3 (backfill past searches) replays about 3M logged searches; the plan doesn't say how long it runs.
- **Third-party interfaces:** none new. The suggestions endpoint is public, so it needs the same rate limit as the search endpoint; the plan doesn't say whether it has one.

**Mockups and migration sketches**

- **No mockup:** the suggestion dropdown and its no-results state, Tasks 3.1–3.3. Phases 1 and 2 are done, so the mockup goes in a new Phase 2B, before Phase 3.
- **Built already:** the `search_queries` table, Task 1.1 (search queries table) is ✅.

## Risks and gotchas

| #   | Kind     | Where    | Risk                                                                                                  | Handled?                                                   |
|-----|----------|----------|-------------------------------------------------------------------------------------------------------|------------------------------------------------------------|
| 1   | Security | Task 2.2 | A query one shopper typed, such as their email address, can show up as a suggestion for everyone      | No                                                         |
| 2   | Rollout  | Task 1.3 | The backfill can run past the job runner's 30-minute timeout and restart from the beginning           | Partly: batches, but no saved cursor                       |
| 3   | Rollout  | Task 2.3 | Until the flag exists in each environment, the dropdown never shows and the end-to-end tests skip it  | Needs you: create the flag, staging and production         |

*Checked, no risk found: inputs (query is parameterized), secrets, LLM calls, cloud permissions, rollback.*

## Privacy audit

| Question                      | Answer                                                   | Where    |
|-------------------------------|----------------------------------------------------------|----------|
| New data stored?              | Normalized search queries with counts; no shopper IDs    | Task 1.1 |
| Who sees it?                  | Every visitor, through the suggestions                   | Task 2.2 |
| Deleted when a shopper asks?  | Not addressed; queries aren't linked to accounts         | —        |

*No change: third parties, masking, logs, telling users.*

## Open design questions

1. `Do other shoppers' searches feed the suggestions?`
   - **Background:** Suggestions can come from product names only, or also from what other shoppers typed, which surfaces popular searches but can repeat something private.
   - **Options:** A: product names only (safe, misses popular phrasings). B: also queries typed by at least 20 different shoppers (popular phrasings, small leak risk).
   - **Recommendation:** B, because the threshold keeps one person's query from showing up.
   - **Affects:** Task 2.2 (popular queries in suggestions); undecided, risk 1 stays open.
2. `Show suggestions to signed-out visitors?`
   - **Background:** Signed-out traffic is most of the load, and the endpoint is public.
   - **Options:** A: everyone (more load, more benefit). B: signed-in shoppers only (lighter, most visitors miss out).
   - **Recommendation:** A, once the endpoint has the search endpoint's rate limit.
   - **Affects:** Task 2.1 (suggestions endpoint) and Task 3.1 (suggestion dropdown).

## What next

| Order | Task ID | Task name                               | What it involves                                | Waiting on                         |
|-------|---------|-----------------------------------------|-------------------------------------------------|------------------------------------|
| 1     | —       | Mock up the suggestion dropdown         | HTML page: dropdown, highlighting, no results   | Me                                 |
| 2     | —       | Filter personal data from suggestions   | Drop queries that look like emails or phones    | Me                                 |
| 3     | 3.1     | Suggestion dropdown                     | Dropdown, loading and error states              | Mock up the suggestion dropdown    |
| 4     | 3.3     | No-results state                        | Message when nothing matches                    | Task 3.1 (suggestion dropdown)     |
| 5     | 3.2     | Keyboard navigation                     | Arrow keys, Enter and Escape in the dropdown    | You: questions 1 and 2             |

The mockup goes first because it's High priority and the layout can still change cheaply; the privacy fix comes next because the endpoint is already committed and the dropdown calls it; keyboard navigation waits for your answers because both questions change what the dropdown shows.

## Your choices

- `Elaborate`
  - 1\. The backfill and the job timeout
  - 2\. How suggestions are ranked (popularity or recency), Task 2.1 (suggestions endpoint)
- `Research`
  - 3\. How many queries contain an email address or phone number
  - 4\. How many distinct queries a busy day produces
  - Anything else you want me to look into?
- `Implementation`
  - 5\. Start on the What next table, from step 1; questions 1 and 2 need answers before Task 3.2 (keyboard navigation)
- `Update Tasks`
  - 6\. The dropdown changes the search box and has no mockup yet: add "Mock up the suggestion dropdown" as Task 2B.1 (High), in a new Phase 2B before Phase 3
  - 7\. Add "Filter personal data from suggestions" as Task 2B.2 (Medium), ahead of the end because the dropdown in Phase 3 calls that endpoint (Brief comments: `Before 3.1`; Task 3.1's get `Waits on 2B.2`)

Which would you like?
```
