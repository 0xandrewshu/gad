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
machines](docs/servers.md)), and can run the agents you ask for on its page.

gad is opinionated about how agents work: its skills commit plan changes and carry on to the next task without
asking, and stop only for what can't be undone (a push, a merge, a deploy, production access, real spend). A project's
`AGENTS.md` or `CLAUDE.md` changes that.

## Install

For Linux and macOS, on x86-64 or ARM. There's no Windows build: on Windows, use WSL, with systemd turned on there if you want
`gad daemon` ([docs/web-page.md](docs/web-page.md)). Installing and updating need github.com and
raw.githubusercontent.com. The agents that the web page starts run on
[Claude Code](https://claude.com/claude-code), so install that too if you want them; the rest works without it. They read the environment your login shell sets up (zsh, bash or fish), and start
the Claude Code on your computer (`claude -p`) with your own login and plan: gad doesn't change it, ship it or touch the
login, and Anthropic's [terms for Claude Code](https://code.claude.com/docs/en/legal-and-compliance) apply to you. This installs the latest release to `~/.local/bin/gad`:

```sh
curl -fsSL https://raw.githubusercontent.com/0xandrewshu/gad/main/utils/release/external/install.sh | sh
```

From then on gad updates itself: about once a day it looks for a new release in the background and
installs it. `gad update` does it right away, and `auto = false` under `[update]` in
`~/.config/gad/config.toml` turns it off ([Updates](docs/cli.md#updates)). `gad uninstall` removes gad and leaves your plans
([Uninstall](docs/cli.md#uninstall)).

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

You can also answer in the browser, in a plan's Blockers tab in `gad serve`. A button there sends what you saved to
Claude Code, which checks your answers and replies to what you found unclear. The tasks that wait on an answer
start once it's been checked.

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
- **A plan's page:** + New request says what should change in that plan, or has it reviewed, and
  its Requests tab lists the plan's requests. The agent also links other plans your text is about;
  Remove takes a link off.
- **Admin page, Activity tab:** what every agent did, by session. Undo takes back one change or a whole session,
  and keeps later work; when later work is in the way, an agent can do the undo. `gad changes undo`
  does the same from a shell.

## Security

To report a problem: [SECURITY.md](SECURITY.md). gad is for one person, and it trusts the computer it runs on.

The agents `gad serve` starts have a full shell with your permissions and your login shell's environment, so they
can do what an agent in your terminal can: read the code and anything around it, run commands, and use `gad`. They don't stop to ask before
a command. They're told to change nothing you didn't ask for, but that's an instruction rather than a limit,
and gad can only undo what changed in its database.

An agent that replies to you on the page (a reply, a clarified question, a review, or "Something else instead") changes
plans only by listing the changes in its reply, and gad makes them when it saves it. It makes one at once only when your
own words in that thread ask for it and name what it changes (such as "skip 2.3", or "drop this" on the question
itself; a new task or to-do needs no name), and proposes the rest for you to Apply or Discard. There's one exception: when an
unfinished task says something that an answer you gave makes wrong (you chose 14 days, and the task still says 180), the agent
may correct its text to match. gad checks that it quotes your answer, and a second agent has to confirm that the edit follows
from it and changes nothing else; without that, it's proposed too. A few changes are never made,
such as deleting a plan or a question, or answering one for you. These limits are kept by the agent's instructions
and by what gad does with its reply, but the agent still has a shell: it could run `gad` itself. Each change it makes
is in the question's Conversation and in Activity, where you can undo it.

By default a second agent reviews what an agent writes before you see it: new questions, also those filed by agents in your
own terminals, and changes to plans. It's there for quality, and doesn't limit what
agents can do. It takes extra runs from your Claude plan: `agents.reviewer.model = ""` in the global config turns it off.

The page has no login. gad listens only on 127.0.0.1, with the page on one port (8989) and its API on another (8990),
and refuses what other web sites send, but any account or program on your computer can use the API, including to have
an agent run commands as you. So don't run it on a shared computer. To share it with your other machines, put the API
port behind a TLS reverse proxy on a private network, or an SSH tunnel ([One server for several machines](docs/servers.md)):
anyone who can reach it there can also run commands as you, so share it only with machines and people you'd give a
shell. Never expose it to the internet. Commands from other machines need a machine's token. `gad daemon start` keeps the page running while
you're logged in, agents included: they read the checkouts this machine has used ([docs/web-page.md](docs/web-page.md)).

gad itself commits and pushes nothing.

## Development

Needs Go 1.21 or later, and Node 22.12 or later for the web UI.

```sh
make tools hooks   # install the pinned tools and the git hooks
make ui dev               # build the web UI and bin/gad, and give the checkout a database of its own
bin/gad serve --db repo   # show the plans in a web page, reloading as you edit the code
make ci                   # the checks CI runs (CI runs the tests as parallel jobs)
```

Issues are welcome; pull requests aren't open yet: [CONTRIBUTING.md](CONTRIBUTING.md).

## Docs

`gad --help` lists the commands, and `gad <noun> <verb> --help` explains one.

- [CLI reference](docs/cli.md): every command, sync and merging, blockers, history, config and logs
- [Web page](docs/web-page.md): `gad serve`, the daemon, and the agents the page runs
- [Plan skills](docs/plan-skills.md): how the skills fit together, and setting them up in a project
- [Local development](docs/local_gad.md): this repo's own binary, database, ports and worktrees
- [Installing and releasing](docs/releasing.md): versions, GitHub Actions, cutting a release
- [Schema](docs/guidelines/schema.md) and [CLI](docs/guidelines/cli-interface.md) conventions

## License

[MIT](LICENSE). gad contains code under other licenses: [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).
