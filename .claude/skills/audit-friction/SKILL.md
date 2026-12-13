---
name: audit-friction
description: Recurring audit of the friction between the user and the agents that write to gad. Reads the questions, actions and requests that the user sent back, dropped, cancelled or had to answer twice since the last audit, with their whole threads, and sorts them into a fixed list of frictions (unclear questions, text in a comment that belongs in a body, duplicate questions, needless approvals, and so on). Traces each one to its cause in gad's prompts, checks or skills, says whether the running version already fixes it and whether the last audit's fixes worked, and ends with ranked fixes to choose from. Changes nothing in gad or the code; it only saves its report. Use when the user types /audit-friction, or asks "what friction have we had?", "review the recent rejections", "why do agents keep asking me this?", or "did the fixes help?".
argument-hint: "[since-date]"
allowed-tools: Bash, Read, Grep, Glob, Write
---

# Audit friction

The user's judgement is the scarce resource, and each send-back, drop or repeated answer spent some of it on nothing.
Find where it went, why, and what change to gad would stop it. The audit recurs, so the same counts and the same names
for the frictions are used each time.

- **Change nothing.** Don't answer, reword, drop or file blockers, make requests, or edit code. The only file to write
  is the report (Step 6). Fixes wait for the user's choice.
- **The user's own words are the evidence.** Quote them. An agent's account of why something went wrong is a lead, not
  a finding.
- **Say what isn't known.** When nothing records why the user cancelled something, write "no reason recorded", and
  mark your explanation as a guess.

`collect.py`, beside this file, needs python3 and reads the database without writing to it. Without python3, list the
blockers with `gad blockers list` and read their threads with `gad blockers get`, and sort them by hand. It reads the tables directly, since no gad
command lists comments across plans: when it fails on a missing column, fix the script to match
`docs/guidelines/schema.md` and the migrations, and say so in the report.

## Step 1: Set the period

Reports are kept in `~/.config/gad/friction/<YYYY-MM-DD>.md`, outside git, since they quote plans of every repo.

1. Read the newest report there. Its `Period:` line says where it stopped, its `Counts` are the baseline, and its
   frictions and fixes are what Step 5 checks.
2. The new period starts where that one ended, or at the date the user gave. With neither, take the last 14 days.
3. Under about 10 send-backs and drops in the period, say that it's a small sample, and don't read trends into it.

## Step 2: Collect

```sh
F=<folder of this file>/collect.py                     # .claude/skills/audit-friction here, or under ~ when it's installed there
python3 $F counts   --since <start> --until <end>     # the numbers, and the blockers behind each
python3 $F threads  --since <start> --until <end>     # those blockers in full; --only sent_back,dropped for some
python3 $F replies  --since <start> --until <end>     # agent replies that may name an edit nobody made
python3 $F requests --since <start> --until <end>     # each request, its drafts and how it ended
gad config show                                       # db.path, when it isn't the default: pass it with --db
```

The user's own comments and answers are the actor `user`, as the page writes them. If yours are recorded under another
name (`identity.actor` in `gad config show`), add `--user <name>` to each command.

Give `--until` the current time in UTC, so that the next audit starts there. Run `counts` for the previous period too
when there's no report to compare with.

**Read every thread that was sent back, dropped, or answered again**, from the question as filed to the last comment.
When the output is too long for one read, go through it in parts with `--only`. Don't sort from titles.

## Step 3: Sort into frictions

Use these names, so that reports compare. Add one when nothing fits, and say that it's new.

| Friction | What counts | Where to look |
|---|---|---|
| Unclear question | Sent back because of undefined terms, or options that can't be picked as written | `sent_back` |
| Wrong premise | The question rests on something the user already corrected, or leaves out the option they want | `sent_back`, outcomes that start "New option" |
| Nothing to look at | No link, no URL yet, or a mockup that doesn't show what's asked | `sent_back`, `answered_again` |
| Empty or missing body | Filed with only a title, or with its options in a comment | `empty_body` |
| Several decisions in one | One answer can't settle it | `many_decisions` |
| Rewrite left in a comment | A reply explains the question well, and the question stays as it was | `sent_back` threads |
| Edit left in a comment | A reply says a task, plan or blocker is out of date, and changes nothing | `replies` |
| Duplicate question | The same decision asked twice, in any words | `near_duplicate`, `dropped` |
| Needless approval | An agent could decide it, or the user or the plan had already said it; also several asks for one small change | `threads`, kind `proposed`, requests by `agent` |
| Asked too early | The work it's about doesn't exist yet | actions in `answered_again` |
| No reply | The user commented, got nothing, and wrote again | `no_reply` |
| Reply in the wrong place | Answered in the body when they wanted the thread, or the reverse | `sent_back` |
| Review not used | A request whose drafts were never applied | `requests` |
| Noise | Tests, logs or repeated notes in the inbox or the threads | `repeated_text`, `dropped` |

