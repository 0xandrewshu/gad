# Gad - agent issue tracker

Gad keeps the plans your coding agents work from in a database, so that you can see what every agent
is doing, and answer their questions when it suits you instead of when they get stuck.

## The problem

Agents build faster than one person can review. Your judgement becomes the bottleneck:

- **Questions pile up.** An agent stops at a design decision, and waits in its terminal until you've
  loaded enough context to answer. That limits how many agents you can run.
- **Review comes late.** You want to see the plan and its key pieces before the code is written, not
  after.
- **Markdown plans don't scale.** They grow long, each is laid out differently, and nothing can
  answer "what's waiting on me?" across all of them.

## How gad helps

- **Plans are structured.** A plan has phases, tasks, notes, blockers and links, stored in SQLite. You
  and your agents still write it as markdown, and gad syncs the two.
- **A question blocks one task, not the whole agent.** It's stored on the task that needs the answer,
  and the agent can pick up the next task that's ready.
- **One list of what waits on you,** across every plan in the database.
- **Every change is recorded,** with the agent and session that made it, and can be undone.
- **Plans stay out of your code.** A plan and its files (notes, research, mockups) are in the database, not in git.

## The pieces

| Piece  | Who uses it     | What it's for                                                                  |
|--------|-----------------|--------------------------------------------------------------------------------|
| Skills | You, in an agent | Slash commands for a plan's life: create, review, track, split, close. [List](.claude/skills/readme.md) |
| CLI    | Agents, scripts | `gad` reads and writes plans, as markdown files or JSON. [Reference](docs/cli.md) |
| Web UI | You             | `gad serve`: every plan and what blocks it, what agents did (with undo), and requests to close or reorganize plans |
| API    | The web UI      | JSON for the page, from the same server. Scripts should use the CLI               |

