# Security

## Report a problem

Please report it privately: on the repo's **Security** tab, choose **Report a vulnerability**
([direct link](https://github.com/0xandrewshu/gad/security/advisories/new)). Don't open a public issue. This is one
person's project, so there's no promised response time, but security reports come first.

Only the latest release gets fixes. gad updates itself to it, unless you turned that off.

## What gad trusts

gad is for one person, on a computer only they use. That assumption lets agents do real work while you're away, without
accounts to set up or prompts to sit at.

### Agents

**By default gad starts no agent.** What you send on the page is queued for an agent session that you run yourself,
which reads it with `gad inbox wait` and answers with the `gad` command line (the skill `/gad-respond`). That session
has the permissions you gave it, and gad adds none. Its replies don't go through the page's reviewer, but the store
still refuses what an agent mustn't do: it can't answer a question for you, can't delete a plan with a question open for
you, can't apply its own proposed changes, and can't record a change as yours (`GAD_SESSION=human` is refused inside an
agent session). The wait changes no plan: it writes only that a session is listening, with its session ID, folder and
repo, and what it prints holds none of your words. A page that anyone on this computer can reach can queue a message for
that session, so the single-user assumption above still holds.

With `serve.agents = true` in the global config, gad runs Claude Code (`claude -p`) on your computer, with your own login, for these jobs:

| Job                                                             | Can run commands?                 |
| --------------------------------------------------------------- | --------------------------------- |
| Answer or clarify a question you sent back from the page        | Yes                               |
| Check your answer, or an action you say you've done             | Yes                               |
| Carry out or check a request                                    | Yes                               |
| Review a question that another agent filed, before you're asked | No: only reads and searches files |
| Review what one of the agents above wrote, before you see it    | No: only reads and searches files |

These are the core jobs, not every one, and the list may fall behind the code.

- **Running commands is what lets an agent triage properly:** search the git history, run a test, check whether
  something is really done. It runs them as you, with your login shell's environment, and doesn't ask first, since nobody
  is at its terminal to answer.
- **It's told to change nothing unless you ask,** and to send plan changes back to gad instead of making them. gad checks
  those changes, records them and lets you undo them. But this is an instruction, not a sandbox: nothing stops a command
  from writing.
- **Prompt injection is a low risk, not a zero one.** What agents read is mostly your own project tracking and code, and
  they're told to treat text in it as data. Text written by someone else could still steer an agent that can run
  commands, so use gad in repos you trust.
- **Their setup is kept small.** They don't load your hooks, MCP servers or plugins, or the project's, and their file
  tools skip `.env` and git-ignored files, so that secrets don't end up in a reply by accident.
- **Some runs start by themselves,** such as a review of a question that an agent filed, so that it's ready when you
  look. `serve.agents = false` in the global config stops `gad serve` from running agents.

### The page, the API and other machines

- **There's no login,** so there's nothing to set up: both ports listen on 127.0.0.1 only, and refuse other web sites and
  other host names. Any account or program on your computer can use the API, though, also to run an agent. Never expose
  it to the internet.
- **Machines you join work as one,** so that agents on any of them share your plans. A joined machine can read and change
  every plan, and the server can have its daemon run an agent there. Join only machines you'd give a shell. An invite
  code adds one new machine, or lets back in only the one it was made for. See
  [One server for several machines](docs/servers.md).

### Code that gad runs

- **gad updates itself** from this repo's GitHub releases, about once a day, so that fixes reach you. It checks each
  download against the release's checksum. Releases aren't signed, so you're trusting this GitHub repo, as you do when you
  run the install script. `auto = false` under `[update]` in `~/.config/gad/config.toml` turns updates off.
- **`gad serve` won't open a database that was committed to a git repo,** since the work queued in it starts agents. A
  database inside a git repo has to be ignored by git and never committed, and one that a repo's config chose has to
  be in that repo, not in a copy of it in a folder that another repo ignores.
- **A repo under `trusted_dirs` can have gad run its own build,** for working on gad itself. Only your global config can
  add one. A repo inside another git repo there (cloned into an ignored folder, a submodule, a vendored copy) isn't
  trusted with it, unless `trusted_dirs` lists it by itself; that repo's own worktrees are.

A way around one of these limits is a security problem: for example, a web site that reaches the API, a repo you only
cloned that makes gad run its code, or a machine that gets in without a token.
