# History

What gad records about every change, and what it does with that record. The commands are in
[the CLI reference](cli.md).

Every command that writes records a change: who ran it (`--actor`, else `$GAD_ACTOR`, else
`unknown`), which command, and every row it created, updated or deleted, with the row as it was
afterward: plans, their sections (Project Background and Agent Instructions, entity `plan_sections`, row
`<plan id>/background`), phases, tasks, Work Log entries (`work_log`), blockers, links, comments and artifacts. Nothing is ever pruned, and a plan's history outlives
the plan.

Each change also records where it was made: the session, the agent (`$AI_AGENT`), the host, the
user (`$USER`) and the working directory, written with `~` for the home directory. So every
command that writes needs a session ID: `--session`, else `$GAD_SESSION`, else
`$CLAUDE_CODE_SESSION_ID`. Without one it exits 2 and saves nothing; reads and `--dry-run`
need none. A person sets `GAD_SESSION=human` once, in their shell profile. A write as `human` is refused
when `$CLAUDE_CODE_SESSION_ID`, `$CLAUDECODE` or `$AI_AGENT` is set, which shows an agent is running the
command; a person working in an agent's terminal unsets it first. That stops a mistake, not an agent
that clears the variables. In Claude Code the
session is found automatically, and gad checks that its transcript,
`~/.claude/projects/*/<id>.jsonl`, exists. Another agent can point `$GAD_TRANSCRIPT` at its
transcript to have it checked. `gad.db` is gitignored, so the host, user and paths stay on
the machine unless the database is copied.

In a git repo, a change also has its **workspace** and the commit checked out. A workspace is one branch, checked out in one
directory of one machine, such as `mac_code-shop-search_feat-search`. gad adds it at the first change made there, and never deletes it. A
renamed branch or a moved folder gives a new one; a new hostname doesn't, since the machine stays the same (below). During a rebase it's the branch being
rebased, and on a detached HEAD there's no branch. What you save on the page has the checkout that `gad serve`
runs in, as it is at that moment. `gad workspaces list` shows the repo's workspaces, last used first (`--all-repos` for every repo's), with the
tasks that were started there and are still in progress, and whether the folder and branch are still there.
They stay in the database, and never go into a plan's markdown.

<a id="machines"></a>
Each change, workspace, run and comment also names its **machine**. The first write from a computer makes
`~/.config/gad/machine.toml`, with the machine's ID and its name from the hostname, and adds the machine to the
database (taking the one an upgrade made for its hostname, if there is one). From then on the ID says which machine
it is, so a hostname that changes with the network doesn't make a new one. Don't copy `machine.toml` to another
computer: the two would be one machine. `gad machines list` shows them, `gad machines update <machine>
'{"title": "Laptop"}'` renames one, and `gad changes list --machine <machine>` shows what was changed on one.

Several machines can share one database through a gad server: see [One server for several machines](servers.md).

```sh
gad tasks update <task-id> '{"status": "completed"}' --actor alice
gad changes list <plan-id>                        # {"changes": [...], "change_items": [...]}
gad changes list --session "$CLAUDE_CODE_SESSION_ID"   # what this session changed, in every plan
gad changes list <plan-id> --host laptop --user me     # also --agent
gad changes list <plan-id> --branch feat/search        # also --commit a1b2c3d
gad changes list --workspace <workspace>               # what was changed there, in every plan
gad changes list --machine <machine>                   # what was changed on that computer, in every plan
gad workspaces list
gad plans render <plan-id> --as-of <change-id>    # the plan right after that change
```

The first write to a database that predates history records every stored row as one `baseline`
change. A write made outside gad (the `sqlite3` shell) is recorded by the next gad command, as a
change of its own with command `outside gad`.

## Working on a task

```sh
gad tasks next 2026-12-01-demo               # what to work on
gad tasks start 2026-12-01-demo:1.2          # {"task", "notes", "artifacts", "waited_on", "plan_instructions", "steps"}
git commit -m "Cache the results"
gad tasks finish 2026-12-01-demo:1.2 --log "Results are cached for 5 minutes. The new test in cache_test.go passes."
```

The rules for working on a task are in what these commands print, so an agent follows them without a plan's file. `finish` needs a
log entry, which becomes a dated bullet under `### Task 1.2` in the Work Log (`--log -` reads it from stdin). It works on a task that
was never started, too.

