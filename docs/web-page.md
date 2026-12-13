# gad web page

`gad serve` and `gad daemon start`: the page, the API it calls, and the agents it runs. Commands are in the
[CLI reference](cli.md).

`gad serve` lists the plans in a web page at http://127.0.0.1:8989, on this machine only, until
Ctrl-C. The plans are grouped by state: Active, split into Waiting on you, In progress and Finished, not closed;
then Paused; then the closed ones (completed and archived), folded until opened or searched. Each group folds, and
the page keeps what's folded in its address. Within each, the most recently changed come first, and clicking a column's
heading sorts them all by it (again for the other way round). **Progress** is greener the more of a plan's tasks are done. **Attention** says how many questions and actions
wait on you now, then how many of those are at highest and high priority, and sorts by those first. Picking plans shows a bar to change their state (Pause or
Resume, Close, Reopen) or priority, or manage their tasks (Update, Combine, Spin off). With
a plan that has an unfinished request among them, it only pauses, resumes, tags and sets priorities. Click a plan to read it at `/plans/<slug>`: the plan's markdown as a page, with where it stands
at the top, its contents on the left and its tasks on the right. The page groups the Work Log by phase,
which the markdown doesn't. The pages show the database, so an edited file shows after `gad sync push`.

An open page follows the database: within about 2 seconds of a change by any agent or command, it shows
the new plans, tasks and blockers, and keeps your place and what you've written. It checks only while its
tab can be seen, and when you come back to it. If gad stops answering, the page says it's not up to date. The files
of a plan aren't in the database, so an edited one shows after a reload.

A task's files and web pages show as short links under its Brief comments. A web page opens in a new
tab, and a file on a page of its own, `/plans/<slug>/<label>`. gad stores only where a file is, so it
reads it from `--dir`, by default `plans/` in the git repo you run it in, and otherwise says where to
look. Outside a git repo, it shows no files unless you give `--dir`, and starts no agents. For closed plans, give their folder (`--dir ../old-plans`). It serves nothing but the artifacts
of stored plans, nothing outside that repo. An HTML mock's scripts run, but cut off from gad, as if the mock were on
another site: they can't read the plans, and the mock loads nothing from the internet.

**Two ports.** `gad serve` opens one for the page, 8989 (`--port`, `serve.port`), and one for its API, 8990
(`--api-port`, `serve.api_port`). The page's port has only the page's files and `/config.json`, which says where the API
is: every `/api` path there is not found. The API's port has every `/api` route and no page: the page's calls, which
come from the page's address and need no token, and `/api/v1` for gad on other machines, which needs the machine's token
([servers](servers.md)). A browser's call from any other address is refused. So a browser has to reach both ports, and
whoever reaches the API's can act as you.

`GET /api/plans` on the API's address is the JSON `gad plans list`
prints (each plan's `tags` included, which the Plans page shows and filters by: `?tags=a,b`, with `&tag_mode=except`
to hide those plans instead; the Blockers page and the Admin page's Activity tab take the same, for the plans their rows belong to; on the Blockers page, a request has the tags of the plans it's about), with what the Plans page shows besides: each plan's `workspaces` (where agents started or finished its tasks), `yours`
(its questions and actions that wait on the user now).
`GET /api/plans/<slug>` is made for the page and can change with it, so a script should use `gad plans get`.

The Plans page also sets tags: **+ Tag** under a plan's title edits that plan's, and **Tags** in the bar over the
picked plans edits theirs. Both send `POST /api/plans/tags` with `{"plans": [slugs], "add": [tags], "remove": [tags]}`,
which changes every plan in one transaction, merged with each plan's stored tags, and answers each plan's tags now. It's
one change on the Activity tab of the Admin page, which can undo it. A script should use `gad plans tag`.

`GET /api/activity` is also made for the page: what was done to the plans, newest first, as sentences such as
"Completed 2.1 Add the endpoint", each with its `subjects`: what it changed and how, such as Task and Update, or Plan
and Unlink for a row that ties two things together, most telling first. One session's changes to a plan, each within a minute of the next, are one entry,
and so are the answers you save to one question within an hour. It takes `plan` and `repo` (one each), `tag` and
`not_tag` (these two can be repeated, as on `GET /api/v1/plans`), `who` (`user` or `agent`) and `kind` (`plan`, `answer`, `task` or `file`), and sends 100 entries at a time: `after` is the `next` of the page before.
A script should use `gad changes list`.