They all work on one SQLite database, `~/.config/gad/gad.db` unless a repo sets its own. It holds every
plan with its files, comments and history, so back up `~/.config/gad/` with your home folder
([Backups](docs/cli.md#backups)).
To share it between computers, one runs `gad serve` and the others join it ([One server for several
machines](docs/cli.md#one-server)).

gad is opinionated about how agents work: its skills commit plan changes and carry on to the next task without
asking, and stop only for what can't be undone (a push, a merge, a deploy, production access, real spend). A project's
`AGENTS.md` or `CLAUDE.md` changes that.

## Install

For Linux and macOS, on x86-64 or ARM. There's no Windows build: on Windows, use WSL, with systemd turned on there if you want
`gad daemon`. Installing and updating need github.com and raw.githubusercontent.com.

Log in once with `gh auth login`. Then this installs the latest release to
`~/.local/bin/gad`:

```sh
echo "Authorization: Bearer $(gh auth token)" | curl -fsSL -H @- \
  https://raw.githubusercontent.com/0xandrewshu/gad/main/utils/release/external/install.sh | sh
```

From then on gad updates itself: about once a day it looks for a new release in the background and
installs it. `gad update` does it right away, and `auto = false` under `[update]` in
`~/.config/gad/config.toml` turns it off ([Updates](docs/cli.md#updates)).

For the skills, copy the folders in `.claude/skills/` to `~/.claude/skills/`, or to a project's own
`.claude/skills/`. [docs/plan-skills.md](docs/plan-skills.md) says which ones need each other.

To run gad's writing commands yourself, put `export GAD_SESSION=human` in your shell profile. gad
records who made each change, and finds a Claude Code session on its own.

## Global and per-repo setup

gad works with no config. Settings come in two layers, and a repo's override the global ones:

| Layer  | Where                 | Use it for                                                          |
|--------|-----------------------|---------------------------------------------------------------------|
| Global | `~/.config/gad/`      | Your defaults, and the database every repo shares                   |
| Repo   | `<repo>/.config/gad/` | Optional: a repo that needs its own database, settings or gad build |

Stay on the shared database unless you have a reason not to: `gad blockers list` and `gad serve` only
see one database at a time, so a repo with its own drops out of your list of what's waiting on you.

`gad config show` prints what's in effect and where each setting came from, and
`gad config init --repo` starts a repo's config. This repo uses the shared database with its own
build, which can't upgrade that database, so work on gad can't break your other plans:
[docs/local_gad.md](docs/local_gad.md).

## Workflows

Lines starting with `/` are typed to your agent; the rest are shell commands.

### Plan first, then build

```text
/plan-create add autocomplete to search     research it, and store the plan in gad
/plan-review                                what it touches, the risks, the open questions
```

A new plan waits for you: "Is this plan ready to start?" holds up its first tasks. Read the plan in `gad serve`, and
approve it there, or tell the agent. Do this for several plans, and you have reviewed work queued up for whichever agent is free.

### Answer questions on your own time

```text
/move-on     file the agent's question in the plan, and carry on with other work
gad serve    open the page: see what's waiting on you, and answer it
```

Each question holds up only the tasks that need the answer. Once you answer,
they can go ahead.

You can also answer in the browser, in a plan's Blockers tab in `gad serve`. Your answers count at once, and a
button there has Claude Code rewrite the questions you found unclear, and look for problems with your answers.

### See where everything stands

```sh
gad serve                             # every plan, at http://127.0.0.1:8989
gad daemon start                      # the same page, always on in the background
gad tasks list --status in_progress   # what's being worked on in this repo
gad plans list --stale                # this repo's plans nobody has touched in two weeks
```

Add `--all-repos` to cover every repo's plans.

### Keep plans current

```text
/update-tasks      add work you agreed on in chat that the plan doesn't have
/plan-spinoff      move a side quest into a plan of its own
/plan-complete     record what was learned, then close the plan
```

A plan has one live version, which every agent and branch works on, so a redesign shows everywhere at
once. A completed or archived plan takes no more answers. To try something without touching the live
plan, ask an agent for a copy (`gad plans copy`): an ordinary plan, linked to the original. When
you've picked one, archive the other.

To edit a plan by hand, write it to a file with `gad sync pull <plan> --dir <dir>`, edit it, and run
`gad sync push <file>`. It merges your edits with any made in the database, and stops if the two conflict.

### Close, combine and undo

In `gad serve`:

- **Plans page:** + New plan, or tick plans, then Update, Archive, Close, Combine (plans of one repo) or
  Spin off tasks. An agent checks each request first (unmerged work, an agent still on it, to-dos to
  keep), asks you about anything only you can settle, and gad then makes the changes, or keeps them as a
  draft for you to apply.
- **Requests page:** + New request asks for anything in words, such as explaining something. Each
  request has its own page: the conversation with its agent, its questions to answer, and its notes.
- **Activity page:** what every agent did, by session. Undo takes back one change or a whole session,
  and keeps later work; when later work is in the way, an agent can do the undo. `gad changes undo`
  does the same from a shell.

## Security

`gad serve` is for one person. It has no login: it listens only on 127.0.0.1, but anyone with an
account on that computer can read your plans, answer their questions, close, archive, combine or split
them, undo changes, and have Claude Code read the checkout you run it in, while it runs. `gad daemon
start` keeps it running all the time you're logged in, without the part that starts Claude Code. Other
web sites can't: it refuses what they send. To share it with your other machines, put it behind a
TLS reverse proxy on a private network, or an SSH tunnel ([One server for several
machines](docs/cli.md#one-server)): the page still has no login, so anyone who can reach it there can
do all of the above. Never expose it to the internet. Commands from other machines need a machine's
token.

The agents `gad serve` starts can only read: the checkout's files, those of the plans' repos, and the
folders you open to them (`agents.read_dirs`), but not `.env` files or what git ignores in a
repo, nor a shell, edits, the web or your MCP servers. A request made with `gad requests create` or
the API can also name folders, whose git repos its agent reads, so anyone who can reach `gad serve`
can have an agent read the repos in any folder. They propose changes to plans, and gad makes only those it allows (statuses, notes,
to-dos, links, blockers and moving tasks), never to code, and each request can be undone. Plans never
leave this computer: gad commits and pushes nothing.

## Development

Needs Go 1.21 or later, and Node 22.12 or later for the web UI.

```sh
make tools hooks   # install the pinned tools and the git hooks
make ui gad        # build the web UI, then the bin/gad that embeds it
bin/gad serve      # show the plans in a web page, reloading as you edit the code
make ci            # the checks CI runs (CI runs the tests as parallel jobs)
```

## Docs

`gad --help` lists the commands, and `gad <noun> <verb> --help` explains one.

- [CLI reference](docs/cli.md): every command, sync and merging, blockers, history, config and logs
- [Plan skills](docs/plan-skills.md): how the skills fit together, and setting them up in a project
- [Local development](docs/local_gad.md): this repo's own binary, database, ports and worktrees
- [Installing and releasing](docs/releasing.md): tokens without `gh`, GitHub Actions, cutting a release
- [Schema](docs/guidelines/schema.md) and [CLI](docs/guidelines/cli-interface.md) conventions