`finish` records the commit that has the work, so that others can find it: `gad changes list <plan> --commit a1b2c3d`. That's the one
checked out. While the checkout has uncommitted changes, it would be the one before the work, so `finish` is refused. Commit first, name the
commit (`--commit HEAD`, when the changes aren't the task's), or say that the task has no code (`--no-code`, which records no commit).

A finished task stays finished on every branch, though its code may not be on `main` yet. So a task that's completed carries
`worked_in`: when it was finished, the session, host, checkout, branch and commit (`tasks get`, `list`, and the plan's page). One
in progress carries where it was started. `start` lists the tasks that the new one waited on in `waited_on`, with theirs: that's
where the code it builds on is. A task finished before gad kept workspaces and commits shows what there is, and one stored already finished, by an import or a
copy, has no branch or commit: they'd be the store's, not the work's.

Where gad didn't see the work, such as a plan's before it was imported, or a machine's that wasn't connected, you can record
it: `gad tasks update <task> '{"worked_in": {"machine": "build-box", "directory": "~/work/x", "branch": "feat/x",
"at": "2026-11-25"}}'`, on a task in progress or completed. `machine` is a slug or ID from `gad machines list`, `repo` is the
plan's unless given, and `at` (a date or a time) may be left out. The task's `worked_in` then says so, with `"recorded": true`
and no session or commit, and the plan's page counts that checkout and its machine. It's a change like any other, so
`gad changes list` shows who recorded it, and undo takes it back. `null` clears it, and so does a later change of the task's
status, since gad sees the new one. `get`'s output, sent back unchanged, leaves it as it is.

`gad tasks check <task>` says whether a finished task's code reached main, as the checkout it runs in sees it: `main`,
`this_branch`, `other_branch` or `unknown`, with what it looked at. PRs here are squashed, so git is asked whether `main` has a
commit with the changes of the task's branch up to its commit, or up to a later commit of that branch, and then whether
`main`'s files have its changes. Then GitHub (`gh`, unless `--no-github`) for a PR of the branch that merged after the task was
finished. Nothing is fetched, and it changes no task. That the
code arrived doesn't mean that it works.

`gad config init --repo` prints the lines for another repo's `AGENTS.md` that tell agents to work this way.

## Several agents on one plan

An agent says what it starts on before it works: `gad tasks start <plan>:1.2` for a task, or `gad runs start <plan>:B1`
for a question or action whose reply is in review. gad keeps a log of that, with the session and the workspace, and looks
at the last start on the same thing first:

| The last start                                            | What happens                                                     |
|-----------------------------------------------------------|------------------------------------------------------------------|
| There's none, or that work is finished                    | It goes on, and the start is logged                              |
| By the same session                                       | It goes on                                                       |
| By another one, at most 5 minutes ago, not finished       | It's refused, and told to take something else                    |
| By another one, longer ago, not finished                  | It's refused, and told to ask you. `--take-over` is for your yes |

Looking and logging are one transaction, so of two agents that start at once, one is refused. Nothing is assigned: a task is finished when
it's no longer in progress, and a question when it has changed. `gad tasks next` passes over what others have, so an agent that looks for any work asks you only
when nothing else is left.

- **`gad tasks update` with `{"status": "in_progress"}`** is checked the same way. A `sync push` that does it is saved, with a warning.
- **You're never held up,** on the page or with the session `human`.
- **The agents of `gad serve`** are in the log too, also when they end. The page says when another session has a question, and you can
  start another agent on it there.
- **Asking a question again** after you sent it back needs the `updated_at` that the agent read, so that it can't overwrite what another one made of it.

gad can't see an agent that starts without saying so, or tell an agent from its subagents, which have the same session.

```sh
gad runs start 2026-12-01-demo:B1
gad runs list 2026-12-01-demo --unfinished
```

### Waiting for the user's reply

An agent in the user's own session runs `gad inbox wait` in the background. It changes no plan, and writes only that a
session is listening, every 15 seconds, for the page to show. Every second it looks for something queued, in every repo
(`--scope global`, the default) or in this folder's (`--scope repo`, or `--repo`), prints one JSON pointer (its scope, the
item's repo, ids and the commands to read it, none of the user's words) and exits, which wakes the session.
What is queued is a question or an action whose reply is the user's own words and waits for an agent (not an agent's
answer waiting for its review) that no other session has started on without finishing, and a request whose newest
message from the user has no answer. The user's own words are told from an agent's by the answer's comment in the thread,
which the page writes, and so does `gad blockers update` run as the user (`GAD_SESSION=human`). A new request's text is
its body, not a message: gad serve's agents check it, and a listener takes the messages after. `--limit` (default 50 minutes) ends the wait with `{"queued": false}` and exit 5, so a session woken by its end knows from the exit code alone that nothing came, and waits again without reading the output.
The default stays under the hour that an agent's prompt cache lasts, so the wake that renews the wait reads the session from
the cache instead of writing all of it again; a session whose cache lasts only minutes (as it may when a plan's usage runs
over) writes it again at each wake, whatever the limit. A
question is claimed with `gad runs start`; a request has no claim, and the answer is what takes it out of the queue.
When a wait on every repo and one on the item's own repo both run, the repo's own goes first: it runs in a checkout, where
it can do code work. For 2 minutes after a reply, while a listener of its repo was seen in the last 45 seconds, a wait on
every repo leaves it alone; after that, the first `gad runs start` takes it, and the other's start is refused.

