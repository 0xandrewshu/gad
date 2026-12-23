# One server for several machines

One machine, the server, keeps the database and runs `gad serve`. Every other machine joins it once and from then on
sends its commands there, so agents on a laptop and on a desktop work on the same plans. Each change still names the
machine, workspace and session it came from.

1. **Make the server reachable.** `gad serve`, and the daemon, open two ports on 127.0.0.1 only: the page on 8989, and
   the API on 8990, which other machines use. Expose only the API port. Each call from another machine's gad needs that
   machine's token (the join, its code), and with one a machine can read and change every plan, and run the agents the
   page sends it. **The page's own calls need no token, and the API port answers them too. Until the page has a login,
   whoever reaches that port can act as you, including running commands on the server through agents.** Share it only
   with devices you trust.

   Either put a TLS reverse proxy in front of the API port, on a private network that only your devices can reach
   (Caddy, nginx or any other that terminates https and forwards to 127.0.0.1:8990), and list the name it passes on in
   the server's global config, so gad answers to it. A name is a bare host name, with no scheme or port:

   ```toml
   [serve]
   hosts = ["box.example.com"]
   ```

   With Caddy, a Caddyfile of three lines does the proxying (`tls internal` makes a certificate from Caddy's own
   authority, which each other machine then has to trust; leave it out for a public name):

   ```
   box.example.com {
       tls internal
       reverse_proxy 127.0.0.1:8990
   }
   ```

   or, with no proxy, open an SSH tunnel from the server to each other machine (`ssh -N -R 8990:localhost:8990
   <machine>`) and use `http://localhost:8990` there, which needs no `serve.hosts`. A tunnel opened from the other
   machine (`ssh -N -L 8990:localhost:8990 box`) works too.

   The page is meant to be opened on the server itself. To open it elsewhere, forward both ports unchanged, as `ssh -N
   -L 8989:localhost:8989 -L 8990:localhost:8990 box` does, and open http://localhost:8989: the page calls the API on
   the port gad listens on, at the host name you opened it with, and the API refuses a page at any other port.

2. **Invite.** On the server, `gad machines invite` prints a one-time code (it expires after an hour, or `--expires`
   from 1m to 168h). Pass it over by hand. Anyone with the code can join until it's used.
3. **Join.** On the other machine, name the server in its global config, `~/.config/gad/config.toml`, and pick it:

   ```toml
   [server]
   name = "box"

   [servers.box]
   url = "https://box.example.com"   # or "http://localhost:8990" through the tunnel
   ```

   then run `gad machines join box <code>`. It sends the machine's ID and name, from `~/.config/gad/machine.toml`, and
   keeps the token the server answers with in `~/.config/gad/servers.toml` (mode 0600); the server keeps only its
   hash. To use the server only for some commands, leave out `[server] name` and set `GAD_SERVER=box` for them, or
   pick it in a trusted repo's `.config/gad/config.toml`.
4. **Name it.** The server calls a machine by its hostname. On the server, `gad machines update <machine>
   '{"title": "studio"}'` renames it everywhere, history included.

**What runs where.** Through a server, gad sends the command and what it read to the server, which runs it on its
database and answers with what the command prints, so its output, errors and exit codes are the same. What the
command reads or writes on this machine stays here: `sync push` reads the plan files here and `sync pull` writes them
here, `artifacts --dir` reads its folder here, and the session, checkout, branch and commit are this machine's. These
go through a server: `plans` (but `copy`, `delete` and `files`), `phases`, `tasks`, `notes`, `blockers`, `links`,
`comments`, `artifacts`, `runs`, `workspaces`, `changes list` and `changes undo`, and `sync push` and `pull`.
`requests` and `plans copy`, `delete` and `files` refuse, as do the `machines` commands, which run on the server's machine; `--db` with a
database here runs any command on that database instead. `config`, `db`, `serve`, `daemon` and `update` are
about this machine, and never go to the server.

Each call carries the machine's token, and the server takes the machine from it, never from what the client says;
`GET /api/v1/machines/me` names it. Before its first call, gad checks that the server answers its protocol (`GET
/api/version` lists them), and if not, says which side to update. Update the server first: it keeps answering the
protocol before its own while the clients catch up. A body over 32 MB is refused before it's sent, and nothing is
saved. A call that times out (2 minutes) fails and names the server, but the server may have saved a write before it
answered: check the plan, or `gad changes list`, before trying it again. gad doesn't follow redirects to or from a
server. Both sides log each call with the same `request_id`.

