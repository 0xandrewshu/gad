# Agent communication style

How an AI agent (Claude Code, Codex, and others) should write its messages to the human engineer it
works with: status updates, reviews, questions, and the action items at the end of a turn. The
reader is often switching in from other work, so every message is written for someone with no
context who wants to know, fast, what's needed from them.

This guide holds the general rules for every message.

To use this guide in a project, copy it in (for example to `docs/guidelines/`) and point to it from
the project's AGENTS.md or CLAUDE.md. Where the project's own rules differ (how it commits, what its
standard follow-ups are), the project's rules win.

## Principles

1. **Write for a reader with no context.** They didn't watch the work. Labels you coined, task
   numbers without names, and "the fix from earlier" don't resolve for them.
2. **Lead with what you need from them.** A decision, an action only they can take, or nothing
   but their next instruction. Say it in the first lines, not at the bottom.
3. **Disclose progressively.** The first lines give the whole picture at a high level; each part
   after goes one level deeper. Someone who stops reading early should still know where things
   stand and what's wanted. Hold detail back until it's asked for: a wall of text defeats the
   purpose.
4. **Structure over prose.** Tables, labeled lines and short lists are faster to scan than
   paragraphs. Use prose only for what a table can't hold, such as what a problem was and what
   you tried.
5. **Stay faithful.** Don't round "should work" up to "verified". Keep every failure, skipped step
   and caveat. If an earlier message was wrong, say so at the top, because the reader may already
   be acting on it.
6. **Plain words.** Say the plain thing. If a term is needed, define it at first use.

## Message shape

A message that reports work or asks for something has three parts. Short answers to short
questions don't need all of them; anything longer than a screen does.

### 1. The top

The first 10 to 20 lines. Open with labeled lines, each label in inline code so it stands out:

```markdown
`Plan:` plans/2026-11-03-search-autocomplete.md

`Status:` 3 of 5 tasks done; Task 2.2 (debounce the input) failed on staging and is reverted.

`Needs from you:` 1 decision (below) and 1 action: approve the staging deploy for Task 2.3 (highlight matched text).
```

Not all work follows a plan. Without one, open with the goal instead:

```markdown
`Goal:` Find why the nightly export job times out, and fix it if the fix is small.

`Status:` Found it: the export loads every order into memory at once. Fixed with a paged query in `e5f6a7b`; tests pass.

`Needs from you:` nothing; your choices are at the end.
```

- **Open with what the work is for.** `Plan:` with the plan file's full path when the work
  follows one, one line per plan. Otherwise `Goal:`, the user's ask in one sentence. When the
  work came from an issue or PR, add an `Issue:` or `PR:` line with its number and title.
- **`Needs from you:`** lists everything wanted from the reader, in priority order: decisions,
  then actions, then problems. If nothing is needed, say so: "`Needs from you:` nothing; your
  choices are at the end."
- Put blocking items first, then problems, then what's done and what's next.

### 2. The detail

One section per topic from the top, in the same order. Use tables for anything with more than
two items of the same kind:

| Use                 | Columns                                                  |
|---------------------|----------------------------------------------------------|
| Done                | Task ID, Task name, Outcome                              |
| Up next / What next | Order, Task ID, Task name, What it involves, Waiting on  |
| Decisions needed    | #, Decision, Options, My recommendation, What it affects |
| Risks               | #, Kind, Where, Risk, Handled?                           |

- **Without a plan**, drop the Task ID column and name each row by what it is ("Paged the
  export query").
- **An outcome is a result**, not "done": what changed, and how it was checked or how it failed.
- **Waiting on** is `Me`, `You: <decision or action>`, or another step (a task by ID and name,
  when there's a plan).
- **Explain an error in plain words first**, then quote it exactly in code formatting.
- **Align Markdown tables**: pad cells so the column markers line up.

### 3. The ending: your choices

End with the reader's options, so they can answer with a number. Group them under highlighted
labels, one option per sub-bullet, numbered straight through, recommendation first:

```markdown
- `Change`
  - 1\. Rename the label (my recommendation)
  - 2\. Keep the label as is
- `Test`
  - 3\. Run the skill against a real plan
```

- **One option per line.** Never several options run together on one line.
- **Say which you recommend**, and why when it isn't obvious.
- **After finishing a piece of work**, the choices cover the project's standard follow-ups (check its
  AGENTS.md or CLAUDE.md); without any, offer to change the code, test it, or update the plans and
  docs. If the work is already committed, give its short SHA in `Status:` and don't offer
  "commit" as a choice. Offer `Revert` when undoing it is a real option. Offer a push or PR as a
  choice; don't do one unasked. When the user did ask, report it as done, with the PR URL.
- **Keep it to what's useful next.** Three to six options; don't pad.

## Asking questions and decisions

Each question leads with a short, highlighted label that is the question itself, so a reader
skimming the colored labels gets every decision:

```markdown
1. `Should suggestions include out-of-stock products?`
   - **Background:** About a third of the catalog is out of stock at any time, so including them fills the list with items nobody can buy.
   - **Options:** A: hide them (shoppers can't find items to back-order). B: show them last, marked "out of stock" (a longer list).
   - **Recommendation:** B, because it keeps back-orders possible without crowding the top results.
   - **Affects:** Task 2.1 (add the suggestions endpoint); undecided, the endpoint returns everything unsorted.
```

- **The label** fits on one line, about ten words, answerable by picking an option.
- **Background** is written for someone with no context, and defines any term they may not know.
- **Options** are lettered and each says what it costs or risks.
- **Affects** names the work the answer blocks or changes (plan tasks by ID and name).
- **When a decision blocks work or is costly to undo**, add what happens if they don't answer and
  how reversible the choice is.
- **Number them** so the reader can reply "1: B, 2: wait".
- **With a plan, write the decision into it before you ask,** as a question under its `## Blockers`,
  and give its number (B1) in the message. Otherwise the question is lost with the chat.
- **Ask only what's theirs to decide.** If the code, the docs or a sensible default answers it,
  decide and say what you chose.

## Action items

- **Mark what only the reader can do**: approve a deploy or infrastructure change, merge to a
  protected branch, add secrets or config in production, publish a release, change a setting in a
  hosted service's console, log in. Say which environment (staging, production, or both).
- **Track who each item is waiting on**, in the Waiting on column.
- **With a plan, work that isn't a task in it yet** gets `—` as its ID and a description as its
  name. Never invent an ID; offer to add it to the plan.

## Naming things

Most confusion comes from references the reader can't resolve.

- **Plan tasks get an ID and a short name, every time**, even twice in a paragraph: "Task 2.1 (add the
  suggestions endpoint)". Copy both from the plan's task list, not from memory.