## A copy of a plan

Agents all work on one live plan. To try something without changing it ("try Elasticsearch in a copy"), the user asks for a
copy, and an agent makes it:

```sh
gad plans copy 2026-12-01-search 2026-12-01-search-elasticsearch   # --title "…" to name it
```

The copy is an ordinary plan with all of the original under new IDs: phases, tasks with their statuses, notes, blockers, links
and artifacts. A blocker on another plan's task still waits on that task. Its Origin is the original, and `plans list` gives it
`copy_of`. Comments and history stay with the original, and nothing flows between the two afterwards. Every command changes the
plan it names, so agents on the original don't know of the copy.

When the user keeps one, archive the other (`gad plans update <plan> '{"status": "archived"}'`). Archiving warns of the blockers
and links in other plans that still point at it: if the copy goes on, point them at the copy, and carry over what's worth keeping
from the archived one. A change that should have been tried in a copy: copy the plan, then undo that session in the live one
([below](#undo)).

## Requests

The user asks for a plan to be closed, archived, combined with others or to spin off some of its tasks, or anything else in
their own words, on the Plans page or with `gad requests create`. An agent checks the request for issues and proposes the
changes, and gad makes them.

```sh
gad requests create '{"kind": "close", "plans": ["2026-12-01-demo"]}'
gad requests create '{"kind": "spin_off", "plans": ["2026-12-01-demo"], "tasks": ["3.2", "3.3"], "new_title": "Later"}'
gad requests create '{"action": "Update", "body": "Mark 1.1 done.", "plans": ["2026-12-01-demo", "2026-12-02-api"]}'
gad requests create '{"body": "Why does 2.1 wait on 1.3?"}'
gad requests list --open       # by number; get <number> for one
gad requests update 2 '{"priority": "high"}'   # open or finished
gad requests cancel 2          # one that isn't finished
```

`kind` is `close`, `archive`, `combine` (two or more plans of one repo), `spin_off` (one plan, with `tasks`), `update`,
`new_plan`, `general` (anything else), `reopen` (completed or archived plans, made active again) or `review` (one plan:
its agent looks for what contradicts itself, the code or other plans, proposes fixes, asks you what only you can settle,
and once a check of it asks nothing, it records an AI review of the plan, with the model, as `gad plans review --ai`
does, and again after gad makes its changes, which don't count as changes since it). Left out, it's
the kind the `action`'s first word says (archive, close, update, new, create, reopen or review), else general. The kind is what the user asked first, and steers what the check looks at: whatever it is, the
check may propose any change gad knows, to the plans the request is about, their parent plans and the plans it makes (a
close of a plan whose work was never done can ask, then archive it). Archive and update can be about plans of several repos, but only of a repo with a checkout on
this machine; new_plan and general about any plans, or none. A request in words is called by its first words until the
first check names it. `check_only` stops after the check. `folders` are more folders for its agent to read, each a folder on
this machine (stored with the home directory as `~`); see "What an agent reads" below. A plan with an open request is refused, except that `update` and `general` requests may be open on it side by side (the
second to apply is checked again), and one `review` beside them; `reopen` refuses an
active plan, `update`, `general` and `review` take a plan of any status, and the other kinds refuse one that isn't active. A request's `status`
says whose turn it is, and `step` why or how far: `review` (an agent's: `queued`, `checking`, `applying`), `open` (yours:
`questions`, `draft`, `failed`), `ready` (you replied and haven't sent it), then `done` (`changed`, `unchanged`) or
`dropped`. It
keeps the slugs its plans had, outlives them, and has no history of its own: `gad schema request` lists its fields.

**What an agent can do.** Its Claude Code has a full shell, as you, and Read, Grep and Glob. It can do whatever you
can on this computer (SECURITY.md). Its `gad` is the server's own, with the server's database. The limits below
are on Read, Grep and Glob, and on whose `AGENTS.md` it's given: the shell reads past them.
It reads the checkout
`gad serve` runs in, the checkouts of the request's plans' repos (and takes in their `AGENTS.md`), and the folders that
`agents.read_dirs` (such as `["~/code"]`: in the global config, or a trusted repo's, which replaces it; relative to the
repo root there) and the request's `folders` name. A `read_dirs` folder is read whole, so the agent can list it, but in
every git repo inside it, at any depth (not through links), the file tools (Read, Grep and Glob) refuse `.git`, every
`.env` and what git ignores: gad asks git about each repo before every run, up to 500 in a folder. A folder inside a
checkout (below the home folder), such as `~/code/gad/docs`, also has what that checkout ignores in it refused.
That holds the file tools only: an agent can run shell commands, and a command can read those files.

A read folder or repo never stops a run. One gad can't check is left out: git fails there (such as a `.git` that isn't a
repo), it's past the 500, or the checkout around it ignores it. gad's log says which and why, and so does the agent's
prompt. A checkout the agent works in (the server's, or a plan's repo) that can't be checked still stops the run.

A request's `folders` (from
`gad requests create` or the API; the page has no field for them) are read only as the checkouts in them, up to three
levels down, at most 50. Its prompt lists each folder and the repos found in it. Everywhere, `.git` and `.env` files stay
closed.

`gad serve` checks each queued request about its repo's plans, in the same queue as the questions, so two agents work at a
time, or as many as `agents.parallel` says. gad gives the agent the plan, what points at it, its copies, agents working on it, where its tasks
were finished and whether that code reached main (asking GitHub with `gh` itself), and where code and docs mention it. Its
reply is saved on the request: each thing it checked, `fine` or `fix`, as a comment, and each question for the user as
one of the request's blockers, numbered B1, B2 within it, with options and a recommendation. An agent can file a question
or an action on a request itself too: `gad blockers create '{"request_id": "16", "kind": "user_action", "title": "…"}'`.
A request in words (update, new_plan, general) is checked with the open plans listed: its agent explains in a note,
proposes changes to plans (adding tasks with the `task` change, and rewording what a plan or task already says with
`edit`, which reaches titles, objectives, sections and a task's text, never a status, blocker or link), makes a plan (`new_plan` and its tasks, recorded on the
request with the role `new`), or closes or archives one; when it proposes changes it writes the note "What changes, plan
by plan", with a `diff` block per plan. The agent's notes and the pages it links to are the request's artifacts (a second
check gives a note of the same title its new text):
`gad artifacts create '{"request_id": "16", "kind": "note", "title": "…", "text": "…"}'`, read back with
`gad artifacts get r16:note-1 --text`. Both print the request, so a batch of them is for one request. With an open blocker the request is `open` (`questions`); with none, one that only checks is `open` (`draft`) when it
proposes changes, and another keeps them for gad to make. A request that's cancelled stops its check.
When several servers share the database, one of them checks a request and the others leave it alone. A check that a stopped
gad had started starts again: at once after a clean stop, and after a crash once 8 minutes have passed, when no agent can
still be at it. A check whose reply can't be used is logged as `Check not used`, with the session that had the request last.

The user answers each blocker on the page, as in the Blockers tab: `POST /api/requests/<number>/blockers/<B1>/answer` with
an `option` and a `comment` saves "B: Wait. <comment>" as its outcome, and answering again changes it.
`…/blockers/<B1>/send_back` with a `comment` asks for it to be clarified or changed, with `"other": true` as well
says to do something else instead (`Other:`, which the next check does and counts as your consent), and `…/blockers/<B1>/comments` with a
`body` comments on it. Once each blocker is answered or sent back, `POST /api/requests/<number>/submit` queues the request
for another check, which gets the answers, takes up what was sent back, and asks only about what's new.

A request that only checks (`check_only`) is a draft: when its check proposes changes, it's a `draft` and keeps them,
and gad makes none until the user applies them with `POST /api/requests/<number>/apply`, or drops them with
`…/discard`, which drops it. `…/cancel` drops one too, also while it asks something first. All three take the request's `updated_at` as the page showed it, and
change nothing when another check has replaced the drafts since. When a plan changed since the check, apply changes nothing and
says to check it again: `…/retry` queues another check. Any other request is carried out automatically once no blocker
is open.

`GET /api/requests/<number>` gives the page what its Request tab shows: `counts` (plans with a
draft, open blockers, messages, artifacts; its cards show the first two), the `lead` line, the `messages` newest first, the blockers in `groups`
(Ready for you, Needs review, With an agent, Done, Dropped, and Outside this request: the open questions and actions of the plans it's
about), and the `artifacts`, its notes and links and then its plans.

The user can write on a request too, also once it's done: `POST /api/requests/<number>/comments` with a `body`. An agent
answers each message, as a reply to it, with the request, its plans, what its checks found and the conversation so far.
The agent that checks an `update` or `general` request may also name plans its words are about that you didn't attach.
gad links them and checks it again with them in full, once per request, and from then they're like the ones you
attached: the request may change them. A request fails, with why, when such a plan is held by a close or another that
needs it to itself.

`POST /api/requests/<number>/plans/<plan>/remove` takes a plan off a request: the request isn't about it anymore, and no
check links it again, but what the request changed stays. An open request is checked again without it, and one that
can't do without it (a spin-off or undo, a combine of two, or the only plan of a close, archive or reopen) refuses.

A message that comes during a check waits for the check to end. `GET /api/requests` lists the requests, and `GET /api/requests/<number>` has one with its comments and
issues.

With no open issue, gad makes the changes itself, in one transaction, and the request is `done`. It takes only the kinds
it knows (a plan's status, a task's status, a note, a to-do, a link and a blocker) and only for the plans the request is
about, but for links and blockers. A close completes and an archive archives. If a plan changed since the check, it's
checked again; if gad can't make a change, the request fails and nothing changes. Each change is a `step` comment, and the
history names the request: `gad changes undo --request <number>` takes it all back. Code and docs aren't edited: the check
makes to-dos of them, with the files and lines.

What a close or an archive checks is the same text as `/plan-complete` has (`go/api/steps/`, kept the same by a test). A
close writes a `Child Plan: <title>` section in the parent plan, or in the plan itself when it has none. A question that
an agent asks without options is still an issue, for the user to answer in words.

**On the page.** The Plans page has a check box on each plan that isn't closed and has no open request (drafts and failed ones aside). With plans
picked, its bar offers Close, Archive, Combine (plans of one repo) and Spin off tasks (one plan, with a phase's box picking
its tasks). The dialog makes one request for each plan to close or archive, and one to combine or spin off, and can ask
only for a check. A request is titled by its action and target: "Close: Plan files and URLs", "Combine: 2 plans". The
Requests page (`/requests`) lists the requests in tables by whose turn it is (the done and dropped ones folded until opened), each with how many of its blockers aren't settled, with "+ New request" opening the form in a
drawer. Each request in the tables has a check box: picking some offers Priority, Drop (for those in flight: a draft is discarded with its changes, after asking, and any other cancelled) and Reopen (for done or dropped ones but an undo, for when an agent closed one too soon). All are calls to the API, not agents: Reopen only sets the request back to `open`, step `reopened`, clears its finish time, and adds a `reopened` line to the runs log (`gad runs list`); its blockers and comments stay as they were, and nothing is queued until Try again. A request's own page has the issues with their options, what the agent checked, what gad did, and Cancel, Undo and
"Submit to agent", which sends the answered ones and tries the failed ones again. The bar's count is what waits on the user. The API: `POST /api/requests`, and `POST
/api/requests/<number>/cancel`, `/reopen`, `/retry` and `/priority` (with a `priority`). `GET /api/plans` gives each plan its open `request`.

A plan's page has "+ New request" too, which opens the form with that plan added. The arrow beside it has "Review
plan", which also fills in the action (Review) and a text to edit, asking for inconsistencies in the plan and for plans
that need an update. Either stays on the plan once sent. The same menu has Copy prompt, and the plan's status on its Summary tab has Archive plan and Reopen plan, which send those requests with no form ([the web page](web-page.md)). The page also has a
Requests tab (`#requests`) with the plan's open and finished requests. Remove, there or beside a plan on a request's page,
takes the link off.

**Undo by an agent.** When later work is in the way of an undo, the Undo dialog on the Activity and Requests pages offers
"Ask an agent to undo" (`POST /api/undo/ask` with the changes). That makes a request of kind undo, checked like the others:
the agent gets what's in the way, keeps the later work or asks, and proposes one `undo` op (status `later` or `old`) with
the changes that give the later work its place. gad makes them all at once or none. When nothing is in the way anymore by
the time it's checked, gad undoes it with no agent. Until it's done, the entries and the request it covers say "Undo asked"
in place of an Undo button. Without Claude Code, the dialog gives the `gad changes undo` command instead.

**Combining.** A combine's check proposes one `new_plan` (titled `new_title` when the user gave one, else the agent's
title, with the plans as its origin, in their repo) and a `move_task` to it for each open task or decision. gad moves each
as `gad tasks move` does, into the phase of the same number, which it makes with the old phase's title when the new plan
has none. A decision in the Task List is a question: it moves with what waits on it, and the original is dropped as moved.
Questions and actions still open in the combined plans move too, since an archived plan takes no answers. Then the plans
are archived. The changes after `new_plan` may write in the new plan, but not change its status. It all undoes as one.

