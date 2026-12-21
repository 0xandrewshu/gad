package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"gad/internal/ops"

	"gad/api"
	"gad/internal/agent"
	"gad/internal/config"
	"gad/internal/gitrepo"
	"gad/internal/logx"
	"gad/internal/plan"
	"gad/internal/service"
	"gad/internal/store"
	"gad/web"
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
	defaultPort, defaultAPI, days := config.DefaultServePort, config.DefaultAPIPort, config.DefaultStaleDays
	if env.Config != nil {
		defaultPort, defaultAPI, days = env.Config.ServePort, env.Config.ServeAPIPort, env.Config.StaleDays
	}
	port := fs.Int("port", defaultPort, "the port to show the page on (default: serve.port from the config, else 8989)")
	apiFlag := fs.Int("api-port", defaultAPI, "the API's port, for the page and gad on other machines (default: serve.api_port from the config, else 8990; after a --port that isn't serve.port, the next free one)")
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
	if *apiFlag < 0 || *apiFlag > 65535 {
		return usageError(env, "serve: --api-port %d: want 0 to 65535 (0 picks a free one)", *apiFlag)
	}

	root, err := devRoot(env)
	if err != nil {
		return fail(env, "serve: %v", err)
	}
	if root != "" {
		// Here and not in the gad serve that dev mode runs, which starts again after each rebuild.
		refreshLocal(env, *dbPath)
		if hasNode() {
			return serveDev(env, fs, root)
		}
		tagged(env, tagUI, "Local gad, but dev mode needs Node, which isn't installed: showing the page as last built")
	}

	files, err := servedFiles(env, *dir)
	if err != nil {
		return fail(env, "serve: %v", err)
	}

	// Behind ui/dev.js the page is Vite's, so there's only the API to listen for.
	var ln, apiLn net.Listener
	var page int
	if env.devPagePort() != 0 {
		apiLn, err = listenAPI(*apiFlag, 0, false, false)
	} else {
		// Before the database, so a second `gad serve` fails without touching it.
		ln, err = net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
		if errors.Is(err, syscall.EADDRINUSE) && !flagSet(fs, "port") && env.daemonHas(*port) {
			if beside := listenAfter(*port); beside != nil {
				ln, err = beside, nil
				tagged(env, tagAPI, "The gad daemon has port %d, so this one is on %d", *port, ln.Addr().(*net.TCPAddr).Port)
			}
		}
		if errors.Is(err, syscall.EADDRINUSE) {
			return fail(env, "serve: port %d is in use; give another with --port", *port)
		}
		if err != nil {
			return fail(env, "serve: %v", err)
		}
		defer ln.Close() //nolint:errcheck // Serve closes it; this is for the returns before that
		page = ln.Addr().(*net.TCPAddr).Port
		// A gad serve that isn't on serve.port, for example beside the daemon, doesn't take the config's API port either. The
		// daemon does: a service written before there were two ports names no API port, and gad daemon status asks the
		// config's. A page that's on the API's own port moves the API, daemon or not.
		daemon := env.Getenv(service.EnvDaemon) != ""
		moved := !flagSet(fs, "api-port") && (page == *apiFlag || page != defaultPort && !daemon)
		apiLn, err = listenAPI(*apiFlag, page, *port == 0, moved)
	}
	if errors.Is(err, syscall.EADDRINUSE) {
		// Copied to the log as an error, which is where to look when a daemon's page stops answering after an update.
		return fail(env, "serve: port %d, for the API, is in use, so neither the page nor the API started; free it, or give another with --api-port", *apiFlag)
	}
	if err != nil {
		return fail(env, "serve: the API port: %v", err)
	}
	defer apiLn.Close() //nolint:errcheck // Serve closes it; this is for the returns before that
	code, restart := env.serve(ln, apiLn, files, *dbPath, days)
	if restart == "" {
		return code
	}
	// Everything is closed by now, so the new gad can have it.
	if env.Logger != nil {
		env.Logger.Info("restarting", "exe", restart)
	}
	return fail(env, "serve: can't restart: %v", become(restart, os.Args, page, apiLn.Addr().(*net.TCPAddr).Port))
}

