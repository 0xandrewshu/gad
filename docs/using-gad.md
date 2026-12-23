# Using gad

The README has the quickstart and a typical day. This page has the rest: what to say to your agent, the ideas gad is
built on, tips, configuration, and updating or removing it.

## What to say, and the skill that does it

Say these to your agent in your own words.

| When you want to...                     | Say something like                         | Skill            |
|-----------------------------------------|--------------------------------------------|------------------|
| Plan before building                    | "Create a plan to add search autocomplete" | `/plan-create`   |
| Understand a plan and its risks         | "Review the plan"                          | `/plan-review`   |
| Start the work                          | "The plan's approved, start on it"         | none needed      |
| Think about a question later            | "Move on"                                  | `/move-on`       |
| Track something you agreed on in chat   | "Add that to the plan"                     | `/update-tasks`  |
| Give a side quest its own plan          | "Spin that off into a new plan"            | `/plan-spinoff`  |
| Finish up                               | "Close the plan"                           | `/plan-complete` |
| Have your replies on the page picked up | `gad respond`, in a terminal, or "Listen for my replies" | `/gad-respond`   |

What each skill does, and installing only some of them: [Plan skills](plan-skills.md).

The web page can also close, combine and split plans, and undo what an agent did ([Web page](web-page.md)).

## Core concepts

- **Plans.** Plans are lightweight groups of tasks. They're a little like projects, but smaller. They're also a little
  like implementation plans that let you shape the design.
  - **Tasks and phases.** Tasks are numbered items for the agent to do, and phases are named groups of tasks, so
    you can look at the work in sequence and thematically.
  - **Work Log.** A written log of what the agent did. Supplements agent traces and commit history by storing
    learnings and decisions.
  - **Artifacts.** Additional context, research notes, and Markdown design files. These include design docs,
    mockups, research notes, and links to JIRA issues or third-party sources.
  - **Future TODOs.** Notes to the future. Good for action items the agent raises but you don't want to do. Just
    say "add as a todo", and check that it's updated in the plan.
- **Blockers.** Blockers are a key function in gad. Blockers are questions or manual actions that the agent has
  for you. You can think of them as tasks, but we keep them as their own data type, out of the agent's task list
  and instead in a Blockers tab within each plan, and across plans.
- **Requests.** These are open-ended changes you want your agent to make. You can make a request about one plan, or
  across plans. Think about it as a message you send to an agent. Right now, gad sends the request to
  `claude -p`. They're meant for things like "close XYZ plans after reviewing", "create this plan", "rewrite this
  task", or "tell me how the code does XYZ". They let you have conversations with agents outside your main sessions.
- **Workspaces.** This is a combination of repository, worktree (branch/path) and machine. This is a loose proxy for
  which agent is working on it.

## Your replies

What you send on the page (an answer to a question, a reply to an action, a message on a request) is queued for an agent
session of yours: gad starts none by default. `gad respond`, run in a terminal, opens a Claude Code session that listens;
`/gad-respond` makes a session you already have listen. Either runs `gad inbox wait` in the session's background, which
wakes it when something is queued, or after 50 minutes to be started again.

- **One session for every repo.** By default it listens for your replies in every repo, and for requests about no plan,
  so one session is enough. It can run in any repo or folder; one kept for it, or in your notes or knowledge base, stays
  out of the way of your coding sessions. It acts with `gad` commands from where it is. For code work in another repo it
  uses a checkout of that repo (`gad workspaces list --all-repos`), or tells you where to run it.
- **One repo only.** `/gad-respond repo` listens for the repo it runs in. Where both kinds run, the repo's own session
  gets a reply first, for 2 minutes, since it can do code work there.
- **What it costs.** Each wake re-reads the whole session, mostly from the prompt cache, so the cost goes with how many
  times it wakes and how large the session is. Idle, it wakes once every 50 minutes: under the hour that the cache lasts,
  so a wake reads the cache instead of writing it again. A session whose cache lasts only minutes writes it again at each
  wake. `gad respond` gives the session an auto-compact window of 200k tokens (`--compact`), so it compacts seldom and
  never grows past that; in a session you already have, a `/clear` between batches of replies keeps it small.
- **After a restart.** The wait doesn't outlive a closed terminal: run `gad respond` again, or `/gad-respond` after a
  resume. The page's top bar says whether a session is listening.

More: [Web page](web-page.md#replies-for-your-own-agent-session), and `gad inbox wait --help`.

## Tips

- The web interface is helpful but optional. You can simply use gad as a structured way to store plans, and continue to
  work primarily in your agent interface.
- The web interface currently has some rough edges: the Request interface is still a bit clunky in how it works with
  agents, and it's usually easier to work directly with your agent to make changes to gad.
- Plans are malleable concepts: they can be big or small. They could focus on research, design or implementation. They
  can stand in isolation, or you can have a hierarchy of plans that multiple agents share.
- Plan tagging helps organize plans thematically, but you can also link plans and tasks together.
- Plans can be useful at different zoom levels. They can be a low level plan that requires a lot of work around a
  specific module. Or they can be a high level plan that manages many agents, over many days, with a queue of projects.
- If you have a lot of blockers, ask your agent to triage them, so you get the best value for your time. It can look
  across your agents, repositories and questions to find what's slowing your agents down.

## Configuration

gad needs none. Global settings are in `~/.config/gad/config.toml`, and a repo's `<repo>/.config/gad/config.toml`
overrides them, key by key, inside that repo.

```sh
gad config init          # optional: create the global config, with an example of every setting beside it
gad config init --repo   # create a repo's config, and print the lines for its AGENTS.md
gad config show          # what's in effect, and where each value came from
```

Every repo shares one database. A repo that sets its own drops out of the shared list of what's waiting on you. All
settings: [config.example.toml](config.example.toml).

## Running the page

```sh
gad daemon start   # in the background, also after a login
gad serve          # in the foreground, until Ctrl-C
```

Both show it at http://localhost:8989. More: [Web page](web-page.md).

## Update and remove

gad updates itself about once a day.

```sh
gad update      # update gad now
gad uninstall   # remove gad, and keep your plans and config
```

The skills don't update themselves: run `gad skills install --yes` again. It skips a skill that differs from the new gad's,
so add `--replace` to take the new ones, which also replaces your own edits to them. For skills installed in a
repo with `--scope repo`, run it there with `--scope repo` too. `gad uninstall` leaves them, so delete their
folders from `~/.claude/skills/` (or from a repo's `.claude/skills/`, for `--scope repo`). To delete your plans and backups too, for good: `gad uninstall --all --yes`.