**Spinning off.** A spin-off's check proposes the same `new_plan` and a `move_task` for each task the user picked; gad
refuses to move a task they didn't pick. A question moves only when the agent moves it. The plan it came from stays open,
with a related link to the new plan, and what waited on a moved task waits on its copy.

### From an agent's own session

The page's agent works through its reply. An agent in a terminal uses the commands: `gad comments create` with
`request_id` answers a message of a request's conversation (`parent_id` names it; only the user starts one), `gad comments
list --request 12` reads it, `gad requests propose` keeps changes for the user to apply or discard, `discard` drops a
draft, `retry` has a request checked again, `reopen` gives a finished one back to the user (nothing checks it until
`retry`), and `unlink` takes a plan off it. `gad requests apply` is the user's: an agent's session is refused.
Answering or sending back a request's question stays on the page. A request has no history, so undo doesn't take its
messages back.

## Undo

```sh
gad changes undo <change-id>                      # or several, undone together
gad changes undo <plan> --of-session <id>         # everything that session changed in the plan
gad changes undo --of-session <id> --dry-run      # in every plan; shows what would change, and saves nothing
```

An undo takes back only what those changes did. A field goes back if it still has the change's value, an added row
goes, and a deleted one comes back with its comments, blockers and log entries. A task whose number was taken
meanwhile gets the next free one. Code isn't touched, so the output lists the tasks that were started or finished
since, with their commits: check those.

**When later work is in the way,** such as a field that was edited again, or an added task that another one waits on
now, nothing is saved. gad lists each place, with both values, and you choose:

- `--resolve=later` keeps the later work and undoes everything else. An added task that later work needs stays.
- `--resolve=old` puts the old text back over later edits. It never removes rows that were added later, so those
  still stop it.

A status that gad set by itself (🚫, or back from it) is never in the way: gad works it out again.

The undo is a change too, with the command `changes undo`, so it can be undone with its own ID. In `gad changes
list`, an undone change has `undone_by`, the change that undid it. If that one is undone as well, the first is in
effect again. The very first change of an old database, `baseline`, can't be undone, and neither can the one that
moved a plan's notes into its sections and Work Log; a change from before that which touched notes (entity `notes`)
is refused too, since their shape changed: make it again by hand. An agent undoes its own session's
changes when it needs to, and others' only when you ask.

<a id="one-server"></a>
## One server for several machines

One machine keeps the database and runs `gad serve`, and the others join it and send their commands there. Setup,
what runs where, and the client daemon that runs the page's agents are in [docs/servers.md](servers.md).