- **The lists are candidates.** `near_duplicate` is only two follow-ups filed close together, and `replies` matches
  words: read each one, and count what holds. When you didn't check them all, write "at least".
- **Give each send-back one main friction**, so that they add up to the total. A thread can count under others too.
- **Not every drop is friction.** Work that was deferred or overtaken by events is normal. Leave it out, and say how
  many you left out.
- **Count asks per outcome:** for the most expensive change in the period, list every question, action and approval it
  took.
- **Note who filed it:** `gad run` (an agent that gad started with `claude -p`) or `session` (any other). It decides
  where the fix goes: a prompt in gad's own code (`go/api/`) reaches only the first, while a check in gad or a rule in a skill reaches
  both.

## Step 4: Find the causes

Look for what made the agent do it, and read that code or text at HEAD rather than going by memory or the last report.
The table names files of gad's own source: use it when this checkout is gad's (it has `go/api/`). In any other
project, read the rules the agents had instead: its `AGENTS.md` or `CLAUDE.md`, the skills installed (`move-on`,
`plan-create`) and `gad help`.


| What | Where |
|---|---|
| Prompts of gad's own runs | `go/api/`: `clarify.go`, `review.go`, `other.go`, `checks.go`, `conversation.go`, `replychanges.go` |
| What the second agent looks for before the user sees it | `go/api/reviewer_prompt.go` |
| What an agent may change without asking | `go/internal/store/tiers.go` (`Corrects` is the one kind made without asking) |
| What gad checks when a blocker is filed | `CheckQuestion` in `go/internal/mdplan/questioncheck.go` |
| How to write a question | `go/internal/mdplan/question_rules.md`, `.claude/skills/plan-create/plan-conventions.md` |
| When sessions ask | `AGENTS.md`, and the skills `move-on` and `plan-create` |

- **Compare with the version that's running**, not only with `main`: `gad daemon status` gives it, `git log
  v<version>` what's in it. A merged fix that isn't released or installed hasn't fixed anything yet.
- **Split the evidence at the release.** Friction from before a fix went live says nothing about the fix. Say how much
  evidence there is since.
- **Look for instructions that contradict each other**, and for fixes that caused the opposite friction: `git log
  -S'<phrase>' -- <file>` finds the change that brought a rule in, and its message says why.
- **Look for the user asking for opposite things** at different times. Show both quotes, and propose what meets both.

## Step 5: Check the last audit

For each friction and chosen fix in the last report: was the fix made (commit, PR or plan), is it running, and did the
friction go down? Compare rates, such as send-backs per question filed, since periods differ in length. Give each a
verdict: `Fixed`, `Better`, `Same`, `Worse`, `Not started` or `Too early`. Put a fix that didn't work first in the
report.

## Step 6: Report

Follow `docs/guidelines/agent-communication-style.md`. Keep it to about a screen and a half; the detail goes in the
saved report.

```markdown
`Goal:` <one sentence>
`Period:` <start> to <end> UTC, gad <version>
`Needs from you:` pick what to fix (choices at the end)

**Main findings**                  ← at most three, the surprising ones first

## Since the last audit

| Friction or fix | Last time | Now | Verdict |                         ← left out of a first audit

## Inventory

| # | Friction | Evidence | Cause | In <version> |                       ← most costly to the user first

## Worth knowing

<what the table can't hold: opposite wishes, how often the recommendation was picked, what isn't known>

## Your choices

<fixes, each with the rows it covers, recommendation first; then "write a plan for these" with /plan-create>
```

- **Rank by what it cost the user**: rounds of back-and-forth first, then work held up, then noise.
- **Prefer a fix in gad** (a check, a default, a prompt) over another rule for agents to remember, and one that covers
  sessions and gad's runs alike.
- **Say what a fix undoes**, when it loosens or reverses something the user decided, with that decision's ID.
- **Read each open blocker again** (`gad blockers get <plan>:<B>`) before mentioning it.

Then save the report to `~/.config/gad/friction/<YYYY-MM-DD>.md` (`mkdir -p` the folder; add `-2` for a second one
that day): the `Period:` line with exact times, a `Counts` section with the top part of `collect.py counts`, the
message as sent, and under each friction the blockers it counts. When the user picks fixes, add a `Chosen:` line to it
with what they picked and the plan or commit it went to, so that the next audit can check it. Never put secrets in it,
and never commit it.