// whyDatabaseIsChecked starts the error of checkDatabaseSource, so that whoever is stopped knows what from.
const whyDatabaseIsChecked = "gad serve runs agents on your computer for the work queued in its database, so it " +
	"only opens a database that nobody else could have put there through a git repo"

// checkDatabaseSource stops gad serve from opening a database that someone else may have written.
//
// The danger: the database holds queued work, and gad serve starts an agent with a shell for it, without asking.
// Someone can put a database with their own instructions in a git repo. If you clone that repo and run gad serve
// there, their instructions would run on your computer.
//
//   - Your shared database (db.path in your global config) is always allowed.
//   - Any other database inside a git repo must be ignored by git and never committed (CheckNeverCommitted).
//   - One that a repo's config chose must also be in that repo (CheckChosenBy): a downloaded copy of a repo inside a
//     folder that another repo ignores would pass the check above.
//   - A database outside every git repo is allowed, unless a repo's config file is what chose it: that's how a
//     downloaded copy of a repo, without its .git, would look. The database of the checkout this gad was built in
//     isn't a config's choice: whoever runs a checkout's build already runs its code.
func (env Env) checkDatabaseSource(db string) error {
	chosenBy := "" // the repo whose config chose it
	if c := env.Config; c != nil {
		if filepath.Clean(db) == filepath.Clean(c.SharedDB) || sameFile(db, c.SharedDB) {
			return nil
		}
		if src := c.Sources[config.KeyDBPath]; db == c.DBPath && (src == config.SourceRepo || src == config.SourceBuildFile) {
			chosenBy = c.RepoRoot
			if src == config.SourceBuildFile {
				chosenBy = c.BuildRoot
			}
		}
	}
	err := gitrepo.CheckNeverCommitted(context.Background(), db)
	if errors.Is(err, gitrepo.ErrNotInRepo) && chosenBy == "" {
		return nil
	}
	if err == nil && chosenBy != "" {
		err = gitrepo.CheckChosenBy(context.Background(), db, filepath.Join(chosenBy, config.RepoDir, config.FileName))
	}
	if err != nil {
		return fmt.Errorf("%s. Not using the database %s: %w", whyDatabaseIsChecked, db, err)
	}
	return nil
}

// daemonHas reports whether the gad daemon runs on port. Its page sends people to a gad serve in a plan's repo, so
// that one has to work beside it.
func (env Env) daemonHas(port int) bool {
	m, err := env.services()
	if err != nil {
		return false
	}
	s, err := m.State(context.Background())
	if err != nil || s.PID == 0 || s.Port != port {
		return false
	}
	_, pid := served(context.Background(), port)
	return pid == s.PID
}

// listenAPI opens the API's port: port itself, or, for a gad serve that moved off serve.port, the first free one after
// the page's. With --port 0 and no --api-port it's any free one.
func listenAPI(port, page int, anyPage, moved bool) (net.Listener, error) {
	if moved && anyPage {
		port = 0
	} else if moved {
		if ln := listenAfter(page); ln != nil {
			return ln, nil
		}
		return nil, fmt.Errorf("none of the 10 ports after %d is free; give one with --api-port", page)
	}
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

// listenAfter takes the first free port of the 10 after port, or returns nil.
func listenAfter(port int) net.Listener {
	for p := port + 1; p <= min(port+10, 65535); p++ {
		if ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p))); err == nil {
			return ln
		}
	}
	return nil
}