The **Admin** page has five tabs, each with its own address: **Activity** (`/admin/activity`), **Machines**
(`/admin/machines`, see [servers](servers.md)), **Runtime** (`/admin/runtime`), **Configs**
(`/admin/configs`) and **Logs** (`/admin/logs`). The addresses from before, `/activity`, `/machines` and `/server`, still
open them.

The **Activity** tab shows that list as a table a day, with each entry's time, first subject and change,
sentence, plan and who made it. **Group by** shows it as one timeline (the default), by session, or with each entry's gad
commands, and the filters are kept in the address. An entry opens to show what changed, where, and a command that resumes the agent's session. **Undo**, on an entry,
or **Undo all** on a session, first says what would go back and which tasks were started since, whose code stays. It's
`POST /api/undo` with the entries' `changes` (or a `session`, in a `plan`) and `dry_run`. An undo is saved as a request of
kind `undo`, done at once, with its own number, as `gad changes undo` is too. When later work is in the way, nothing
changes, and the page gives the `gad changes undo` command for an agent.

The **Runtime** tab says which gad is serving (its version, binary, and whether it was built in a checkout), and
the database it serves and whether that's the shared one. The **Configs** tab has the config files and the values in
effect, as `gad config show` prints them. Both read `GET /api/server`, which has them as the server loaded them when it started.
The **Logs** tab shows the last lines of the server's `gad.log`, newest first, which gad commands run in the same
checkout share, with a level, a search, a filter to the server's own process, and each line's source (the `source` it's
logged with): `ui` for a `gad serve` in dev mode, which runs the page's dev server and starts a `gad serve` behind it,
`api` for any other `gad serve`, and `cli` for every other command. It reads `GET /api/server/logs?n=200`
(at most 2000), every few seconds while the page is in view; `gad config logs` prints the same in a terminal.

**Copy prompt**, in an active plan's Summary, copies a prompt that starts an agent on the plan's next task, to
paste into a new session. It saves nothing.

A plan that waits on you, or on something outside it, also has a Blockers tab, with one question at a
time: why it's asked, the files and web pages that are linked to it, the options, and what your answer frees. The number on the tab is how many
wait on you now, without those for later, with an agent or outside the plan. `#blockers-1.3` at the end of the
address opens one. Besides Pause and the priorities (below), it's the only part of the page that changes the plan:

