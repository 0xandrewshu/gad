# ⛏️ Gad - Agent decisions tracker

Gad replaces Markdown plans with a web app, to help you make better decisions and keep agents
doing productive work.

It's built for engineers who want a balance of control and productivity: to be intentional
about their work while increasing agent productivity. Planning can help you do this, but
decisions become blockers that halt agent work.

You can think about it like a better Markdown plan system or a local agent issue tracker. But
its main goal is to surface blockers, minimize their impact and give people time to understand
the decisions they need to make.

## The problem

Agents build faster than one person can review. Your judgment becomes the bottleneck:

- **Decisions pile up.** An agent stops at a design decision or needs you to evaluate
  something, and waits in its terminal until you've loaded enough context to answer. That
  limits how many agents you can run.
- **Markdown plans/specs don't scale.** They grow long, each is laid out differently, and you
  want structured data so you can query plans in bulk and manage their lifecycle consistently.
- **Agents need a pipeline of work when they're blocked.** You need a lightweight way to create
  and manage work so you can be ready when you realize that you have no agents working.
- **Issue trackers are too formal.** Issue trackers like Linear or JIRA are important to
  collaborate across teams. But you want lightweight plans that you can audit, and ones geared
  towards engineering work.

### How gad helps

- **Structured plans for viewing and automating.** Markdown plans are lightweight to create,
  but you need structure if you want to query them, update them in bulk and do things like
  track logs.
- **A focus on blockers and decisions.** Plans aren't there for micromanaging. But just as
  engineers benefit from design documents and reviews, you want a way for agents to report
  blockers and move on.
- **Changes to the plan are tracked.** Every change to a plan is recorded and can be undone.
  Agents are also instructed to log their work, so you can review their thinking.
- **Plans stay out of your code.** Markdown plans are a lightweight workflow. But as you work
  on teams, on larger projects, or with more agents, this gets unwieldy. Gad keeps them in a
  database instead, not in git.
- **Work with agents through the web interface.** Gad's web app isn't meant to replace your
  main terminal session. It's meant to help you look across plans, both active and archived, to
  think through the design while agents work.

You talk to your agent, which uses gad's **skills** and **CLI**. You read and answer in the
**web page**, `gad serve`.

## Install

```sh
# 1. gad, to ~/.local/bin
curl -fsSL \
  https://raw.githubusercontent.com/0xandrewshu/gad/main/utils/release/external/install.sh | sh

# 2. its skills, so Claude Code knows to use gad to create and execute plans
#    (it skips any you've changed; without --yes it only says what it would write)
gad skills install --yes
```

That's it: gad works with no [configuration](#configuration).