// serve shows the page on ln and answers the API, for the page and gad on other machines, on apiLn, until interrupted.
// ln is nil behind ui/dev.js, where Vite shows the page. When gad was updated
// meanwhile, it returns the gad to restart as.
func (env Env) serve(ln, apiLn net.Listener, files api.Files, dbPath string, days int) (code int, restart string) {
	// Check before opening it: gad serve starts agents for the work queued in the database, without asking.
	if err := env.checkDatabaseSource(dbPath); err != nil {
		return fail(env, "serve: %v", err), ""
	}
	st, err := openStore(env, dbPath)
	var unmigrated *PrereleaseMigrationError
	if errors.As(err, &unmigrated) {
		return env.stayDown(err), ""
	}
	if err != nil {
		return fail(env, "serve: %v", err), ""
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	env.cleared()
	if m, err := env.machine(); err != nil {
		fmt.Fprintf(env.Stderr, "gad: warning: %v; the page's changes won't name this machine\n", err) //nolint:errcheck // stderr: nowhere left to report a failed write
	} else {
		env.self = m // one for the page and its agents, so they don't both make machine.toml
	}
	by := env.userChange()
	st.SetChange(by)
	var user plan.Comment
	postedBy(env, &by, &user)

	env.Logger = serveLog(env)
	agents := env.agents(files, dbPath)
	defer agents.Close() // before the database: a run may be saving its reply
	agents.WatchRequests(st)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var hosts []string
	if env.Config != nil {
		hosts = env.Config.ServeHosts
	}
	served := api.Config{
		Store: st, StaleDays: days, Now: env.Now, Files: files, Agents: agents, User: user, Version: buildVersion(), About: env.about(dbPath), Log: env.Logger, PollLog: env.PollLogger,
		Hosts: hosts, Machine: env.self.Known,
	}
	var watching sync.WaitGroup
	defer watching.Wait() // before the database closes
	watch, unwatch := context.WithCancel(ctx)
	defer unwatch()
	server := func(h http.Handler) *http.Server {
		return &http.Server{
			Handler:           h,
			ReadHeaderTimeout: 10 * time.Second,
			// A whole request, body included, as a client's call may take (callTimeout): a client that sends a body slowly,
			// or never finishes it, can't hold a connection and its memory open for long.
			ReadTimeout: 2 * time.Minute,
		}
	}
	served.APIPort = apiLn.Addr().(*net.TCPAddr).Port
	listeners, servers := []net.Listener{apiLn}, []*http.Server{nil}
	if ln != nil {
		served.PageOrigins = api.PageOrigins(ln.Addr().(*net.TCPAddr).Port, hosts)
		pageSide := web.New(web.Config{APIPort: served.APIPort, Hosts: hosts})
		if env.Logger != nil {
			pageSide = api.LogRequests(env.Logger, pageSide)
		}
		listeners, servers = append(listeners, ln), append(servers, server(pageSide))
	} else {
		served.PageOrigins = api.PageOrigins(env.devPagePort(), nil)
	}
	servers[0] = server(api.New(served))
	watching.Go(func() { served.WatchJobs(watch) }) // last: it copies served
	watching.Go(func() { served.WatchFiled(watch) })
	// A step of the start: the questions whose agent a server that stopped was running (api.RecoverRuns).
	started := env.now()
	watching.Go(func() { served.RecoverRuns(watch, started) })
	updated := make(chan string, 1)
	if _, exe, err := env.installed(); err == nil && env.started != nil {
		f := follow{
			exe: exe, started: env.started, agents: agents, every: lookEvery, drainFor: drainFor,
			try: func(ctx context.Context) error { return tryGad(ctx, exe, dbPath) },
			say: func(format string, a ...any) { tagged(env, tagAPI, format, a...) },
		}
		go func() {
			if f.wait(ctx) {
				updated <- exe
			}
		}()
	}
	failed := make(chan error, len(listeners))
	for i, l := range listeners {
		go func() { failed <- servers[i].Serve(l) }()
	}
	// ui/dev.js reads the first line, to know that gad is up.
	tagged(env, tagAPI, "Serving %s on port %d", dbPath, served.APIPort)
	if ln != nil {
		tagged(env, tagUI, "Open http://%s (Ctrl-C to stop)", ln.Addr())
	}

	select {
	case err := <-failed:
		return fail(env, "serve: %v", err), ""
	case restart = <-updated:
	case <-ctx.Done():
	}
	stop() // a second Ctrl-C kills gad at once
	// Requests take milliseconds; anything still open after this is an idle browser connection.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, s := range servers {
		if err := s.Shutdown(ctx); err != nil {
			_ = s.Close() // gave up waiting; exiting closes the connections anyway
		}
	}
	return ExitOK, restart
}