**Revoking.** `gad machines revoke <machine>` on the server stops a machine's token at once (a lost laptop): its
calls are refused, naming it. The machine and its history stay. A plain code only adds a new machine: to let a
known one back in, revoked or one that lost its token, make a code for it, `gad machines invite --machine <machine>`.
It joins again with that code, keeping its ID, name and history, and its old token stops working. No code lets in
another machine than the one it names, and a join can't claim the server's own machine.

**The page.** The server's page lists every machine under Admin, Machines (`/admin/machines`), and names the machine first
wherever work is shown: on the plans list, with a filter, on a plan's summary and task list, and on Activity, with a
filter. It doesn't do everything yet:

- It needs no token: anyone who can reach it through a listed name can act as you on it. Keep it on a private network.
- Requests are made and run on the server's machine only.

## Agents on the other machines

What you submit to an agent on the server's page can run on any joined machine, with that machine's checkout and
Claude login. Each such machine runs a client daemon.

**Set up a machine** that has joined, has used the repo with gad, and has `claude` installed and logged in:

```sh
gad daemon start    # an installed release: runs the daemon now and at each login
gad daemon status   # the server, when it last answered, and why the last try failed
gad daemon poll     # or run it by hand, in the foreground, to watch it
```

Where the global config picks a server, `gad daemon start` runs the poller in place of `gad serve`. Its agents get
the environment your login shell sets up in their checkout (`docs/web-page.md`, "Agents in `gad serve`"). The service
also keeps the `PATH` of the shell you ran it in, as the fallback when your shell can't be read. The daemon asks the
server every 5 seconds and runs at most 2 agents at a time, or as many as `agents.parallel` in that machine's own
global config says. The models and efforts are also that config's (`agents.author`, and `agents.reviewer` for the agent
that reads what the author wrote). The Admin page's **Machines** tab shows which are polling.

**Who has a question.** The server decides, and each step answers or times out, so a question never waits for
nobody. It goes to the first of these, and moves on to the next when that one declines or doesn't take it within 15
seconds (its daemon has no free slot, say), or when its daemon goes silent before it was handed the job:

1. the machine that changed the plan last, if its daemon polled in the last minute and it has used the plan's repo,
2. else another such machine, the one that used the repo most recently first, one after the other,
3. else the server itself, in a checkout of the repo on its own computer, if it has Claude Code,
4. else the question comes back to you, with every reason in order ("beta: it has no checkout of github.com/acme/shop.
   alpha: it didn't take the job within 15s. No other machine ...").

A daemon declines a job when it has no checkout of the repo, or Claude Code isn't installed there. `serve.agents =
false` (the default) in the server's global config stops step 3: the server then runs no agents at all, and a
reply that no daemon takes waits for an agent session that listens (`gad respond`, or `/gad-respond`). Step 3 needs no daemon
anywhere: a server that none has polled runs agents itself, and a question it can't run comes back to you at once.

**While it runs,** the question shows the machine, under its title and in the list, and **Stop** reaches the daemon at
its next poll. It comes back to you, with your answer kept, when:

- nothing is heard from the daemon for a minute (it stopped, or the machine sleeps or is offline),
- the run fails: Claude Code isn't logged in there, you hit your usage limit, or it takes over 10 minutes,
- no machine could take it at all.

The server writes each prompt, with the whole plan in it, and saves the reply. The daemon only runs Claude in its
checkout. A reply that has to be reviewed, or rewritten, isn't saved yet: the server answers it with the next prompt, and the
daemon goes on with that in the same slot. An older daemon doesn't know about next prompts, so what its agents write is
saved as it is, with a note that nobody checked it: update gad on that machine to end that.

Questions that agents file with `gad` on these machines are reviewed by the server's own agents, not by a daemon's. So the server
needs a checkout of the plan's repo for that: without one, you're asked after 30 seconds, as it was filed. The server can make a daemon run an agent, so join only a server you trust.

Only questions on plans work this way. Requests, and "Request changes" on a question, still run on the server's
machine or wait for the next agent.
