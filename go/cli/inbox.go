package cli

import (
	"context"
	"flag"
	"fmt"
	"os/signal"
	"syscall"
	"time"

	"gad/internal/ops"
	"gad/internal/store"
)

// The inbox: what the page queues for an agent that the user's own session runs (docs/history.md, "Waiting for the user's reply").

const (
	// inboxLimit is how long gad inbox wait waits by default: under the hour that a session's prompt cache lasts, so the
	// wake that renews the wait reads the session from the cache instead of writing it again.
	inboxLimit    = 50 * time.Minute
	inboxInterval = 1 * time.Second // how often it looks
)

// inboxBeat is how often the wait tells the page that it is listening: well inside store.ListenerFresh.
const inboxBeat = 15 * time.Second

// inboxBusy is how long the wait is held up at most by its first heartbeat, when another writer is in the way. Heartbeats
// go on beside the wait, for the 5 seconds that a write tries, so that it ends on time (--limit).
const inboxBusy = 500 * time.Millisecond

// listenerTitle is what the page shows for a session: the folder it waits in, with the home directory written as ~.
func listenerTitle(cwd string) string {
	if cwd == "" {
		return "unknown folder"
	}
	return cwd
}

// inboxNext is in every result, so that a session that lost the thread of its loop (a /clear forgets why a wait was
// started) takes it up again from the output alone.
const inboxNext = "when you have handled it (or if nothing is queued), run gad inbox wait%s again in the background"

// runInboxWait is `gad inbox wait`: it looks every second for something queued for an agent, in every repo (--scope
// global, the default) or in this one (--scope repo, or --repo), and prints a pointer to it, or, when nothing comes
// within --limit, says so. A wait on every repo leaves a reply to a fresh listener of its repo's own for a while
// (store.InboxHeadStart). Both exit 0: gad's exit 3 means something else, and the
// JSON says which. It reads, and tells the page every inboxBeat that a session listens (the one write); the pointer holds
// none of the user's words: the agent reads the item with an ordinary gad command, and claims it with gad runs start.
// Those commands get the --db that the wait was given, and the next wait its scope too.
func runInboxWait(env Env, args []string) int {
	fs := newFlagSet(env, "gad inbox wait")
	dbPath := dbFlag(env, fs)
	scope := fs.String("scope", "global", "global waits for every repo's plans and for requests about none; repo for this folder's repo")
	repo := fs.String("repo", "", "the repo to wait for, as plans store it: it implies --scope repo")
	limit := fs.Duration("limit", inboxLimit, "stop waiting after this long, such as 30m")
	interval := fs.Duration("interval", inboxInterval, "how often to look")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "inbox wait: takes no argument")
	}
	if *limit <= 0 || *interval <= 0 {
		return usageError(env, "inbox wait: --limit and --interval want a positive duration, such as 30m")
	}
	if env.remoteFor(*dbPath) {
		return usageError(env, "inbox wait: this machine uses a gad server, and the wait reads the local database; run it where the database is")
	}
	if *scope != "global" && *scope != "repo" {
		return usageError(env, "inbox wait: --scope is global or repo, not %q", *scope)
	}
	scopeSet := false
	var onDB, again string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "db":
			onDB = " --db " + ops.ShellArg(*dbPath)
		case "scope":
			scopeSet = true
		}
	})
	if *repo != "" {
		if scopeSet && *scope != "repo" {
			return usageError(env, "inbox wait: --repo waits for one repo, and --scope says global")
		}
		*scope = "repo"
	}
	var repos []string // nil: every repo
	if *scope == "repo" {
		repos = env.repoNames(false)
		again = " --scope repo"
		if *repo != "" {
			repos, again = []string{*repo}, " --repo "+ops.ShellArg(*repo)
		}
		if len(repos) == 0 {
			return usageError(env, "inbox wait: --scope repo: this folder isn't in a git repo; pass --repo, or wait on every repo (--scope global)")
		}
	}
	again += onDB
	listening := "" // the listener's repo: "" for every repo
	if repos != nil {
		listening = repos[0]
	}
	st, code := openFor(env, *dbPath, "database", *dbPath)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // nothing to lose: the one write is a heartbeat
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	now := time.Now
	if env.Now != nil {
		now = env.Now
	}
	start := now()
	// The page shows whether anyone listens. A failed write isn't worth ending a wait for.
	beat := func() <-chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = st.Update(ctx, func(tx *store.Tx) error {
				return tx.SeeListener(ctx, store.Listener{
					Session: env.change.Session, Title: listenerTitle(env.change.Cwd), Repo: listening,
					Directory: env.change.Cwd, Agent: env.change.Agent,
				}, now())
			})
		}()
		return done
	}
	select { // a short wait tells too, if it can
	case <-beat():
	case <-time.After(min(inboxBusy, *limit)):
	}
	beats := time.NewTicker(inboxBeat)
	defer beats.Stop()
	for {
		var queued, held []store.Queued
		err := st.View(ctx, func(tx *store.Tx) (err error) {
			queued, held, err = ops.Inbox(ctx, tx, env.deps(), ops.InboxInput{Repos: repos, Session: env.change.Session})
			return err
		})
		if err != nil {
			return failOp(env, err)
		}
		waited := int(now().Sub(start).Seconds())
		result := func(v map[string]any) int {
			if len(held) > 0 {
				refs := make([]string, len(held))
				for i, q := range held {
					refs[i] = q.Plan + ":" + q.Number
				}
				v["held"] = refs
			}
			v["scope"], v["waited_seconds"], v["next"] = *scope, waited, fmt.Sprintf(inboxNext, again)
			return output(env, encodeIndented(v))
		}
		if len(queued) > 0 {
			q := queued[0]
			if q.Request {
				// Nothing to claim: the answer is what takes it out of the queue.
				ref := "r" + q.Number
				return result(map[string]any{
					"queued": true, "item": "request", "ref": ref, "repos": q.Repos, "step": "", "more": len(queued) - 1,
					"read": "gad requests get " + q.Number + onDB + " and gad comments list --request " + q.Number + onDB,
				})
			}
			ref := q.Plan + ":" + q.Number
			return result(map[string]any{
				"queued": true, "item": "blocker", "ref": ref, "repo": q.Repo, "step": q.Step, "more": len(queued) - 1,
				"start": "gad runs start " + ref + onDB, "read": "gad blockers get " + ref + onDB + " and gad comments list --blocker " + ref + onDB,
			})
		}
		left := *limit - now().Sub(start)
		if left <= 0 {
			// Its own code, so a session woken by the wait's end can tell from the exit code alone that nothing came,
			// and wait again without reading the output: one model call fewer per idle wake. Not with held replies,
			// which the session has to read to ask the user about.
			if code := result(map[string]any{"queued": false}); code != ExitOK || len(held) > 0 {
				return code
			}
			return ExitIdle
		}
		if !pause(ctx, min(*interval, left), beats.C, func() { beat() }) {
			return fail(env, "inbox wait: stopped after %s", fmt.Sprint(now().Sub(start).Round(time.Second)))
		}
	}
}

// pause waits for d, and runs beat at each tick of beats meanwhile, so that a long --interval doesn't make the wait look
// dead. False when ctx ended first.
func pause(ctx context.Context, d time.Duration, beats <-chan time.Time, beat func()) bool {
	over := time.NewTimer(d)
	defer over.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-beats:
			beat()
		case <-over.C:
			return true
		}
	}
}