// devPagePort is the port Vite serves the page on, for a gad serve that ui/dev.js runs; else 0.
func (env Env) devPagePort() int {
	if env.Getenv(envServePlain) == "" {
		return 0
	}
	port, err := strconv.Atoi(env.Getenv(envDevPagePort))
	if err != nil || port < 1 || port > 65535 {
		return 0
	}
	return port
}

// about is what the Admin page's Runtime and Configs tabs show about this gad serve, which serves the database at dbPath.
func (env Env) about(dbPath string) api.About {
	a := api.About{Exe: env.exe(), StartedAt: env.now().UTC().Format(time.RFC3339), Database: dbPath}
	if abs, err := filepath.Abs(dbPath); err == nil {
		a.Database = abs
	}
	if env.Config != nil {
		a.SharedDB = env.Config.SharedDB
		shown, _ := env.configShown(env.Config) //nolint:errcheck // its mode is then empty, which the page shows as unknown
		a.Config = shown
		a.LogFile = filepath.Join(env.logDir(env.Config), logx.FileName)
	}
	return a
}

// servedFiles is the checkout whose files the page shows: the one dir is in, or the one gad runs in.
// Outside a git repo there's none, unless dir is given: the folder gad happens to run in has no plan's files.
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
		if !exists(filepath.Join(root, ".git")) { // gitRoot found no repo
			return api.Files{Plans: "plans"}, nil
		}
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

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// agents are the ones that the page can start. They read the checkout whose files it shows, and only for
// that repo's plans, also with --dir. When the repo isn't known there are none: no Repos would mean every plan.
func (env Env) agents(files api.Files, dbPath string) *api.Agents {
	var repo gitrepo.Repo
	if files.Root != "" {
		repo = env.repoAt(files.Root)
	}
	by := env.userChange()
	by.Actor, by.Agent, by.Session = "agent", "claude-code", ""
	by.Cwd, by.Place = tildeHome(files.Root, env.Getenv("HOME")), env.placeAt(files.Root)
	shell := env.shellEnv()
	merged := func(ctx context.Context, dir, branch string) ([]gitrepo.PR, error) {
		var environ []string
		if shell != nil {
			environ = shell(ctx, dir)
		}
		return ghMergedPRs(ctx, dir, branch, environ)
	}
	c := api.AgentConfig{Runner: agent.Claude{Gad: env.exe(), DB: dbPath, Env: shell, Log: env.Logger}, Change: by, Log: env.Logger, MergedPRs: merged}
	if env.MergedPRs != nil {
		c.MergedPRs = func(ctx context.Context, _, branch string) ([]gitrepo.PR, error) { return env.MergedPRs(ctx, branch) }
	}
	postedBy(env, &by, &c.By)
	c.Checkout = env.checkoutOf()
	c.Anywhere = env.Getenv(service.EnvDaemon) != ""
	if env.Config != nil {
		c.ReadDirs = env.Config.ReadDirs
		c.Parallel = env.Config.Agents.Parallel
		c.Author, c.Reviewer = agent.Model(env.Config.Agents.Author), agent.Model(env.Config.Agents.Reviewer)
		own := samePath(dbPath, env.Config.LocalDB()) && !samePath(dbPath, env.Config.SharedDB)
		if on, setting := env.Config.AgentsOn(own); !on {
			c.Off, c.OffBy, c.Runner = true, setting, noAgents{}
		}
	}
	if repo.Name != "" {
		c.Dir = files.Root
		c.Repos = []string{repo.Name, repo.Folder}
		c.By.Repo = &repo.Name
	}
	return api.NewAgents(c)
}

// shellEnv is the environment the user's shell sets up in a folder (shellenv), which logs to env.Logger; nil when env
// has no ShellEnv.
func (env Env) shellEnv() func(ctx context.Context, dir string) []string {
	if env.ShellEnv == nil {
		return nil
	}
	env.ShellEnv.Log = env.Logger
	return env.ShellEnv.For
}

// noAgents is the runner of a gad serve whose agents are turned off.
type noAgents struct{}

