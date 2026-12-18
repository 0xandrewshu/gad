# Using gad

The README has the quickstart and a typical day. This page has the rest: what to say to your agent, the ideas gad is
built on, tips, configuration, and updating or removing it.

## What to say, and the skill that does it

Say these to your agent in your own words.

| When you want to...                   | Say something like                         | Skill            |
|---------------------------------------|--------------------------------------------|------------------|
| Plan before building                  | "Create a plan to add search autocomplete" | `/plan-create`   |
| Understand a plan and its risks       | "Review the plan"                          | `/plan-review`   |
| Start the work                        | "The plan's approved, start on it"         | none needed      |
| Think about a question later          | "Move on"                                  | `/move-on`       |
| Track something you agreed on in chat | "Add that to the plan"                     | `/update-tasks`  |
| Give a side quest its own plan        | "Spin that off into a new plan"            | `/plan-spinoff`  |
| Finish up                             | "Close the plan"                           | `/plan-complete` |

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
- **Workstations.** This is a combination of repository, worktree (branch/path) and machine. This is a loose proxy for
  which agent is working on it.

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

The skills don't update themselves: run `gad skills install` again. It skips a skill that differs from the new gad's,
so add `--replace` to take the new ones, which also replaces your own edits to them. For skills installed in a
repo with `--project`, run it there with `--project` too. `gad uninstall` leaves them, so delete their
folders from `~/.claude/skills/` (or from a repo's `.claude/skills/`, for `--project`). To delete your plans and backups too, for good: `gad uninstall --all --yes`.
