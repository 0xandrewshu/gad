package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"gad/api"
	"gad/internal/agent"
	"gad/internal/config"
	"gad/internal/plan"
	"gad/internal/store"
)

// runServe is `gad serve`: the API and the web page, on this machine only, until interrupted.
func runServe(env Env, args []string) int {
	env.cmd = "serve"
	if wantsHelp(args) {
		text, _ := helpText(nounHelpPath("serve"))
		return printHelp(env, text, ExitOK)
	}
	fs := newFlagSet(env, "gad serve")
	dbPath := dbFlag(env, fs)
	defaultPort, days := config.DefaultServePort, config.DefaultStaleDays
	if env.Config != nil {
		defaultPort, days = env.Config.ServePort, env.Config.StaleDays
	}
	port := fs.Int("port", defaultPort, "the port to listen on (default: serve.port from the config, else 4321)")
	dir := fs.String("dir", "", "the plans directory, whose files the page shows (default: plans/ in the git repo you're in)")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "serve: takes no arguments")
	}
	if *port < 0 || *port > 65535 {
		return usageError(env, "serve: --port %d: want 0 to 65535 (0 picks a free one)", *port)
	}

	root, err := devRoot(env)
	if err != nil {
		return fail(env, "serve: %v", err)
	}
	if root != "" {
		if _, err := exec.LookPath("node"); err == nil {
			return serveDev(env, fs, root)
		}
		tagged(env, tagUI, "Local gad, but dev mode needs Node, which isn't installed: showing the page as last built")
	}

	files, err := servedFiles(env, *dir)
	if err != nil {
		return fail(env, "serve: %v", err)
	}

	// Before the database, so a second `gad serve` fails without touching it.
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if errors.Is(err, syscall.EADDRINUSE) {
		return fail(env, "serve: port %d is in use; give another with --port", *port)
	}
	if err != nil {
		return fail(env, "serve: %v", err)
	}
	defer ln.Close() //nolint:errcheck // Serve closes it; this is for the returns before that
	st, err := openStore(env, *dbPath)
	if err != nil {
		return fail(env, "serve: %v", err)
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	by := env.userChange()
	st.SetChange(by)
	var user plan.Comment
	postedBy(env, &by, &user)

	agents := env.agents(files)
	defer agents.Close() // before the database: a run may be saving its reply

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{
		Handler:           api.New(api.Config{Store: st, StaleDays: days, Now: env.Now, Files: files, Agents: agents, User: user, Log: env.Logger}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	// ui/dev.js reads the first line, to know that gad is up.
	tagged(env, tagAPI, "Serving %s on port %d", *dbPath, ln.Addr().(*net.TCPAddr).Port)
	tagged(env, tagUI, "Open http://%s (Ctrl-C to stop)", ln.Addr())

	select {
	case err := <-failed:
		return fail(env, "serve: %v", err)
	case <-ctx.Done():
	}
	stop() // a second Ctrl-C kills gad at once
	// Requests take milliseconds; anything still open after this is an idle browser connection.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close() // gave up waiting; exiting closes the connections anyway
	}
	return ExitOK
}

// servedFiles is the checkout whose files the page shows: the one dir is in, or the one gad runs in.
// A plans directory that isn't there is fine: the page then says its files aren't in this checkout.
func servedFiles(env Env, dir string) (api.Files, error) {
	given := dir != ""
	if !given {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return api.Files{}, err
	}
	if info, err := os.Stat(abs); given && (err != nil || !info.IsDir()) {
		return api.Files{}, fmt.Errorf("--dir %s: not a directory", dir)
	}
	root := gitRoot(abs)
	if !given {
		abs = filepath.Join(root, "plans")
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return api.Files{}, err
	}
	f := api.Files{Root: root, Plans: filepath.ToSlash(rel)}
	// A directory given by name is shown for any plan: an archive of plans is often a git repo of its own.
	if r := env.repoAt(root); !given && r.Name != "" {
		f.Repos = []string{r.Name, r.Folder}
	}
	return f, nil
}

// agents are the ones that the page can start. They read the checkout whose files it shows, and only for
// that repo's plans, also with --dir.
func (env Env) agents(files api.Files) *api.Agents {
	repo := env.repoAt(files.Root)
	by := env.userChange()
	by.Actor, by.Agent, by.Session = "agent", "claude-code", ""
	by.Cwd = tildeHome(files.Root, env.Getenv("HOME"))
	c := api.AgentConfig{Runner: agent.Claude{}, Dir: files.Root, Change: by, Log: env.Logger}
	postedBy(env, &by, &c.By)
	if repo.Name != "" {
		c.Repos = []string{repo.Name, repo.Folder}
		c.By.Repo = &repo.Name
	}
	return api.NewAgents(c)
}

// userChange is who the page's answers are recorded as: the user. An agent may have started the
// server, so its name and session aren't used.
func (env Env) userChange() store.Change {
	_, host, user, cwd, session := env.provenance(humanSession)
	return store.Change{Actor: "user", Command: "serve", Host: host, User: user, Cwd: cwd, Session: session}
}