func (noAgents) Installed() bool { return false }

func (noAgents) Run(context.Context, agent.Request) (agent.Reply, error) {
	return agent.Reply{}, &agent.Error{Problem: agent.NotInstalled, Detail: "this server's agents are turned off"}
}

// userChange is who the page's answers are recorded as: the user. An agent may have started the
// server, so its name and session aren't used.
func (env Env) userChange() store.Change {
	_, host, user, cwd, session := env.provenance(humanSession)
	return store.Change{
		Actor: "user", Command: "serve", Host: host, User: user, Cwd: cwd, Session: session, Place: env.placeAt("."),
		Machine: env.self,
	}
}

// checkoutOf finds a checkout of a plan's repo on this machine, for an agent to read: the one the plan was first stored
// from, else the one of that repo that gad was used in last. A folder that isn't a checkout of the repo anymore is passed
// over.
func (env Env) checkoutOf() func(ctx context.Context, tx *store.Tx, origin plan.StoredPlan) string {
	return func(ctx context.Context, tx *store.Tx, origin plan.StoredPlan) string {
		if origin.Repo == nil {
			return ""
		}
		home := env.Getenv("HOME")
		ok := func(dir string) string {
			if rest, cut := strings.CutPrefix(dir, "~/"); cut && home != "" {
				dir = filepath.Join(home, rest)
			}
			if r := env.repoAt(dir); (r.Name == *origin.Repo || r.Folder == *origin.Repo) && r.Worktree != "" {
				return r.Worktree
			}
			return ""
		}
		if origin.Worktree != nil {
			if dir := ok(*origin.Worktree); dir != "" {
				return dir
			}
		}
		ws, err := tx.Workspaces(ctx)
		if err != nil {
			return ""
		}
		here := env.onThisMachine()
		slices.SortStableFunc(ws, func(a, b store.Workspace) int { return cmp.Compare(ops.LastUsed(b), ops.LastUsed(a)) })
		// A plan stored before its repo had a remote is of the folder name (shop), and its workspaces since of the
		// remote's (github.com/acme/shop): one whose name ends in the folder name is tried too, and ok decides.
		legacy := !strings.Contains(*origin.Repo, "/")
		for _, w := range ws {
			if (w.Repo == *origin.Repo || legacy && path.Base(w.Repo) == *origin.Repo) && here(w) {
				if dir := ok(w.Directory); dir != "" {
					return dir
				}
			}
		}
		return ""
	}
}

// stoppedFile, in the global directory, says why the daemon's gad serve stopped by itself, for gad daemon status. The
// next gad serve that opens its database deletes it.
const stoppedFile = "serve.stopped"

// stayDown ends a gad serve whose prerelease is refused the shared database until gad db migrate. Run by the daemon, it
// exits 0, which systemd (Restart=on-failure) and launchd (KeepAlive with SuccessfulExit false) both take for stopped:
// so it isn't started again every few seconds, and it leaves why for gad daemon status. In a terminal it fails, as
// any command does.
func (env Env) stayDown(err error) int {
	msg := fmt.Sprintf("serve: %v. Then start it again: gad daemon restart", err)
	if env.Getenv(service.EnvDaemon) == "" || env.Config == nil {
		return fail(env, "%s", msg)
	}
	fail(env, "%s", msg) // to the service's log
	if werr := os.WriteFile(filepath.Join(env.Config.GlobalDir, stoppedFile), []byte(msg), 0o600); werr != nil {
		fmt.Fprintf(env.Stderr, "gad: warning: can't save why it stopped, for gad daemon status: %v\n", werr) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return ExitOK
}

// cleared deletes what the daemon's last gad serve left about why it stopped.
func (env Env) cleared() {
	if env.Config != nil && env.Getenv(service.EnvDaemon) != "" {
		_ = os.Remove(filepath.Join(env.Config.GlobalDir, stoppedFile))
	}
}

// whyStopped is what the daemon's gad serve left about why it stopped, or "".
func (env Env) whyStopped() string {
	if env.Config == nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(env.Config.GlobalDir, stoppedFile)) //nolint:gosec // gad's own global directory
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