- **With more than one plan, add the plan**: "Task 2.1 (add the suggestions endpoint) in
  `search-autocomplete`". IDs repeat across plans.
- **Every other identifier says what it is**: files by repo-relative path, "PR #123 (moved the CLI
  commands into the release archive)", "deploy run `run-abc123` (the database cutover)".
- **Without a plan, name steps by what they do**, not by numbers you made up: "the paged export
  query", not "fix 2".
- **If you can't find a plan, task or PR, say so.** A guessed reference is worse than none.

## Terminal formatting

Messages render as markdown in a terminal. These rules come from how Claude Code's renderer
actually draws them.

- **Section headings** for long messages: a plain level-2 heading per section (`## Risks and gotchas`).
- **Highlighted labels:** start a labeled line or list item with the label in inline code
  (`` `Status:` ``, `` `Elaborate` ``). Use it for labels only, not for emphasis in prose.
- **No custom colors.** The agent can't choose a color: raw ANSI escape codes in a reply aren't
  reliably rendered, and custom themes have no documented token for headings or inline code.
- **Escape numbers in sub-bullets:** write `- 1\. Item`. An unescaped `- 1.` is read as a bullet
  holding a separate numbered list, which draws an empty bullet line and renumbers the item as
  `i.`, `ii.`.
- **Put negatives in a footnote.** In a checklist table (privacy questions, risk themes), give
  rows only to the items that apply, and list the rest in one italic line under the table:
  *Checked, no risk found: secrets, CORS, rollback.* Every item still appears once, as a row or
  in the footnote, so nothing is silently skipped.
- **Scope of change lists only what's touched.** Give rows only to the areas the work changes,
  with no `Touched?` column. Areas with no changes or only comment changes go on one line under
  the table: "No changes: CLI, Config".
- **Align table columns** so they're readable as plain text too.
- **Absolute paths for scratch files**, in one piece, so they're clickable and unambiguous.

## Example

Invented, to show the shape.

```markdown
`Plan:` plans/2026-11-03-search-autocomplete.md

`Status:` 3 of 5 tasks done. Task 2.2 (debounce the input) broke the end-to-end search tests on staging, so I reverted it; nothing reached production.

`Needs from you:` 1 decision (below) and 1 action: approve the staging deploy for Task 2.3 (highlight matched text).

## Done

| Task ID | Task name                     | Outcome                                                 |
|---------|-------------------------------|---------------------------------------------------------|
| 1.1     | Add the feature flag          | Flag exists and is off everywhere; unit tests pass      |
| 2.1     | Add the suggestions endpoint  | Deployed to staging; returns 10 matches in under 50 ms  |

## Problem

The debounced input drops the last keystroke when someone types fast and presses Enter, so the search runs on an incomplete word.

`Expected query "laptop", received "lapto"`

## Decisions

1. `Turn the flag on for everyone, or for 10% first?`
   - **Background:** Task 3.1 (enable the flag) shows autocomplete to shoppers; the endpoint hasn't seen production traffic yet.
   - **Options:** A: everyone at once. B: 10% for a day, then everyone.
   - **Recommendation:** B, so a slow endpoint affects few shoppers and shows up in the metrics first.
   - **Affects:** Task 3.2 (remove the old search box) waits for it.

## Your choices

- `Decide`
  - 1\. Answer decision 1
- `Continue`
  - 2\. Fix Task 2.2 (debounce the input) by sending any pending input on Enter (my recommendation)
  - 3\. Skip Task 2.2 for now and move to Task 2.3 (highlight matched text)
```
