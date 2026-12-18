# Work in progress

What's new, rough or not finished in gad.

## The "move on" skill

Use `/move-on` when an agent asks you something you want to think about, and you'd rather it kept working.
The agent:

1. files each thing it's waiting on you for in the plan, with the background, the options and its recommendation,
   holding up only the tasks that need the answer,
2. brings task statuses up to date, and looks for more work that doesn't depend on your answer,
3. schedules checks for what it's waiting on, such as CI or your answers (they end with the agent's session),
4. starts the next task.

You answer later on the plan's Blockers tab in `gad serve`. Install it as the [README](../README.md) says for the
other skills; it uses `plan-create`'s conventions, so copy that one too. The skill is
[`.claude/skills/move-on/SKILL.md`](../.claude/skills/move-on/SKILL.md).

The steps that refresh statuses, open up more work and schedule checks haven't been run on a live plan yet.

## Hosting gad on a private network

You can run one gad server and reach it from your other machines over a private network you trust, such as
Tailscale. **The page has no login, and whoever reaches the API port can act as you, including running commands on
the server through agents.** So share it only with machines and people you'd give a shell, and never expose it to
the internet.

gad keeps listening on 127.0.0.1. Put a TLS proxy on the private network in front of the API port (8990). With
Tailscale, that's `tailscale serve` (not Funnel, which is public):

```sh
tailscale serve --bg 8990
```

Then list the server's name in its global config, `~/.config/gad/config.toml`, so gad answers to it:

```toml
[serve]
hosts = ["box.your-tailnet.ts.net"]
```

and join each other machine with `https://box.your-tailnet.ts.net` as the server's URL.
[One server for several machines](servers.md) has the steps, and how to open the page from another machine. The
Tailscale command above hasn't been tested with gad.

## Only Claude is supported

gad's agents, the ones `gad serve` and the daemon start, run Claude Code (`claude -p`), with your own login. The
skills are written for Claude Code too. Other agents aren't supported for now.

## Not finished yet

- **Commands through a server:** `requests`, `plans copy`, `delete` and `files`, and adding a blocker or a file to
  a request, only work on the server's machine.
- **Requests on several machines:** they run on the server's machine only, and so does "Request changes" on a
  question.
- **Page login:** there is none.
- **Change history:** it covers plans and what's in them (phases, tasks, notes, blockers, links, comments and
  artifacts), not requests, agent runs, machines or workspaces. So a change to a request's priority can't be undone as a
  plan's can. The changes a request makes to plans are recorded, and can be undone.
- **Plan skills:** recent changes to how they close, replace and review plans haven't been run.