It runs on Linux and macOS (on Windows, use WSL). Only
[Claude Code](https://claude.com/claude-code) is supported as the agent.

## Using Gad

```bash
# Start the server in the background
gad daemon start

# Start it in the foreground
gad serve
```

Go to `http://localhost:8989` to view your plans and the gad app

### A typical day

1. **Queue up work.** "Create a plan that ..." in your terminal, in any repository. Answer any
   blockers it might have.
2. **Start building.** "Build plan <plan_url>, and give me links to the most urgent blockers"
3. **Fix blockers and view plans.** Ask your agent about the current blockers, or see them at
   http://localhost:8989
4. **Ask an agent to re-prioritize your blockers.** If you have a lot of blockers, ask your
   agent to triage them so you get the best value for your time. This lets you look across your
   agents, repositories, and questions to identify the bottlenecks that are slowing your agents
   down.

**Keep one session listening.** What you answer on the page waits for an agent of yours. Keep one Claude Code session
open with `/gad-respond`: it picks up your replies for every repo, so it can run anywhere, best in a folder of its own
(such as your notes). `/gad-respond repo` listens only for the repo it runs in. More:
[Your replies](docs/using-gad.md#your-replies).

gad's skills commit plan changes and carry on to the next task without asking. They stop only
for what can't be undone (a push, a merge, a deploy, production access, real spend). Your
project's `AGENTS.md` or `CLAUDE.md` can change that.

That's it. The rest of it is to keep the pipeline full and clearing out blockers just in time.

The page can also close, combine and split plans, and undo what an agent did
([Web page](docs/web-page.md)).

### Workflows and agent skills

Say these to your agent in your own words.

| When you want to... | Say something like | Skill |
| --- | --- | --- |
| Plan before building | "Create a plan to add search autocomplete" | `/plan-create` |
| Understand a plan and its risks | "Review the plan" | `/plan-review` |
| Start the work | "The plan's approved, start on it" | none needed |
| Think about a question later | "Move on" | `/move-on` |
| Track something you agreed on in chat | "Add that to the plan" | `/update-tasks` |
| Give a side quest its own plan | "Spin that off into a new plan" | `/plan-spinoff` |
| Finish up | "Close the plan" | `/plan-complete` |
| Have your replies on the page picked up | "Listen for my replies" | `/gad-respond` |

### Core concepts

- **Plans.** Plans are lightweight groups of tasks. They're a little like projects, but
  smaller. They're also a little like implementation plans that let you shape the design.
  - **Tasks and phases.** Tasks are numbered items for the agent to do, and phases are named
    groups of tasks, so you can look at the work in sequence and thematically.
  - **Work Log.** A written log of what the agent did. Supplements agent traces and commit
    history by storing learnings and decisions.
  - **Artifacts.** Additional context, research notes, and Markdown design files. These include
    design docs, mockups, research notes, and links to JIRA issues or third-party sources.
  - **Future TODOs.** Notes to the future. Good for action items the agent raises but you don't
    want to do. Just say "add as a todo", and check that it's updated in the plan.
- **Blockers.** Blockers are a key function in gad. Blockers are questions or manual actions
  that the agent has for you. You can think of them as tasks, but we keep them as their own
  data type, out of the agent's task list and instead in a Blockers tab within each plan, and
  across plans.
- **Requests.** These are open-ended changes you want your agent to make. You can make a
  request about one plan, or across plans. Think about it as a message you send to an agent.
  Right now, gad sends the request to `claude -p`. They're meant for things like "close XYZ
  plans after reviewing", "create this plan", "rewrite this task", or "tell me how the code
  does XYZ". They let you have conversations with agents outside your main sessions.
- **Workstations.** This is a combination of repository, worktree (branch/path) and machine.
  This is a loose proxy for which agent is working on it.

### Tips

- The web interface is helpful but optional. You can simply use gad as a structured way to
  store plans, and continue to work primarily in your agent interface.
- The web interface currently has some rough edges: the Request interface is still a bit clunky
  in how it works with agents, and it's usually easier to work directly with your agent to make
  changes to gad.
- Plans are malleable concepts: they can be big or small. They could focus on research, design
  or implementation. They can stand in isolation, or you can have a hierarchy of plans that
  multiple agents share.
- Plan tagging helps organize plans thematically, but you can also link plans and tasks
  together.
- Plans can be useful at different zoom levels. They can be a low level plan that requires a
  lot of work around a specific module. Or they can be a high level plan that manages many
  agents, over many days, with a queue of projects.

### Configuration

gad needs none. Global settings are in `~/.config/gad/config.toml`, and a repo's
`<repo>/.config/gad/config.toml` overrides them, key by key, inside that repo.

```sh
gad config init          # optional: create the global config, with an example of
                         # every setting beside it
gad config init --repo   # create a repo's config, to override the global one there
gad config show          # what's in effect, and where each value came from
```

Every repo shares one database. A repo that sets its own drops out of the shared list of what's
waiting on you. All settings: [config.example.toml](docs/config.example.toml).

### Update and remove

gad updates itself about once a day.

```sh
gad update      # update gad now
gad uninstall   # remove gad, and keep your plans and config
```

The skills don't update themselves: run `gad skills install --replace --yes`, which also replaces
your own edits to them. `gad uninstall` also leaves them, so delete their folders from
`~/.claude/skills/` (or a repo's `.claude/skills/`, for `--scope repo`). To delete your plans and
backups too, for good: `gad uninstall --all --yes`.

## Security

Read [SECURITY.md](SECURITY.md). By default gad starts no agent: what you send on the web page waits for your own
agent session, which picks it up with `/gad-respond` and the `gad` command line. The agents that `gad serve` can start
instead (`serve.agents = true`) have a full shell, as you, with your own Claude Code login and plan.

## Development

Needs Go 1.21 or later, and Node 22.12 or later for the web UI.

```sh
make tools hooks   # install the pinned tools and the git hooks
make ui dev        # build the web UI and bin/gad, and give the checkout a database of its own
bin/gad serve             # show the plans in a web page, reloading as you edit the code
make ci            # the checks CI runs
```

Issues are welcome; pull requests aren't open yet: [CONTRIBUTING.md](CONTRIBUTING.md).

## Docs

`gad --help` lists the commands. Your plans are in `~/.config/gad/`, so
[back that up](docs/cli.md#backups), and any database that a repo sets for itself.

- [CLI reference](docs/cli.md): commands, [config](docs/cli.md#config-database-and-logs),
  [updates](docs/cli.md#updates) and [uninstall](docs/cli.md#uninstall) in full
- [Web page](docs/web-page.md): `gad serve`, the daemon, and the agents the page runs
- [Plan skills](docs/plan-skills.md): what each does, and installing only some
- [One server for several machines](docs/servers.md)
- [Local development](docs/local_gad.md) and [releasing](docs/releasing.md)
- [Schema](docs/guidelines/schema.md) and [CLI](docs/guidelines/cli-interface.md) conventions
- [Supported features](docs/work-in-progress.md): what's new or unfinished

## About the author

Gad is built by [@0xandrewshu](https://github.com/0xandrewshu).

## License

[MIT](LICENSE). gad contains code under other licenses:
[THIRD_PARTY_NOTICES.txt](docs/THIRD_PARTY_NOTICES.txt).