- **Clicking an option saves your answer,** not yet sent, as the question's outcome (`A: Contents and path. <your
  details>`, or `New option: <your details>`). The picked option has a box for the details, saved with **Save
  answer**. An answer that a task has started on needs "Change the answer" first, and changing one that an agent has
  stops it.
- **No decision - please clarify** leaves the question open, and the tasks it holds up blocked. Its outcome
  then starts with `Clarify:`, or with `Request changes:` for an approval, and `gad tasks next` offers the
  question to an agent.
- **A question that waits on another task** shows its options, and only "please clarify" can be picked. It keeps
  waiting, and an agent replies meanwhile.
- **Submit to agent**, under the list, sends what you saved into review, and starts agents, two at a time unless `agents.parallel` says otherwise
  ([what it runs](#agents-in-gad-serve)). Where none can start, or for `Request changes:`, it waits for the next agent.
  - A `Clarify:` gets a reply under what you wrote, and the question is yours again, as it was asked. When its own words
    were the problem, the agent asks a new question instead: that one takes over the tasks it holds up, and has the reply
    in its Conversation, with your note. The old one closes as replaced, and each links to the other. When nobody needs an
    answer anymore, the reply asks whether to drop it.
  - An answer or finished action is checked against the code, the plan, earlier answers and what was said on it. It
    closes only once what it was asked for is met; until then you're asked again. It can also file new questions.
  - **A second agent, the reviewer, reads what the first one wrote before you see it:** new questions, questions that
    replace another, and changes to plans, with the plan, the code and your words to judge by. It can only read files. gad
    itself checks that a question can be answered as it's written. When either finds something, the first agent rewrites its
    reply, once, and the new one is read too. What's still wrong after that is saved all the same, with a note that says
    what; so is a reply that couldn't be read, with "Not reviewed" and why. A reply with none of these is saved at once. The
    same goes for the checks and replies of requests. This takes a few runs more, so expect a minute or two.
    `agents.reviewer.model = ""` turns the reviewer off. On a client machine both
    agents run there, as its own config says ([docs/servers.md](servers.md#agents-on-the-other-machines)).
    It also reads the questions and actions that agents file from sessions of their own, before you're asked
    ([docs/cli.md](cli.md#blockers-and-links)). Until it's done, 10 minutes at most, they're under **Reviewing**, a
    group that stays folded, and no count has them. You can open one and answer it at once, which ends its review.
  - **What an agent is doing** shows on everything it has: Queued (with how many are ahead), Writing, Reviewing or
    Rewriting, with a clock. The question's Conversation, or a request's page, has each step with how long it took and
    its model. Afterwards the reply says what the review did; open that line for the steps and for what was found.
  - **The Agents panel**, at the bottom of the list, shows how many of what you sent last are ready and what the rest
    are at, with a button to stop those. Once all are ready it says how long they took and how many were rewritten,
    until you send more or load the page again.
  - A failed run hands it back with the error, with no retry by itself. One you stop is unsent again.
  - A reply can change the plan too. What your own words asked for is made at once, and anything else waits for you as a
    proposal, with Apply and Discard. One kind is made without your asking: a correction to the text of an unfinished task
    that an answer of yours made wrong, on any question of the plan (you chose 14 days, and the task still says 180). It
    has to quote that answer, and the reviewer has to confirm that the edit follows from it and changes nothing else, so
    with the reviewer off there are none. It's an entry of its own in the Conversation, with Undo.
  - Others work on the plan meanwhile. When a task, question or section that a reply's changes name, or say they relied
    on, changed while the agent worked, gad makes none of them and asks the agent once more, with the plan as it is now.
    After a second clash the reply starts with what wasn't changed, and the changes wait as a proposal; after Something
    else instead, the question is yours again. A client machine's agent isn't asked again: the first clash does this.
    Anything else in the plan may change, such as its Work Log.
  - A run that `gad serve` was in when it stopped (Ctrl-C, a restart, a crash) is taken back when a `gad serve` starts
    again: the question is sent again, once, or handed back to you when no agent can run it or a stop cut it off
    twice. After a crash it waits until another `gad serve` would have stopped its agent (13 minutes after the
    last of the run's agents started). An agent of the server that crashed may outlive it, so it can still be at work when the question is sent
    again. gad says so in a comment on the question, which the history records as command `serve recover`, and the
    runs log gets a `recovered` line. Questions waiting for an agent to be free when the server stopped aren't sent
    again; `gad tasks next` offers them.
- **The list is by whose turn it is:** Ready for you, Needs review (answered, not closed), With an agent, Reviewing
  (above), Not ready, Outside this plan, Done and Dropped, each with its own icon.
- **Previous and Next**, under the comments, go through the blockers in the order of the list. Answering a
  question stays on it, so that you can add details or a comment.
- **Comments** are apart from answers: **Add comment** writes one at any time, and it answers nothing. What was
  written on a question is under that box, newest first, with each reply under what it's about. Your answer is listed
  there too, as a comment (`gad comments list`) by `user`. It changes along with your
  answer, or goes when you reset it, until someone replies to it. After that it stays, and your next answer is
  a new one. An answer that was saved some other way, such as by a push, shows too, and has no comment.
- **Reset** takes back what was saved: the question is open again, and the tasks it holds up that
  haven't started are blocked again.
- **An action** (B1) shows the steps to take and what to look at first. It has nothing to pick, so it has an
  "How it went" box and an "It's done" button, which saves that as its outcome, to send for review like an answer.
  "Take it back" opens it again, until a task that waited for it has started. One that waits
  on something is under Later until that's done.
- **Something outside the plan** isn't yours to settle, so Clarify, New option and Check now ask an agent.
  Each adds a High task to the plan, such as `Check now: the release is out`, with your details in it. Picking
  another changes that task, and Reset deletes it, until an agent starts on it.
- **Copy prompt** is for a blocker that isn't a question, so the button doesn't send it. It copies a request to explain
  it, to paste into any agent, and saves nothing.

**Pause** at the top of a plan's page sets it aside without closing it: it leaves the Blockers page, and agents don't start
its tasks. One already working isn't stopped. Its questions work as on an active plan: answers and comments go to
agents as usual. **Resume** puts it back. Pausing from the Plans page asks first when a plan has a task in progress.

**Priorities** show as a marker: arrows up for Highest and High, down for Low and Lowest, and two lines for Medium, which is faint.
Clicking one opens a menu of the five, where the keys 1 to 5 pick one too. It's saved at once, and Activity can undo it,
except on a request, which has no history. [What a priority does](cli.md#priorities) is the same as from the commands.

| Where | Whose | In what order |
|-------|-------|---------------|
| Plans page | Each plan's, and those of the plans you picked, from the bar. A filter shows one level | As you sort |
| A plan's page | The plan's, beside its status; a task's, in the Task List; each blocker's, under Blockers. The waits between tasks are in a table folded there | Blockers: highest first |
| Blockers tab | The blocker's, beside whose turn it is | The list: highest first |
| Blockers page | Each question's and action's, of plans and requests, and those of the ones you picked, from the bar | Highest first, then the newest asked |
| Requests page, and a plan's Requests tab | Each request's, and on the Requests page those of the ones you picked, from the bar | Requests page: open ones highest first, finished ones newest first, until you sort |
| A request's page | The request's, and on its Blockers tab each blocker's | Its blockers: highest first |
| + New request | The new request's | |

A closed plan's only shows, as does a done or dropped blocker's. The API has one `POST` for each, with `{"priority": "high"}`:
`/api/plans/<slug>/priority`, `/api/plans/<slug>/tasks/<number>/priority`, `/api/plans/<slug>/blockers/<id>/priority`,
`/api/requests/<number>/priority` and `/api/requests/<number>/blockers/<B1>/priority`. `/api/plans/priority` takes
several `plans`, by slug.

**A plan that's completed or archived takes no answers.** Its Blockers tab can only be read, and an answer from a page that
was still open is refused, with what you picked and wrote kept in sight until you leave the page. The page links to the plan it goes on in, and to the
same question there: the plan that its own `replaced_by` link names, or else the one that names it as its origin
and has the same open tasks or questions, by their titles.

If the question or what you asked an agent changed since the page showed it, or a task has started on your
answer since, nothing is saved, and the page shows how it is now. A pick that isn't saved yet, such as one
that needs a comment, is dropped when its question changes; the comment stays.
Each answer is in `gad changes list`, with the actor `user` and the command `serve`. The markdown file gets
it at the next `gad sync push` or `pull`. There's no login: gad answers only on 127.0.0.1, and refuses
changes sent by other web sites.

## Running it in the background

```sh
gad daemon start     # now and at each login; prints the page's address
gad daemon restart   # stop it and start it again, on the port it had
gad daemon status    # up, down or error; its address, version, when it started, and its log
gad daemon stop      # stop it, and don't start it at login any more
```

The daemon is an ordinary `gad serve` that launchd (Mac) or systemd (Linux) starts, and starts again after a
crash. It answers on 127.0.0.1 only.

- **It shows the database that repos share,** `~/.config/gad/gad.db`, whatever folder you start it from. For a repo
  with a database of its own, run `gad serve` there.
- **It has no checkout of its own,** so it shows no plan's files. Its agents, for "Submit to agent" and for requests,
  read the checkouts of the plans' repos that this machine has used, whichever repos those are. A request about no plan
  can read all of them. For files, run `gad serve` in the plan's repo. While the daemon has the default ports, that one takes the next free ones and says which.
- **The ports** are the page's (`--port`, else `serve.port` in the global config, else 8989) and the API's
  (`--api-port`, else `serve.api_port`, else 8990). Run `gad daemon start` again to change them. `gad daemon restart`
  keeps the ones it has, unless you give a flag. If a port is taken, `start` fails and changes nothing. A gad from before
  the API port doesn't know `--api-port`: after going back to one, run `gad daemon start` to rewrite the service.
- **Its agents get your shell's environment** in their checkout, as any `gad serve`'s do (above). The service also keeps
  the PATH of the shell you ran `gad daemon start` or `restart` in, but only as the fallback when your shell can't be read.
- **It has to be an installed release,** and restarts after an update like any `gad serve`. It doesn't look for updates
  itself: your other gad commands do that.
- **Its log** is `~/.config/gad/logs/gad.log`. What it prints before that's open is in `daemon.err` beside it on a Mac,
  and in `journalctl --user -u gad` on Linux.
- **Its status** is `up` when its API answers, `down` when it isn't installed (after `gad daemon stop`), and `error`
  when it's installed but doesn't answer: it's starting, it keeps crashing (see its log), or another
  `gad serve` has its port. `Started` is when the `gad serve` that answers started; it's empty unless the status is up.
- **On Linux it stops when you log out,** unless you run `loginctl enable-linger`.
- **In WSL** it needs systemd, which `/etc/wsl.conf` turns on (`[boot]`, `systemd=true`). it's the same unit as on any
  other Linux.

## Building the page

A gad built from source has the page only if it was built first, which needs Node 22.12 or later:

```sh
make ui gad            # build the page (ui/ → go/web/dist), then the bin/gad that embeds it
bin/gad serve          # serve it in dev mode, which keeps up with the checkout's code
```

**Dev mode.** A gad built in a checkout of this repo always serves in dev mode, and says so when it
starts; an installed gad never does. Without Node, it shows the page as last built instead.
`GAD_SERVE_PLAIN=1` turns dev mode off for one run. The address is different in each worktree: `bin/wt` gives each one 10 ports of 8000-8999, the first 10 to the main checkout, and
keeps them in its `.config/gad/env`. The page is on the first and gad's API on the second
(`docs/local_gad.md`, "The ports"). `--port` moves the page for one run, and `--db` and `--dir` work as
in an installed gad, but `--port 0` doesn't. A change in `ui/` reloads the page; one in `go/` rebuilds `bin/gad` and restarts it
first, and a build error shows in the page while the last gad that built keeps answering.

## Agents in `gad serve`

The button under the list of blockers runs Claude Code (`claude -p`) on this machine, with your login, so it uses your Claude plan's
limits. It's your own copy of Claude Code: gad doesn't change it, ship it or touch the login, and Anthropic's
[terms for Claude Code](https://code.claude.com/docs/en/legal-and-compliance) apply to you.

- **You choose the model, the effort, and how many run at a time** (2 by default), under `[agents]` in the global
  config (`docs/config.example.toml`). The page names a model that Claude Code doesn't know; change it and restart `gad serve`.
- **It has a full shell,** as you, and not your MCP servers or hooks (README, "Security"). gad saves what it replies,
  after checking it.
- **Its environment is your shell's in its checkout,** not the server's: before a run, gad starts your login shell
  (`$SHELL -i -l`) in the checkout and takes the variables it ends up with. So `claude`, and what the agent runs, find
  the PATH, tool versions (mise, asdf, direnv) and variables such as `SSH_AUTH_SOCK` that a terminal there has. gad
  reads it again after 5 minutes. When the shell fails or takes over 10 seconds, the run gets the server's own
  environment, and the log says why ("gad couldn't read your shell's environment").
- **Your answer wins:** answering a question, or changing it some other way, while an agent works on it means that
  the agent's reply isn't used.
- **A check never changes your answer.** It says what it found, and files at most three new questions, numbered after
  the one it's about (1.5B). They hold up the tasks that need them, but not one that has already started.
- **It stops** when you press Stop, after 10 minutes, and with `gad serve`, which in dev mode also restarts on a
  change in `go/`. What you wrote stays, so you can ask
  again.
- **It isn't offered** without `claude` on the PATH your shell sets up in your home folder, or outside a git checkout. For a plan of another repo, the
  agent reads that repo's checkout on this machine: the one the plan was stored from, else the one gad was used in
  last. With none, it isn't offered, since the agent would read the wrong code. A request about plans of several
  repos is checked the same way, with each repo's checkout and its `AGENTS.md`.

What the agent did is in `gad changes list` (actor `agent`, command `serve`) and its replies are in
`gad comments list`.
